package kubernetes_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objecttypesource/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var (
	configMap  = kubeclienttest.ConfigMap
	deployment = kubeclienttest.Deployment
	widget     = kubeclienttest.Widget
)

func newTypeSource(t *testing.T, kubeconfig string) *kubernetes.TypeSource {
	t.Helper()
	s, err := kubernetes.NewTypeSource(kubernetes.Config{Kubeconfig: kubeconfig})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContractObjectTypeSource(t *testing.T) {
	contract.RunObjectTypeSource(t, func(t *testing.T) contract.ObjectTypeSourceFixture {
		return contract.ObjectTypeSourceFixture{
			Source:      newTypeSource(t, kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t)),
			MustInclude: []domain.GroupVersionKind{configMap, deployment, widget},
		}
	})
}

// /openapi/v3 のない古い kube-apiserver でも、/openapi/v2 から同じ契約を満たす。
func TestContractObjectTypeSourceWithoutOpenAPIV3(t *testing.T) {
	contract.RunObjectTypeSource(t, func(t *testing.T) contract.ObjectTypeSourceFixture {
		return contract.ObjectTypeSourceFixture{
			Source:      newTypeSource(t, withoutOpenAPIV3(t)),
			MustInclude: []domain.GroupVersionKind{configMap, deployment, widget},
		}
	})
}

// aggregated discovery に 406 を返し、OpenAPI の文書が /swagger.json だけにある v1.9 以前の kube-apiserver でも、同じ契約を満たす。
func TestContractObjectTypeSourceOfV1Dot6(t *testing.T) {
	contract.RunObjectTypeSource(t, func(t *testing.T) contract.ObjectTypeSourceFixture {
		srv := kubeclienttest.NewFakeAPIServer(t)
		srv.BehaveLikeV1Dot6()
		return contract.ObjectTypeSourceFixture{
			Source:      newTypeSource(t, srv.Kubeconfig(t)),
			MustInclude: []domain.GroupVersionKind{configMap, deployment, widget},
		}
	})
}

// /openapi/v2 があるクラスタには、/swagger.json を求めない。
func TestSchemaAsksSwaggerOnlyWithoutOpenAPIV2(t *testing.T) {
	srv := kubeclienttest.NewFakeAPIServer(t)
	srv.DisableOpenAPIV3()
	if _, err := newTypeSource(t, srv.Kubeconfig(t)).Schema(context.Background(), deployment); err != nil {
		t.Fatal(err)
	}
	if paths := srv.ReceivedPaths(); slices.Contains(paths, "/swagger.json") || !slices.Contains(paths, "/openapi/v2") {
		t.Errorf("asked %q, want /openapi/v2 and no /swagger.json", paths)
	}
}

// withoutOpenAPIV3 は、/openapi/v3 のないフェイクの kube-apiserver を起動し、その kubeconfig のパスを返す。
func withoutOpenAPIV3(t *testing.T) string {
	t.Helper()
	srv := kubeclienttest.NewFakeAPIServer(t)
	srv.DisableOpenAPIV3()
	return srv.Kubeconfig(t)
}

// /openapi/v2 から作ったフィールドのツリーも、説明、必須、型を持つ。
func TestSchemaFromOpenAPIV2(t *testing.T) {
	source := newTypeSource(t, withoutOpenAPIV3(t))
	s, err := source.Schema(context.Background(), deployment)
	if err != nil {
		t.Fatal(err)
	}
	spec := child(t, s, "spec")
	if want := "Specification of the desired behavior of the Deployment."; spec.Description != want {
		t.Errorf("spec description = %q, want the referring field's %q", spec.Description, want)
	}
	if sel := child(t, spec, "selector"); !sel.Required || sel.Type != "object" {
		t.Errorf("selector = %+v, want a required object", sel)
	}
	if containers := child(t, spec, "template", "spec", "containers"); containers.Items == nil || !child(t, *containers.Items, "name").Required {
		t.Errorf("containers = %+v, want an array of items with a required name", containers)
	}
	if m := child(t, spec, "strategy", "rollingUpdate", "maxSurge"); m.Type != "int-or-string" {
		t.Errorf("maxSurge type = %q, want int-or-string", m.Type)
	}
	if _, err := source.Schema(context.Background(), widget); err != nil {
		t.Errorf("schema of a type that contains itself: %v", err)
	}
}

// 種類の一覧は、サブリソースと create できないリソースを除き、並べ替えて返す。
func TestListKindsSkipsSubresourcesAndReadOnly(t *testing.T) {
	kinds, err := newTypeSource(t, kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t)).ListKinds(context.Background())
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

