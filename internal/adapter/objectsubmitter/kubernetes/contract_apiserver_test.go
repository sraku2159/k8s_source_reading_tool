//go:build kube_apiserver

// 本物の kube-apiserver で動かす契約テスト。通常の go test では動かさない。動いているクラスタの kubeconfig
// （namespace default に ConfigMap を作成、更新、削除できる権限）を渡して動かす。
//
//	KAIDOKU_KUBECONFIG=<WorkDir>/components/certs/admin.kubeconfig \
//	  go test -tags kube_apiserver -count=1 -v ./internal/adapter/objectsubmitter/kubernetes/
//
// kaidoku-dev で起動したクラスタなら、admin.kubeconfig は上のパスにある。controller-runtime の envtest が
// 配る kube-apiserver と etcd のバイナリを手で起動して確かめることもできる。
// テストで作ったオブジェクトは、終わるときに消す。
package kubernetes_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestAPIServerContractObjectSubmitter(t *testing.T) {
	kubeconfig := kubeclienttest.APIServerKubeconfig(t)
	contract.RunObjectSubmitter(t, func(t *testing.T) contract.ObjectSubmitterFixture {
		name := "kaidoku-contract-" + kubeclienttest.UniqueSuffix()
		return contract.ObjectSubmitterFixture{
			Submitter: newSubmitter(t, kubeconfig),
			Object:    domain.Object{GVK: configMap, Namespace: "default", Name: name, Manifest: []byte("data:\n  mode: a\n")},
			Updated:   domain.Object{GVK: configMap, Namespace: "default", Name: name, Manifest: []byte("data:\n  mode: b\n")},
			Patch:     domain.Object{GVK: configMap, Namespace: "default", Name: name, Manifest: []byte("data:\n  mode: c\n")},
		}
	})
}
