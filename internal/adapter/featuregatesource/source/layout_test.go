package source_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/source"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 組み込みの置き場所は、kubernetes、etcd の順で、目印のファイルがあることを条件にし、そのファイルを最初に読む。
func TestLayouts(t *testing.T) {
	want := []struct {
		name, first string
		files       int
	}{
		{"kubernetes", "pkg/features/kube_features.go", 8},
		{"etcd", "server/features/etcd_features.go", 1},
	}
	got := source.Layouts()
	if len(got) != len(want) {
		t.Fatalf("Layouts = %d layouts, want %d", len(got), len(want))
	}
	for i, w := range want {
		l := got[i]
		cond := []domain.Condition{{Fact: domain.FactKey("file:" + w.first), Op: domain.OpPresent}}
		if l.Name != w.name || !slices.Equal(l.Conditions, cond) || len(l.Files) != w.files || l.Files[0] != w.first {
			t.Errorf("Layouts[%d] = %+v, want %+v", i, l, w)
		}
	}
}

// 置き場所は書いた順に見て、条件がすべて成り立つ最初のものを使う。
func TestNewSelectsTheFirstLayoutThatFits(t *testing.T) {
	layouts, err := source.LoadLayouts([]byte(`
layouts:
  - name: no-staging
    conditions:
      - {fact: "file:pkg/features/kube_features.go", op: present}
      - {fact: "file:staging/src/k8s.io/apiserver/pkg/features/kube_features.go", op: absent}
    files: [pkg/features/kube_features.go]
  - name: apiserver-only
    conditions:
      - {fact: "file:pkg/features/kube_features.go", op: present}
    files: [missing.go, staging/src/k8s.io/apiserver/pkg/features/kube_features.go]
`))
	if err != nil {
		t.Fatal(err)
	}
	s, err := source.New(repo, layouts...)
	if err != nil {
		t.Fatal(err)
	}
	gates, err := s.List(t.Context(), "kube-apiserver", domain.ResolvedSource{Commit: kubeCommit})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, g := range gates {
		names = append(names, g.Name)
	}
	if want := []string{"SampleGeneric", "SampleDeprecated"}; !slices.Equal(names, want) {
		t.Errorf("List = %q, want %q", names, want)
	}
	if _, err := s.List(t.Context(), "etcd", domain.ResolvedSource{Commit: etcdCommit}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("List when no layout fits: %v, want ErrNotFound", err)
	}
}

func TestLayoutsRejectInvalidDefinitions(t *testing.T) {
	const fits = `conditions: [{fact: "file:a.go", op: present}]`
	for name, b := range map[string]string{
		"unknown field":      "layouts:\n  - {name: a, marker: a.go, files: [a.go], " + fits + "}\n",
		"no name":            "layouts:\n  - {files: [a.go], " + fits + "}\n",
		"duplicate name":     "layouts:\n  - {name: a, files: [a.go], " + fits + "}\n  - {name: a, files: [b.go], " + fits + "}\n",
		"no condition":       "layouts:\n  - {name: a, files: [a.go]}\n",
		"no file":            "layouts:\n  - {name: a, " + fits + "}\n",
		"outside the source": "layouts:\n  - {name: a, files: [../a.go], " + fits + "}\n",
		"condition outside":  "layouts:\n  - {name: a, files: [a.go], conditions: [{fact: \"file:/etc/passwd\", op: present}]}\n",
		"other fact":         "layouts:\n  - {name: a, files: [a.go], conditions: [{fact: \"go:version\", op: present}]}\n",
		"other operator":     "layouts:\n  - {name: a, files: [a.go], conditions: [{fact: \"file:a.go\", op: contains, value: x}]}\n",
	} {
		t.Run(name, func(t *testing.T) {
			layouts, err := source.LoadLayouts([]byte(b))
			if err == nil {
				_, err = source.New(repo, layouts...)
			}
			if err == nil {
				t.Error("LoadLayouts and New returned no error")
			}
		})
	}
}

// failingReader は、どのファイルにも err を返す FileReader。
type failingReader struct{ err error }

func (r failingReader) ReadFile(context.Context, domain.ResolvedSource, string) ([]byte, error) {
	return nil, r.err
}

// 条件のファイルを読めない（ないのとは違う）ときは、その誤りを返す。
func TestListReturnsReadErrors(t *testing.T) {
	broken := errors.New("disk error")
	s, err := source.New(failingReader{broken})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(t.Context(), "kube-apiserver", domain.ResolvedSource{Commit: kubeCommit}); !errors.Is(err, broken) {
		t.Errorf("List = %v, want %v", err, broken)
	}
}
