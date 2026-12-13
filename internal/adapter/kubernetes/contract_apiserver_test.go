//go:build kube_apiserver

// 本物の kube-apiserver で動かす契約テスト。通常の go test では動かさない。動いているクラスタの kubeconfig
// （namespace default に ConfigMap、Deployment、CRD を、Node と kube-node-lease、kube-system、default の Lease を作成、削除できる権限）を渡して動かす。
//
//	KAIDOKU_KUBECONFIG=<WorkDir>/components/certs/admin.kubeconfig \
//	  go test -tags kube_apiserver -count=1 -v ./internal/adapter/kubernetes/
//
// kaidoku-dev で起動したクラスタなら、admin.kubeconfig は上のパスにある。controller-runtime の envtest が
// 配る kube-apiserver と etcd のバイナリを手で起動して確かめることもできる。
// テストで作ったオブジェクトと CRD は、終わるときに消す。
package kubernetes_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func apiServerKubeconfig(t *testing.T) string {
	t.Helper()
	path := os.Getenv("KAIDOKU_KUBECONFIG")
	if path == "" {
		t.Fatal("set KAIDOKU_KUBECONFIG to the kubeconfig of a running cluster")
	}
	return path
}

func uniqueSuffix() string { return fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000) }

func TestAPIServerContractObjectSubmitter(t *testing.T) {
	kubeconfig := apiServerKubeconfig(t)
	contract.RunObjectSubmitter(t, func(t *testing.T) contract.ObjectSubmitterFixture {
		name := "kaidoku-contract-" + uniqueSuffix()
		return contract.ObjectSubmitterFixture{
			Submitter: newSubmitter(t, kubeconfig),
			Object:    domain.Object{GVK: configMap, Namespace: "default", Name: name, Manifest: []byte("data:\n  mode: a\n")},
			Updated:   domain.Object{GVK: configMap, Namespace: "default", Name: name, Manifest: []byte("data:\n  mode: b\n")},
		}
	})
}

// Node の模擬（#309）。テストのための名前の Node を作り、終わるときに消す。
func TestAPIServerContractNodeSimulator(t *testing.T) {
	kubeconfig := apiServerKubeconfig(t)
	contract.RunNodeSimulator(t, func(t *testing.T) contract.NodeSimulatorFixture {
		return nodeFixture(t, kubeconfig, "kaidoku-contract-node-"+uniqueSuffix())
	})
}

// leader election のコンポーネントを起動する前に Lease を消す（#124）。kube-system と default に、
// テストのための名前の Lease を作り、終わるときに消す。
func TestAPIServerContractLeaseRemover(t *testing.T) {
	kubeconfig := apiServerKubeconfig(t)
	contract.RunLeaseRemover(t, func(t *testing.T) contract.LeaseRemoverFixture {
		return leaseFixture(t, kubeconfig, "-"+uniqueSuffix())
	})
}

// 「Deployment のテンプレートを選び、YAML を編集して送信する」と「作成したオブジェクトを削除する」。
func TestAPIServerDeploymentFromTemplate(t *testing.T) {
	kubeconfig := apiServerKubeconfig(t)
	ctx := context.Background()
	tmpl, err := newTypeSource(t, kubeconfig).Template(ctx, deployment)
	if err != nil {
		t.Fatal(err)
	}
	manifest := renamed(t, tmpl, "kaidoku-web-"+uniqueSuffix())
	submitAndDelete(t, newSubmitter(t, kubeconfig), domain.Object{GVK: deployment, Manifest: manifest})
}

