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
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objecttypesource/kubernetes"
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

// 組み込みのテンプレートは、クラスタが提供する apiVersion のすべてでそのまま作成できる。項目の説明が出て、spec.replicas を
// 持つ種類なら replicas を変えられる。apps/v1 のない v1.8 以前のクラスタでも動く（#911）。
func TestAPIServerBuiltinTemplates(t *testing.T) {
	kubeconfig := kubeclienttest.APIServerKubeconfig(t)
	ctx := context.Background()
	source := newTypeSource(t, kubeconfig)
	submitter := newSubmitter(t, kubeconfig)
	served, err := source.ListKinds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	created := map[string]bool{}
	for _, tmpl := range kubernetes.Templates() {
		for _, gvk := range served {
			if gvk.Kind != tmpl.Kind || !slices.Contains(tmpl.APIVersions, gvk.APIVersion()) {
				continue
			}
			created[tmpl.Name] = true
			t.Run(gvk.APIVersion()+" "+gvk.Kind, func(t *testing.T) {
				manifest, err := source.Template(ctx, gvk)
				if err != nil {
					t.Fatal(err)
				}
				sch, err := source.Schema(ctx, gvk)
				if err != nil {
					t.Fatal(err)
				}
				spec := child(t, sch, "spec")
				if sch.Description == "" || child(t, spec, "template", "spec", "containers").Description == "" {
					t.Errorf("schema has no descriptions: %q", sch.Description)
				}
				name := "kaidoku-" + tmpl.Name + "-" + kubeclienttest.UniqueSuffix()
				obj := domain.Object{GVK: gvk, Manifest: renamed(t, manifest, name)}
				result := createForTest(t, submitter, obj)
				if slices.ContainsFunc(spec.Fields, func(f domain.FieldSchema) bool { return f.Name == "replicas" }) {
					scale(t, submitter, domain.Object{GVK: gvk, Name: name}, result)
				}
			})
		}
	}
	for _, tmpl := range kubernetes.Templates() {
		if !created[tmpl.Name] {
			t.Errorf("the cluster serves no apiVersion of the template %s (%v)", tmpl.Name, tmpl.APIVersions)
		}
	}
}

// createForTest は、obj を作成し、テストが終わるときに消す。extensions/v1beta1 などの削除は、kube-controller-manager が
// 子のオブジェクトの ownerReferences を外すまで終わらない。kube-apiserver だけでも動かせるように、消えるのは待たない。
func createForTest(t *testing.T, s *objectsubmitter.Submitter, obj domain.Object) domain.SubmitResult {
	t.Helper()
	created, err := s.Submit(context.Background(), obj, domain.OperationCreate)
	if err != nil {
		t.Fatalf("create from the template: %v\n%s", err, obj.Manifest)
	}
	t.Cleanup(func() {
		if _, err := s.Submit(context.Background(), obj, domain.OperationDelete); err != nil {
			t.Errorf("delete: %v", err)
		}
	})
	return created
}

// scale は、送信のページの scale と同じ patch で obj の replicas を変える。created は obj を作成した結果。
func scale(t *testing.T, s *objectsubmitter.Submitter, obj domain.Object, created domain.SubmitResult) {
	t.Helper()
	obj.Manifest = []byte("spec:\n  replicas: 5\n")
	scaled, err := s.Submit(context.Background(), obj, domain.OperationPatch)
	if err != nil {
		t.Fatalf("scale: %v", err)
	}
	if scaled.UID != created.UID || scaled.ResourceVersion == created.ResourceVersion {
		t.Errorf("scale result = %+v, want a change of %+v", scaled, created)
	}
}

// 「CRD を送信し、その CR をテンプレートから作成する」。CRD を作り、その種類が一覧、フィールドのツリー、テンプレートに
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
