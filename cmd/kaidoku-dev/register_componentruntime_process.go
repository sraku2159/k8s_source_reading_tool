package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"strconv"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/x509issuer"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// コンポーネントのビルドと起動: 子プロセス。証明書は crypto/x509 で書き出す（0001 の「決めたこと」の7）。
// Runtime は io.Closer を満たすので、バックエンドを終えるときに組み立ての run が Close で子プロセスを止める。
func init() {
	componentRuntimes.Register(process.Name, func(env Env) (port.ComponentRuntime, error) {
		cfg, err := processConfig(env)
		if err != nil {
			return nil, err
		}
		return process.New(cfg)
	})
}

// processConfig は、env から process.Runtime の設定を作る。
func processConfig(env Env) (process.Config, error) {
	issuer, err := x509issuer.New(x509issuer.Config{APIServerURL: apiServerURL(env.Hosts)})
	if err != nil {
		return process.Config{}, err
	}
	afterBuild, err := installDelve(env)
	if err != nil {
		return process.Config{}, err
	}
	return process.Config{
		Dir:          filepath.Join(env.WorkDir, "components"),
		Catalog:      env.Catalog,
		Certificates: issuer,
		// コンテナのエージェントでは、このコンテナに置いたコンポーネントどうしの依存だけを確かめる（#325）。
		Components: env.Components,
		// コンテナのエージェントでは、Mac が置いた Kubernetes の認証局をコンポーネントの証明書に使う（0014）。
		PlacedCertificates: env.KubernetesCredentials,
		Hosts:              env.Hosts,
		BindAddress:        env.BindAddress,
		AdvertiseAddress:   env.AdvertiseAddress,
		AfterBuild:         afterBuild,
	}, nil
}

// apiServerURL は、クライアントの kubeconfig の server を返す。hosts に kube-apiserver のコンテナの名前があれば
// （コンテナに分けたとき）そのコンテナの kube-apiserver を、なければ空（x509issuer.DefaultAPIServerURL、1つのマシンの localhost）を返す。
func apiServerURL(hosts map[domain.ComponentName]string) string {
	host := hosts[builtin.KubeAPIServer]
	if host == "" {
		return ""
	}
	return (&url.URL{Scheme: "https", Host: net.JoinHostPort(host, strconv.Itoa(builtin.KubeAPIServerSecurePort))}).String()
}

// installDelve は、ビルドが成功したあとに、ソースの Go のバージョンに合う Delve をディレクトリに入れる手順を返す
// （docs/decisions/0015-delve-in-shared-volume.md の「決めたこと」の2）。env の DelveDir が空なら nil（何もしない）。
//
// ビルドのコンテナのエージェントは、ビルドのときにコンポーネントの定義を読まない（rereadingCatalog が読み直さない）ので、入れるたびに
// 外の定義のディレクトリを読み直す。そうしないと、起動のたびに読み直すコンポーネントのコンテナと違う Delve を入れてしまう。
func installDelve(env Env) (func(context.Context, domain.BuildPlan, io.Writer) error, error) {
	if env.DelveDir == "" {
		return nil, nil
	}
	current, err := definitions.CurrentWhole(delveDefinition, env.Definitions)
	if err != nil {
		return nil, err
	}
	installer, err := delve.NewInstaller(delve.InstallerConfig{Dir: env.DelveDir, Definition: func() delve.Definition {
		env.Definitions.Reload()
		return current()
	}})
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
