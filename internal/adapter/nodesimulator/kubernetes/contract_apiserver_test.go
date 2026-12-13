//go:build kube_apiserver

// 本物の kube-apiserver で動かす契約テスト。通常の go test では動かさない。動いているクラスタの kubeconfig
// （Node と kube-node-lease の Lease を作成、更新、削除できる権限）を渡して動かす。
//
//	KAIDOKU_KUBECONFIG=<WorkDir>/components/certs/admin.kubeconfig \
//	  go test -tags kube_apiserver -count=1 -v ./internal/adapter/nodesimulator/kubernetes/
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

// Node の模擬（#309）。テストのための名前の Node を作り、終わるときに消す。
func TestAPIServerContractNodeSimulator(t *testing.T) {
	kubeconfig := kubeclienttest.APIServerKubeconfig(t)
	contract.RunNodeSimulator(t, func(t *testing.T) contract.NodeSimulatorFixture {
		return nodeFixture(t, kubeconfig, "kaidoku-contract-node-"+kubeclienttest.UniqueSuffix())
	})
}
