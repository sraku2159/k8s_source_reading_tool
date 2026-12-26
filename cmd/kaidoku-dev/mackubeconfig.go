package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strconv"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	kubex509 "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetescredentialsource/x509"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// kubeconfig は、Mac の kubectl から kaidoku-dev のクラスタに触れるための kubeconfig を書くコマンド（Issue #541）。
// up が使う Kubernetes の認証局（-state の下。0014 の案A）で admin のクライアントの証明書を発行し、kube-apiserver
// を Mac の localhost に出したポート（phase1Definition）を宛先にする。証明書と鍵と kubeconfig は
// <state>/kubectl/<構成の名前>/ に所有者だけが読める権限で置き、標準出力には kubeconfig のパスだけを書く。
const kubeconfigCommand = "kubeconfig"

// macKubeconfigOwner は、Mac で発行する admin の証明書の所有者の名前（x509issuer に渡す）。
const macKubeconfigOwner domain.ComponentName = "mac-kubectl"

func runKubeconfig(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	opts, err := parseUpOptions(kubeconfigCommand, args, stderr)
	if err != nil {
		return err
	}
	path, err := writeMacKubeconfig(ctx, opts.state)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, path)
	return nil
}

// writeMacKubeconfig は、state の Kubernetes の認証局で Mac の kubectl の kubeconfig を作り、そのパスを返す。
func writeMacKubeconfig(ctx context.Context, state string) (string, error) {
	def, catalog, err := phase1(phase1ImageNames(), definitions.Set{})
	if err != nil {
		return "", err
	}
	kube, err := kubex509.New(kubex509.Config{Dir: filepath.Join(state, "kubernetes"), Catalog: catalog})
	if err != nil {
		return "", err
	}
	placed, err := kube.Files(ctx, def)
	if err != nil {
		return "", err
	}
	api, err := catalog.Get(ctx, componentbuiltin.KubeAPIServer)
	if err != nil {
		return "", fmt.Errorf("mac kubeconfig: %w", err)
	}
	plan, err := planMacKubeconfig(def, api)
	if err != nil {
		return "", err
	}
	return issueAdminKubeconfig(ctx, macKubeconfigOwner, plan, placed, filepath.Join(state, "kubectl", def.Name))
}

// planMacKubeconfig は、kube-apiserver の定義 api が頼む admin のクライアントの証明書と、Mac から見た宛先
// （https://127.0.0.1:<--secure-port>）を返す。def でそのポートを Mac の localhost に出していなければ断る。
func planMacKubeconfig(def domain.RuntimeDefinition, api domain.ComponentDefinition) (adminKubeconfigPlan, error) {
	// コンテナの名前は宛先に使わないので、何でもよい。
	plan, ok, err := planAdminKubeconfig(api, "unused")
	if err != nil {
		return adminKubeconfigPlan{}, err
	}
	if !ok {
		return adminKubeconfigPlan{}, fmt.Errorf("mac kubeconfig: %s asks for no admin client certificate: %w", api.Name, domain.ErrNotFound)
	}
	port, err := securePort(api.Args)
	if err != nil {
		return adminKubeconfigPlan{}, fmt.Errorf("mac kubeconfig: %w", err)
	}
	if !publishes(def, api.Name, port) {
		return adminKubeconfigPlan{}, fmt.Errorf("mac kubeconfig: port %d of %s is not published on the Mac: %w", port, api.Name, domain.ErrInvalidArgument)
	}
	plan.server = "https://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	return plan, nil
}

// publishes は、def でコンポーネント name を置いたコンテナが port を Mac の localhost に出すかを返す。
func publishes(def domain.RuntimeDefinition, name domain.ComponentName, port int) bool {
	for _, b := range def.Placement {
		for _, w := range b.Workloads {
			if w.Kind == domain.WorkloadComponent && w.Component == name {
				return slices.Contains(b.HostPorts, port)
			}
		}
	}
	return false
}