// 「CRD を送信し、その CR をテンプレートから作成する」。CRD を作り、その種類が一覧、フィールドの木、テンプレートに
// 出ることを契約テストで確かめ、テンプレートのまま CR を作成して消す。
func TestAPIServerCustomResourceFromTemplate(t *testing.T) {
	kubeconfig := apiServerKubeconfig(t)
	ctx := context.Background()
	submitter := newSubmitter(t, kubeconfig)
	group := "kaidoku" + uniqueSuffix() + ".example.com"
	crdGVK := domain.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"}
	crd := domain.Object{GVK: crdGVK, Name: "gadgets." + group, Manifest: []byte(fmt.Sprintf(`spec:
  group: %s
  scope: Namespaced
  names: {plural: gadgets, singular: gadget, kind: Gadget}
  versions:
  - name: v1alpha1
    served: true
    storage: true
    schema:
      openAPIV3Schema:
        type: object
        description: Gadget is a custom resource made by the contract test.
        properties:
          spec:
            type: object
            required: [size]
            properties:
              size: {type: string, enum: [small, large], description: Size of the gadget.}
              port: {x-kubernetes-int-or-string: true}
`, group))}
	if _, err := submitter.Submit(ctx, crd, domain.OperationCreate); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := submitter.Submit(context.Background(), crd, domain.OperationDelete); err != nil {
			t.Errorf("delete CRD: %v", err)
		}
	})
	gadget := domain.GroupVersionKind{Group: group, Version: "v1alpha1", Kind: "Gadget"}
	source := newTypeSource(t, kubeconfig)
	waitFor(t, func() bool {
		kinds, err := source.ListKinds(ctx)
		if err != nil {
			t.Log(err)
			return false
		}
		if !slices.Contains(kinds, gadget) {
			return false
		}
		_, err = source.Schema(ctx, gadget) // OpenAPI v3 の文書は discovery より遅れて出る
		return err == nil
	})

	contract.RunObjectTypeSource(t, func(t *testing.T) contract.ObjectTypeSourceFixture {
		return contract.ObjectTypeSourceFixture{Source: source, MustInclude: []domain.GroupVersionKind{configMap, deployment, gadget}}
	})

	sch, err := source.Schema(ctx, gadget)
	if err != nil {
		t.Fatal(err)
	}
	if size := child(t, sch, "spec", "size"); !size.Required || size.Description != "Size of the gadget." {
		t.Errorf("spec.size = %+v", size)
	}
	tmpl, err := source.Template(ctx, gadget)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("template of Gadget:\n%s", tmpl)
	submitAndDelete(t, submitter, domain.Object{GVK: gadget, Manifest: tmpl})
}

func renamed(t *testing.T, manifest []byte, name string) []byte {
	t.Helper()
	var m map[string]any
	if err := yaml.Unmarshal(manifest, &m); err != nil {
		t.Fatal(err)
	}
	m["metadata"].(map[string]any)["name"] = name
	out, err := yaml.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func submitAndDelete(t *testing.T, s interface {
	Submit(context.Context, domain.Object, domain.Operation) (domain.SubmitResult, error)
}, obj domain.Object) {
	t.Helper()
	ctx := context.Background()
	created, err := s.Submit(ctx, obj, domain.OperationCreate)
	if err != nil {
		t.Fatalf("create from the template: %v\n%s", err, obj.Manifest)
	}
	if created.UID == "" || created.AuditID == "" {
		t.Errorf("create result = %+v", created)
	}
	if _, err := s.Submit(ctx, obj, domain.OperationDelete); err != nil {
		t.Fatalf("delete: %v", err)
	}
	waitFor(t, func() bool {
		_, err := s.Submit(ctx, obj, domain.OperationDelete)
		return errors.Is(err, domain.ErrNotFound)
	})
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(time.Second)
	}
}

// オブジェクトの変更の受け取り（#396）。テストのための namespace を2つ作り、終わるときに消す。
func TestAPIServerContractObjectWatcher(t *testing.T) {
	kubeconfig := apiServerKubeconfig(t)
	namespaceKind := domain.GroupVersionKind{Version: "v1", Kind: "Namespace"}
	contract.RunObjectWatcher(t, func(t *testing.T) contract.ObjectWatcherFixture {
		s := newSubmitter(t, kubeconfig)
		ctx := context.Background()
		suffix := uniqueSuffix()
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
				res, err := s.Submit(ctx, domain.Object{GVK: configMap, Namespace: namespace, Name: name, Manifest: []byte("data:\n  mode: a\n")}, domain.OperationCreate)
				return res.UID, err
			},
		}
	})
}
