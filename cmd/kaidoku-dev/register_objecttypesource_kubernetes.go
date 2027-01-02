package main

import (
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	kubetypes "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objecttypesource/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// newObjectAPI が、種類の説明をまとめて読むのに使う。
var _ httpapi.KindDescriber = (*kubetypes.TypeSource)(nil)

// objectTemplateDefinitions は、外から足す・置き換えることのできる、送信のテンプレート。
var objectTemplateDefinitions = registerDefinitions(kubetypes.TemplateKind())

// オブジェクトの種類: client-go の discovery と OpenAPI。作るだけではクラスタに接続しない。
func init() {
	objectTypeSources.Register(kubetypes.Name, func(env Env) (port.ObjectTypeSource, error) {
		templates, err := objectTemplateDefinitions.Current(env.Definitions)
		if err != nil {
			return nil, err
		}
		return kubetypes.NewTypeSourceFrom(kubernetesConfig(env), templates)
	})
}

// kubernetesConfig は、クラスタの admin の kubeconfig を指す。env.Kubeconfig があればそれ（バックエンドのコンテナが、
// 置かれた認証局で作ったもの。backendkubeconfig.go）を指す。なければ、子プロセスで起動したクラスタのもので、
// 証明書のディレクトリは register_componentruntime_process.go の Dir（<WorkDir>/components）の certs、
// admin.kubeconfig は componentcatalog/builtin の kube-apiserver の定義が頼む証明書 admin から書き出される。
// kubeconfig は呼ぶたびに読むので、クラスタがまだ起動していなくても作れる。kube-apiserver と話す5つの実装の
// Config はどれも internal/adapter/internal/kubeclient の Config の別名なので、この値をそのまま渡せる。
func kubernetesConfig(env Env) kubetypes.Config {
	if env.Kubeconfig != "" {
		return kubetypes.Config{Kubeconfig: env.Kubeconfig}
	}
	return kubetypes.Config{Kubeconfig: filepath.Join(env.WorkDir, "components", "certs", adminCertificate+".kubeconfig")}
}
