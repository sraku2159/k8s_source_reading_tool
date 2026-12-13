package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// コンポーネントのビルドと起動: 子プロセス。証明書は crypto/x509 で書き出す（0001 の「決めたこと」の7）。
// Runtime は io.Closer を満たすので、バックエンドを終えるときに組み立ての run が Close で子プロセスを止める。
func init() {
	componentRuntimes.Register(process.Name, func(env Env) (port.ComponentRuntime, error) {
		issuer, err := process.NewX509Issuer(process.X509IssuerConfig{})
		if err != nil {
			return nil, err
		}
		afterBuild, err := installDelve(env.DelveDir)
		if err != nil {
			return nil, err
		}
		return process.New(process.Config{
			Dir:          filepath.Join(env.WorkDir, "components"),
			Catalog:      env.Catalog,
			Certificates: issuer,
			// 箱のエージェントでは、Mac が置いた Kubernetes の認証局をコンポーネントの証明書に使う（0014）。
			PlacedCertificates: env.KubernetesCredentials,
			Hosts:              env.Hosts,
			BindAddress:        env.BindAddress,
			AdvertiseAddress:   env.AdvertiseAddress,
			AfterBuild:         afterBuild,
		})
	})
}

// installDelve は、ビルドが成功したあとに、ソースの Go の版に合う Delve を dir に入れる手順を返す
// （docs/decisions/0015-delve-in-shared-volume.md の「決めたこと」の2）。dir が空なら nil（何もしない）。
func installDelve(dir string) (func(context.Context, domain.BuildPlan, io.Writer) error, error) {
	if dir == "" {
		return nil, nil
	}
	installer, err := delve.NewInstaller(delve.InstallerConfig{Dir: dir})
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, plan domain.BuildPlan, out io.Writer) error {
		path, err := installer.Install(ctx, plan.Source.GoVersion, out)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, "Delve:", path)
		return nil
	}, nil
}
