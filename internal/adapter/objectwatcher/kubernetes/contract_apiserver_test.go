//go:build kube_apiserver

// 本物の kube-apiserver で動かす契約テスト。通常の go test では動かさない。動いているクラスタの kubeconfig
// （namespace を作成、削除でき、namespace の中の ConfigMap を作成できて、すべての種類を list と watch できる権限）を渡して動かす。
//
//	KAIDOKU_KUBECONFIG=<WorkDir>/components/certs/admin.kubeconfig \
//	  go test -tags kube_apiserver -count=1 -v ./internal/adapter/objectwatcher/kubernetes/
//
// kaidoku-dev で起動したクラスタなら、admin.kubeconfig は上のパスにある。controller-runtime の envtest が
// 配る kube-apiserver と etcd のバイナリを手で起動して確かめることもできる。
// テストで作ったオブジェクトは、終わるときに消す。
package kubernetes_test

import (
	"context"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	objectsubmitter "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectwatcher/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// オブジェクトの変更の受け取り（#396）。テストのための namespace を2つ作り、終わるときに消す。
func TestAPIServerContractObjectWatcher(t *testing.T) {
	kubeconfig := kubeclienttest.APIServerKubeconfig(t)
	namespaceKind := domain.GroupVersionKind{Version: "v1", Kind: "Namespace"}
	contract.RunObjectWatcher(t, func(t *testing.T) contract.ObjectWatcherFixture {
		s, err := objectsubmitter.NewSubmitter(objectsubmitter.Config{Kubeconfig: kubeconfig})
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		suffix := kubeclienttest.UniqueSuffix()
		namespaces := []string{"kaidoku-watch-" + suffix, "kaidoku-watch-other-" + suffix}
		for _, ns := range namespaces {
			obj := domain.Object{GVK: namespaceKind, Name: ns, Manifest: []byte("metadata:\n  name: " + ns + "\n")}
			if _, err := s.Submit(ctx, obj, domain.OperationCreate); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = s.Submit(context.Background(), obj, domain.OperationDelete) })
		}
		w, err := kubernetes.NewObjectWatcher(kubernetes.Config{Kubeconfig: kubeconfig})
		if err != nil {
			t.Fatal(err)
		}
		return contract.ObjectWatcherFixture{
			Watcher:   w,
			Namespace: namespaces[0],
			Other:     namespaces[1],
			Create: func(ctx context.Context, namespace, name string) (string, error) {
				res, err := s.Submit(ctx, domain.Object{GVK: kubeclienttest.ConfigMap, Namespace: namespace, Name: name, Manifest: []byte("data:\n  mode: a\n")}, domain.OperationCreate)
				return res.UID, err
			},
		}
	})
}
