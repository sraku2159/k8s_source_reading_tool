package kubernetes_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var (
	configMap  = domain.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}
	deployment = domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
	widget     = domain.GroupVersionKind{Group: "example.com", Version: "v1alpha1", Kind: "Widget"}
)

func newTypeSource(t *testing.T, kubeconfig string) *kubernetes.TypeSource {
	t.Helper()
	s, err := kubernetes.NewTypeSource(kubernetes.Config{Kubeconfig: kubeconfig})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newSubmitter(t *testing.T, kubeconfig string) *kubernetes.Submitter {
	t.Helper()
	s, err := kubernetes.NewSubmitter(kubernetes.Config{Kubeconfig: kubeconfig})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContractObjectTypeSource(t *testing.T) {
	contract.RunObjectTypeSource(t, func(t *testing.T) contract.ObjectTypeSourceFixture {
		return contract.ObjectTypeSourceFixture{
			Source:      newTypeSource(t, newFakeAPIServer(t).kubeconfig(t)),
			MustInclude: []domain.GroupVersionKind{configMap, deployment, widget},
		}
	})
}

func TestContractObjectSubmitter(t *testing.T) {
	contract.RunObjectSubmitter(t, func(t *testing.T) contract.ObjectSubmitterFixture {
		return contract.ObjectSubmitterFixture{
			Submitter: newSubmitter(t, newFakeAPIServer(t).kubeconfig(t)),
			Object:    domain.Object{GVK: configMap, Namespace: "default", Name: "settings", Manifest: []byte("data:\n  mode: a\n")},
			Updated:   domain.Object{GVK: configMap, Namespace: "default", Name: "settings", Manifest: []byte("data:\n  mode: b\n")},
		}
	})
}

// 種類の一覧は、サブリソースと create できないリソースを除き、並べ替えて返す。
func TestListKindsSkipsSubresourcesAndReadOnly(t *testing.T) {
	kinds, err := newTypeSource(t, newFakeAPIServer(t).kubeconfig(t)).ListKinds(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.GroupVersionKind{configMap, deployment, widget}
	if !slices.Equal(kinds, want) {
		t.Errorf("ListKinds = %+v, want %+v", kinds, want)
	}
}

func child(t *testing.T, f domain.FieldSchema, path ...string) domain.FieldSchema {
	t.Helper()
	for _, name := range path {
		i := slices.IndexFunc(f.Fields, func(c domain.FieldSchema) bool { return c.Name == name })
		if i < 0 {
			t.Fatalf("field %q not found under %q (fields: %+v)", name, f.Name, f.Fields)
		}
		f = f.Fields[i]
	}
	return f
}

// フィールドの木は、allOf で説明を付けた $ref をたどり、参照する側の説明を使う（「フィールドにカーソルを合わせる」）。
func TestSchemaFollowsReferences(t *testing.T) {
	s, err := newTypeSource(t, newFakeAPIServer(t).kubeconfig(t)).Schema(context.Background(), deployment)
	if err != nil {
		t.Fatal(err)
	}
	if s.Type != "object" || !strings.HasPrefix(s.Description, "Deployment enables") {
		t.Errorf("root = %q %q", s.Type, s.Description)
	}
	spec := child(t, s, "spec")
	if spec.Description != "Specification of the desired behavior of the Deployment." || spec.Default != "{}" {
		t.Errorf("spec description %q, default %q: want the referring field's", spec.Description, spec.Default)
	}
	if sel := child(t, spec, "selector"); !sel.Required || sel.Type != "object" {
		t.Errorf("selector = %+v, want a required object", sel)
	}
	if r := child(t, spec, "replicas"); r.Required || r.Type != "integer" || r.Description != "Number of desired pods. Defaults to 1." {
		t.Errorf("replicas = %+v", r)
	}
	containers := child(t, spec, "template", "spec", "containers")
	if containers.Type != "array" || containers.Items == nil {
		t.Fatalf("containers = %+v, want an array with items", containers)
	}
	if name := child(t, *containers.Items, "name"); !name.Required || name.Description != "Name of the container." {
		t.Errorf("container name = %+v", name)
	}
	if typ := child(t, spec, "strategy", "type"); !slices.Equal(typ.Enum, []string{"Recreate", "RollingUpdate"}) {
		t.Errorf("strategy.type enum = %v", typ.Enum)
	}
	if m := child(t, spec, "strategy", "rollingUpdate", "maxSurge"); m.Type != "int-or-string" {
		t.Errorf("maxSurge type = %q, want int-or-string", m.Type)
	}
}

// 自分を含む型（CRD のスキーマ）は、同じ型が祖先にあればそこで止める。
func TestSchemaStopsAtRecursiveTypes(t *testing.T) {
	s, err := newTypeSource(t, newFakeAPIServer(t).kubeconfig(t)).Schema(context.Background(), widget)
	if err != nil {
		t.Fatal(err)
	}
	c := child(t, s, "spec", "child")
	if c.Type != "object" || c.Description != "A nested widget." || len(c.Fields) != 0 {
		t.Errorf("recursive child = %+v, want an object without fields", c)
	}
	if p := child(t, s, "spec", "port"); p.Type != "int-or-string" {
		t.Errorf("port type = %q", p.Type)
	}
	if r := child(t, s, "spec", "replicas"); r.Default != "2" {
		t.Errorf("replicas default = %q", r.Default)
	}
}

func templateOf(t *testing.T, gvk domain.GroupVersionKind) map[string]any {
	t.Helper()
	b, err := newTypeSource(t, newFakeAPIServer(t).kubeconfig(t)).Template(context.Background(), gvk)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := yaml.Unmarshal(b, &m); err != nil {
		t.Fatalf("template is not YAML: %v\n%s", err, b)
	}
	return m
}

// Deployment は組み込みの例を返す（「Deployment のテンプレートを選び、YAML を編集して送信する」）。
func TestTemplateOfDeploymentIsSubmittable(t *testing.T) {
	m := templateOf(t, deployment)
	spec, _ := m["spec"].(map[string]any)
	sel, _ := spec["selector"].(map[string]any)
	if spec["replicas"] != float64(3) || sel["matchLabels"] == nil || spec["template"] == nil {
		t.Errorf("Deployment template spec = %+v", spec)
	}
}

// CRD の種類は、必須のフィールドに既定値か選択肢の最初を入れる。namespace のない種類には namespace を書かない
// （「CRD を送信し、その CR をテンプレートから作成する」）。
func TestTemplateOfCustomResource(t *testing.T) {
	m := templateOf(t, widget)
	if m["apiVersion"] != "example.com/v1alpha1" || m["kind"] != "Widget" {
		t.Errorf("template = %+v", m)
	}
	if meta := m["metadata"].(map[string]any); meta["name"] != "example" || meta["namespace"] != nil {
		t.Errorf("metadata = %+v, want a name and no namespace", meta)
	}
	spec := m["spec"].(map[string]any)
	if spec["size"] != "small" || spec["replicas"] != float64(2) || spec["child"] != nil {
		t.Errorf("spec = %+v, want size small, replicas 2, and no optional child", spec)
	}
	if cm := templateOf(t, configMap); cm["metadata"].(map[string]any)["namespace"] != "default" || cm["status"] != nil {
		t.Errorf("ConfigMap template = %+v, want namespace default", cm)
	}
}

// 送信のたびに Audit-ID を作ってヘッダーに付け、kube-apiserver が返した値を結果にする。
func TestSubmitSendsAuditID(t *testing.T) {
	srv := newFakeAPIServer(t)
	s := newSubmitter(t, srv.kubeconfig(t))
	ctx := context.Background()
	obj := domain.Object{GVK: widget, Name: "w1", Manifest: []byte("spec:\n  size: small\n")}
	created, err := s.Submit(ctx, obj, domain.OperationCreate)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := s.Submit(ctx, obj, domain.OperationDelete)
	if err != nil {
		t.Fatal(err)
	}
	got := srv.receivedAuditIDs()
	if !slices.Contains(got, created.AuditID) || !slices.Contains(got, deleted.AuditID) || created.AuditID == deleted.AuditID {
		t.Errorf("results' Audit-IDs %q, %q; the server received %v", created.AuditID, deleted.AuditID, got)
	}

	srv.mu.Lock()
	srv.overrideAuditID = "from-server"
	srv.mu.Unlock()
	res, err := s.Submit(ctx, obj, domain.OperationCreate)
	if err != nil {
		t.Fatal(err)
	}
	if res.AuditID != "from-server" {
		t.Errorf("Audit-ID = %q, want the value the server returned", res.AuditID)
	}
}

// マニフェストにない apiVersion、kind、name、namespace は Object から埋め、食い違えば ErrInvalidArgument。
// namespace のない種類では namespace を外す。
func TestSubmitManifestFields(t *testing.T) {
	s := newSubmitter(t, newFakeAPIServer(t).kubeconfig(t))
	ctx := context.Background()
	for name, tc := range map[string]struct {
		obj  domain.Object
		want error
	}{
		"filled from the object": {domain.Object{GVK: configMap, Name: "a", Manifest: []byte("data: {}\n")}, nil},
		"json manifest":          {domain.Object{GVK: configMap, Namespace: "default", Manifest: []byte(`{"metadata":{"name":"b"}}`)}, nil},
		"namespace dropped":      {domain.Object{GVK: widget, Namespace: "default", Name: "c", Manifest: []byte("spec: {}\n")}, nil},
		"kind differs":           {domain.Object{GVK: configMap, Name: "d", Manifest: []byte("kind: Secret\n")}, domain.ErrInvalidArgument},
		"name differs":           {domain.Object{GVK: configMap, Name: "e", Manifest: []byte("metadata:\n  name: other\n")}, domain.ErrInvalidArgument},
		"no name":                {domain.Object{GVK: configMap}, domain.ErrInvalidArgument},
		"not an object":          {domain.Object{GVK: configMap, Name: "f", Manifest: []byte("- a\n")}, domain.ErrInvalidArgument},
		"unknown kind":           {domain.Object{GVK: domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Nope"}, Name: "g"}, domain.ErrNotFound},
		"unknown group":          {domain.Object{GVK: domain.GroupVersionKind{Group: "nope.invalid", Version: "v1", Kind: "Nope"}, Name: "h"}, domain.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.Submit(ctx, tc.obj, domain.OperationCreate)
			if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("Submit = %v, want %v", err, tc.want)
			}
		})
	}
}

// kubeconfig は呼ぶたびに読む。クラスタの起動前はエラーを返し、書き直されたら新しい接続先を使う。
func TestKubeconfigIsReadOnEachCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admin.kubeconfig")
	s := newTypeSource(t, path)
	ctx := context.Background()
	if _, err := s.ListKinds(ctx); err == nil {
		t.Fatal("ListKinds succeeded without a kubeconfig")
	}
	writeKubeconfig(t, path, newFakeAPIServer(t).URL)
	if _, err := s.ListKinds(ctx); err != nil {
		t.Fatal(err)
	}
	first := newFakeAPIServer(t)
	writeKubeconfig(t, path, first.URL)
	first.Close()
	if _, err := s.ListKinds(ctx); err == nil {
		t.Error("ListKinds used the old connection after the kubeconfig changed")
	}
	if _, err := kubernetes.NewTypeSource(kubernetes.Config{}); err == nil {
		t.Error("NewTypeSource accepted an empty kubeconfig path")
	}
}
