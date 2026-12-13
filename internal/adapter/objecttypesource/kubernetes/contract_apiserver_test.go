//go:build kube_apiserver

// 本物の kube-apiserver で動かす契約テスト。通常の go test では動かさない。動いているクラスタの kubeconfig
// （namespace default に ConfigMap と Deployment を、CRD を作成、削除できる権限）を渡して動かす。
//
//	KAIDOKU_KUBECONFIG=<WorkDir>/components/certs/admin.kubeconfig \
//	  go test -tags kube_apiserver -count=1 -v ./internal/adapter/objecttypesource/kubernetes/
//
// kaidoku-dev で起動したクラスタなら、admin.kubeconfig は上のパスにある。controller-runtime の envtest が
// 配る kube-apiserver と etcd のバイナリを手で起動して確かめることもできる。
// テストで作ったオブジェクトと CRD は、終わるときに消す。
package kubernetes_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	objectsubmitter "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func newSubmitter(t *testing.T, kubeconfig string) *objectsubmitter.Submitter {
	t.Helper()
	s, err := objectsubmitter.NewSubmitter(objectsubmitter.Config{Kubeconfig: kubeconfig})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// 「Deployment のテンプレートを選び、YAML を編集して送信する」と「作成したオブジェクトを削除する」。
func TestAPIServerDeploymentFromTemplate(t *testing.T) {
	kubeconfig := kubeclienttest.APIServerKubeconfig(t)
	ctx := context.Background()
	tmpl, err := newTypeSource(t, kubeconfig).Template(ctx, deployment)
	if err != nil {
		t.Fatal(err)
	}
	manifest := renamed(t, tmpl, "kaidoku-web-"+kubeclienttest.UniqueSuffix())
	submitAndDelete(t, newSubmitter(t, kubeconfig), domain.Object{GVK: deployment, Manifest: manifest})
}

// 「CRD を送信し、その CR をテンプレートから作成する」。CRD を作り、その種類が一覧、フィールドの木、テンプレートに
// 出ることを契約テストで確かめ、テンプレートのまま CR を作成して消す。
func TestAPIServerCustomResourceFromTemplate(t *testing.T) {
	kubeconfig := kubeclienttest.APIServerKubeconfig(t)
	ctx := context.Background()
	submitter := newSubmitter(t, kubeconfig)
	group := "kaidoku" + kubeclienttest.UniqueSuffix() + ".example.com"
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
	kubeclienttest.WaitFor(t, func() bool {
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
	kubeclienttest.WaitFor(t, func() bool {
		_, err := s.Submit(ctx, obj, domain.OperationDelete)
		return errors.Is(err, domain.ErrNotFound)
	})
}
