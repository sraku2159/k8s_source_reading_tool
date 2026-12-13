package main

import (
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// オブジェクトの種類: client-go の discovery と OpenAPI v3。作るだけではクラスタに接続しない。
func init() {
	objectTypeSources.Register(kubernetes.Name, func(env Env) (port.ObjectTypeSource, error) {
		return kubernetes.NewTypeSource(kubernetesConfig(env))
	})
}

// kubernetesConfig は、クラスタの admin の kubeconfig を指す。env.Kubeconfig があればそれ（バックエンドの箱が、
// 置かれた認証局で作ったもの。backendkubeconfig.go）を指す。なければ、子プロセスで起動したクラスタのもので、
// 証明書のディレクトリは register_componentruntime_process.go の Dir（<WorkDir>/components）の certs、
// admin.kubeconfig は componentcatalog/builtin の kube-apiserver の定義が頼む証明書 admin から書き出される。
// kubeconfig は呼ぶたびに読むので、クラスタがまだ起動していなくても作れる。
func kubernetesConfig(env Env) kubernetes.Config {
	if env.Kubeconfig != "" {
		return kubernetes.Config{Kubeconfig: env.Kubeconfig}
	}
	return kubernetes.Config{Kubeconfig: filepath.Join(env.WorkDir, "components", "certs", adminCertificate+".kubeconfig")}
}
