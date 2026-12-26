package source_test

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kinddefinitionsource/source"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// repo は、パスからファイルの中身を引く Browser。ディレクトリはファイルのパスから作る。読んだパスを覚える。
type repo struct {
	files map[string]string
	read  []string
}

func (r *repo) ReadFile(_ context.Context, _ domain.ResolvedSource, p string) ([]byte, error) {
	r.read = append(r.read, p)
	body, ok := r.files[p]
	if !ok {
		return nil, fmt.Errorf("%s: %w", p, domain.ErrNotFound)
	}
	return []byte(body), nil
}

func (r *repo) ListDir(_ context.Context, _ domain.ResolvedSource, dir string) ([]domain.DirEntry, error) {
	seen := map[string]bool{}
	var out []domain.DirEntry
	for p := range r.files {
		rest, ok := strings.CutPrefix(p, dir+"/")
		if !ok {
			continue
		}
		name, _, isDir := strings.Cut(rest, "/")
		if !seen[name] {
			seen[name] = true
			out = append(out, domain.DirEntry{Name: name, Dir: isDir})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: %w", dir, domain.ErrNotFound)
	}
	slices.SortFunc(out, func(a, b domain.DirEntry) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

const api = "staging/src/k8s.io/api"

func register(group string) string {
	return fmt.Sprintf("package v1\n\n// GroupName is the group name use in this package\nconst GroupName = %q\n", group)
}

const appsTypes = `package v1

// Deployment enables declarative updates for Pods and ReplicaSets.
type Deployment struct {
	Spec DeploymentSpec
}

type DeploymentSpec struct{}
`

func newRepo() *repo {
	return &repo{files: map[string]string{
		path.Join(api, "apps/v1/register.go"):                                        register("apps"),
		path.Join(api, "apps/v1/types.go"):                                           appsTypes,
		path.Join(api, "apps/v1/zz_generated.deepcopy.go"):                           "package v1\n\ntype Deployment struct{}\n",
		path.Join(api, "core/v1/register.go"):                                        register(""),
		path.Join(api, "core/v1/types.go"):                                           "package v1\n\ntype List metav1.List\n\ntype Pod struct{}\n",
		path.Join(api, "apiserverinternal/v1alpha1/register.go"):                     register("internal.apiserver.k8s.io"),
		path.Join(api, "apiserverinternal/v1alpha1/other.go"):                        "package v1alpha1\n\ntype StorageVersion struct{}\n",
		path.Join(api, "doc.go"):                                                     "package api\n",
		"staging/src/k8s.io/kube-aggregator/pkg/apis/apiregistration/v1/register.go": register("apiregistration.k8s.io"),
		"staging/src/k8s.io/kube-aggregator/pkg/apis/apiregistration/v1/types.go":    "package v1\n\ntype APIService struct{}\n",
	}}
}

func newSource(t *testing.T, r *repo) *source.Source {
	t.Helper()
	s, err := source.New(r)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var commit = domain.ResolvedSource{Commit: "1111111111111111111111111111111111111111"}

func TestContract(t *testing.T) {
	contract.RunKindDefinitionSource(t, func(t *testing.T) contract.KindDefinitionSourceFixture {
		return contract.KindDefinitionSourceFixture{
			Source:   newSource(t, newRepo()),
			Resolved: commit,
			Known:    domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
		}
	})
}

// グループは register.go の GroupName で決まり、型は同じディレクトリの Go のファイルから探す（生成したコードは読まない）。
func TestDefinition(t *testing.T) {
	r := newRepo()
	s := newSource(t, r)
	for _, c := range []struct {
		gvk  domain.GroupVersionKind
		want domain.Position
	}{
		{domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, domain.Position{File: path.Join(api, "apps/v1/types.go"), Line: 4, Column: 6}},
		{domain.GroupVersionKind{Version: "v1", Kind: "Pod"}, domain.Position{File: path.Join(api, "core/v1/types.go"), Line: 5, Column: 6}},
		{domain.GroupVersionKind{Group: "internal.apiserver.k8s.io", Version: "v1alpha1", Kind: "StorageVersion"},
			domain.Position{File: path.Join(api, "apiserverinternal/v1alpha1/other.go"), Line: 3, Column: 6}},
		{domain.GroupVersionKind{Group: "apiregistration.k8s.io", Version: "v1", Kind: "APIService"},
			domain.Position{File: "staging/src/k8s.io/kube-aggregator/pkg/apis/apiregistration/v1/types.go", Line: 3, Column: 6}},
	} {
		got, err := s.Definition(t.Context(), commit, c.gvk)
		if err != nil {
			t.Errorf("Definition(%+v): %v", c.gvk, err)
			continue
		}
		if got != c.want {
			t.Errorf("Definition(%+v) = %+v, want %+v", c.gvk, got, c.want)
		}
	}
	if slices.ContainsFunc(r.read, func(p string) bool { return strings.Contains(p, "zz_generated") }) {
		t.Errorf("read generated code: %v", r.read)
	}
}

// 2回目からは register.go を読み直さない。
func TestDefinitionCachesTheIndex(t *testing.T) {
	r := newRepo()
	s := newSource(t, r)
	gvk := domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
	if _, err := s.Definition(t.Context(), commit, gvk); err != nil {
		t.Fatal(err)
	}
	r.read = nil
	if _, err := s.Definition(t.Context(), commit, gvk); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(r.read, func(p string) bool { return strings.HasSuffix(p, "register.go") }) {
		t.Errorf("read register.go again: %v", r.read)
	}
}

// v1.7 以前の参照先では、core の型を pkg/api から、ほかの型を pkg/apis から探す。
func TestDefinitionBeforeAPIModule(t *testing.T) {
	r := &repo{files: map[string]string{
		"pkg/api/register.go":                              register(""),
		"pkg/api/types.go":                                 "package api\n\ntype Pod struct{}\n",
		"pkg/api/v1/register.go":                           register(""),
		"pkg/api/v1/types.go":                              "package v1\n\ntype Pod struct{}\n",
		"pkg/api/validation/validation.go":                 "package validation\n",
		"pkg/apis/extensions/types.go":                     "package extensions\n\ntype Deployment struct{}\n",
		"pkg/apis/extensions/v1beta1/register.go":          register("extensions"),
		"pkg/apis/extensions/v1beta1/types.go":             "package v1beta1\n\ntype Deployment struct{}\n",
		"pkg/apis/rbac/v1beta1/register.go":                register("rbac.authorization.k8s.io"),
		"pkg/apis/rbac/v1beta1/types.go":                   "package v1beta1\n\ntype ClusterRole struct{}\n",
		"staging/src/k8s.io/client-go/pkg/api/v1/types.go": "package v1\n\ntype Pod struct{}\n",
	}}
	s := newSource(t, r)
	for _, c := range []struct {
		gvk  domain.GroupVersionKind
		file string
	}{
		{domain.GroupVersionKind{Version: "v1", Kind: "Pod"}, "pkg/api/v1/types.go"},
		{domain.GroupVersionKind{Group: "extensions", Version: "v1beta1", Kind: "Deployment"}, "pkg/apis/extensions/v1beta1/types.go"},
		{domain.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1beta1", Kind: "ClusterRole"}, "pkg/apis/rbac/v1beta1/types.go"},
	} {
		got, err := s.Definition(t.Context(), commit, c.gvk)
		if want := (domain.Position{File: c.file, Line: 3, Column: 6}); err != nil || got != want {
			t.Errorf("Definition(%+v) = %+v, %v, want %+v", c.gvk, got, err, want)
		}
	}
}

// k8s.io/api のある参照先では、pkg/apis にだけある型を返さない（置き場所を足す前と同じ）。
func TestDefinitionIgnoresOldPlacesWithAPIModule(t *testing.T) {
	r := newRepo()
	r.files["pkg/api/v1/types.go"] = "package v1\n"
	r.files["pkg/apis/componentconfig/v1alpha1/register.go"] = register("componentconfig")
	r.files["pkg/apis/componentconfig/v1alpha1/types.go"] = "package v1alpha1\n\ntype KubeProxyConfiguration struct{}\n"
	gvk := domain.GroupVersionKind{Group: "componentconfig", Version: "v1alpha1", Kind: "KubeProxyConfiguration"}
	if got, err := newSource(t, r).Definition(t.Context(), commit, gvk); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Definition(%+v) = %+v, %v, want ErrNotFound", gvk, got, err)
	}
}

// 置き場所が変わったら、覚えた結果を使わずに読み直す。
func TestDefinitionFollowsTheCurrentLayouts(t *testing.T) {
	current := source.Layouts()
	r := newRepo()
	r.files["mine/apps/v1/register.go"], r.files["mine/apps/v1/types.go"] = register("apps"), "package v1\n\ntype Deployment struct{}\n"
	s, err := source.NewFrom(r, func() []source.Layout { return current })
	if err != nil {
		t.Fatal(err)
	}
	gvk := domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
	for _, want := range []string{path.Join(api, "apps/v1/types.go"), "mine/apps/v1/types.go"} {
		if got, err := s.Definition(t.Context(), commit, gvk); err != nil || got.File != want {
			t.Errorf("Definition = %+v, %v, want in %s", got, err, want)
		}
		current = []source.Layout{{Name: "mine", Conditions: current[0].Conditions, Roots: []source.Root{{GroupsDir: "mine"}}}}
	}
}

func TestDefinitionNotFound(t *testing.T) {
	s := newSource(t, newRepo())
	for _, gvk := range []domain.GroupVersionKind{
		{Group: "example.com", Version: "v1", Kind: "Widget"}, // CRD
		{Group: "apps", Version: "v1", Kind: "StatefulSet"},   // 型がない
		{Group: "apps", Version: "v2", Kind: "Deployment"},    // バージョンがない
		{Version: "v1", Kind: "List"},                         // struct でない
	} {
		if _, err := s.Definition(t.Context(), commit, gvk); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Definition(%+v): %v, want ErrNotFound", gvk, err)
		}
	}
}

func TestErrors(t *testing.T) {
	s := newSource(t, newRepo())
	if _, err := s.Definition(t.Context(), domain.ResolvedSource{}, domain.GroupVersionKind{Version: "v1", Kind: "Pod"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Definition without a commit: %v, want ErrInvalidArgument", err)
	}
	if _, err := s.Definition(t.Context(), commit, domain.GroupVersionKind{Version: "v1"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Definition without a kind: %v, want ErrInvalidArgument", err)
	}
	if _, err := source.New(nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New(nil): %v, want ErrInvalidArgument", err)
	}
}
