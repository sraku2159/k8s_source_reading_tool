//go:build kube_apiserver

// 本物の kube-apiserver で動かす契約テスト。通常の go test では動かさない。動いているクラスタの kubeconfig
// （kube-system と default の Lease と Endpoints を作成、削除できる権限）を渡して動かす。
//
//	KAIDOKU_KUBECONFIG=<WorkDir>/components/certs/admin.kubeconfig \
//	  go test -tags kube_apiserver -count=1 -v ./internal/adapter/leaseremover/kubernetes/
//
// kaidoku-dev で起動したクラスタなら、admin.kubeconfig は上のパスにある。controller-runtime の envtest が
// 配る kube-apiserver と etcd のバイナリを手で起動して確かめることもできる。
// テストで作ったオブジェクトは、終わるときに消す。
package kubernetes_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

// leader election のコンポーネントを起動する前にロックを消す（#124、#802）。kube-system と default に、
// テストのための名前の Lease と Endpoints を作り、終わるときに消す。
func TestAPIServerContractLeaseRemover(t *testing.T) {
	kubeconfig := kubeclienttest.APIServerKubeconfig(t)
	contract.RunLeaseRemover(t, func(t *testing.T) contract.LeaseRemoverFixture {
		return leaseFixture(t, kubeconfig, "-"+kubeclienttest.UniqueSuffix())
	})
}