// フィールドのツリーは、allOf で説明を付けた $ref をたどり、参照する側の説明を使う（「フィールドにカーソルを合わせる」）。
func TestSchemaFollowsReferences(t *testing.T) {
	s, err := newTypeSource(t, kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t)).Schema(context.Background(), deployment)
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
	s, err := newTypeSource(t, kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t)).Schema(context.Background(), widget)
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
	b, err := newTypeSource(t, kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t)).Template(context.Background(), gvk)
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

// CRD の種類は、必須のフィールドにデフォルト値か選択肢の最初を入れる。namespace のない種類には namespace を書かない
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

// kubeconfig は呼ぶたびに読む。クラスタの起動前はエラーを返し、書き直されたら新しい接続先を使う。
func TestKubeconfigIsReadOnEachCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admin.kubeconfig")
	s := newTypeSource(t, path)
	ctx := context.Background()
	if _, err := s.ListKinds(ctx); err == nil {
		t.Fatal("ListKinds succeeded without a kubeconfig")
	}
	kubeclienttest.WriteKubeconfig(t, path, kubeclienttest.NewFakeAPIServer(t).URL)
	if _, err := s.ListKinds(ctx); err != nil {
		t.Fatal(err)
	}
	first := kubeclienttest.NewFakeAPIServer(t)
	kubeclienttest.WriteKubeconfig(t, path, first.URL)
	first.Close()
	if _, err := s.ListKinds(ctx); err == nil {
		t.Error("ListKinds used the old connection after the kubeconfig changed")
	}
	if _, err := kubernetes.NewTypeSource(kubernetes.Config{}); err == nil {
		t.Error("NewTypeSource accepted an empty kubeconfig path")
	}
}

// 種類の説明は、Schema の根の説明と同じになる。OpenAPI の目次は1回だけ読み、v3 のないクラスタでは、すべての型が入った v2 の
// 文書を1回だけ読む（#1068）。
func TestDescribeKindsMatchesSchemas(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(*kubeclienttest.FakeAPIServer)
		index   string
	}{
		"v3":             {func(*kubeclienttest.FakeAPIServer) {}, "/openapi/v3"},
		"v2":             {(*kubeclienttest.FakeAPIServer).DisableOpenAPIV3, "/openapi/v2"},
		"v1.6 and older": {(*kubeclienttest.FakeAPIServer).BehaveLikeV1Dot6, "/swagger.json"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := kubeclienttest.NewFakeAPIServer(t)
			tc.prepare(srv)
			s := newTypeSource(t, srv.Kubeconfig(t))
			kinds, err := s.ListKinds(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.DescribeKinds(t.Context(), kinds)
			if err != nil {
				t.Fatal(err)
			}
			reads := 0
			for _, p := range srv.ReceivedPaths() {
				if p == tc.index {
					reads++
				}
			}
			if reads != 1 {
				t.Errorf("read %s %d times, want 1", tc.index, reads)
			}
			if len(got) != len(kinds) {
				t.Errorf("described %d kinds, want %d", len(got), len(kinds))
			}
			for _, k := range kinds {
				schema, err := s.Schema(t.Context(), k)
				if err != nil {
					t.Fatal(err)
				}
				if got[k] == "" || got[k] != schema.Description {
					t.Errorf("description of %s = %q, want the schema's %q", k.Kind, got[k], schema.Description)
				}
			}
		})
	}
}

// 読めない種類があっても、読めた種類の説明は返し、読めなかった理由をエラーに残す。
func TestDescribeKindsKeepsWhatItCouldRead(t *testing.T) {
	s := newTypeSource(t, kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t))
	unknownVersion := domain.GroupVersionKind{Group: "gone.example.com", Version: "v1", Kind: "Gone"}
	unknownKind := domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Gone"}
	got, err := s.DescribeKinds(t.Context(), []domain.GroupVersionKind{unknownVersion, unknownKind, deployment})
	if !errors.Is(err, domain.ErrNotFound) || !strings.Contains(err.Error(), "gone.example.com/v1") || !strings.Contains(err.Error(), "apps/v1 Gone") {
		t.Errorf("err = %v, want ErrNotFound naming both unread kinds", err)
	}
	if len(got) != 1 || !strings.HasPrefix(got[deployment], "Deployment enables") {
		t.Errorf("descriptions = %v, want only the Deployment's", got)
	}
}
