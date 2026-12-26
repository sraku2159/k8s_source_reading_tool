package source_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/source"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 組み込みの置き場所（layouts.yaml）。参照先にないファイルは黙って飛ばすので、パスの誤字に気づけるよう、すべて比べる。
func TestLayouts(t *testing.T) {
	present := func(path string) []domain.Condition {
		return []domain.Condition{{Fact: domain.FactKey("file:" + path), Op: domain.OpPresent}}
	}
	want := []source.Layout{
		{
			Name:       "kubernetes",
			Conditions: present("pkg/features/kube_features.go"),
			Files: []string{
				"pkg/features/kube_features.go",
				"staging/src/k8s.io/apiserver/pkg/features/kube_features.go",
				"staging/src/k8s.io/apiextensions-apiserver/pkg/features/kube_features.go",
				"staging/src/k8s.io/client-go/features/known_features.go",
				"staging/src/k8s.io/component-base/logs/api/v1/kube_features.go",
				"staging/src/k8s.io/component-base/metrics/features/kube_features.go",
				"staging/src/k8s.io/component-base/zpages/features/kube_features.go",
				"staging/src/k8s.io/controller-manager/pkg/features/kube_features.go",
			},
		},
		{
			Name:       "etcd",
			Conditions: present("server/features/etcd_features.go"),
			Files:      []string{"server/features/etcd_features.go"},
		},
	}
	if got := source.Layouts(); !reflect.DeepEqual(got, want) {
		t.Errorf("Layouts =\n%+v\nwant\n%+v", got, want)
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
	s, err := source.New(repo, sourceversion.KubeVersionRules, layouts...)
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
				_, err = source.New(repo, sourceversion.KubeVersionRules, layouts...)
			}
			if err == nil {
				t.Error("LoadLayouts and New returned no error")
			}
		})
	}
}

// failingBrowser は、どのファイルとディレクトリにも err を返す Browser。
type failingBrowser struct{ err error }

func (b failingBrowser) ReadFile(context.Context, domain.ResolvedSource, string) ([]byte, error) {
	return nil, b.err
}

func (b failingBrowser) ListDir(context.Context, domain.ResolvedSource, string) ([]domain.DirEntry, error) {
	return nil, b.err
}

// 条件のファイルを読めない（ないのとは違う）ときは、そのエラーを返す。
func TestListReturnsReadErrors(t *testing.T) {
	broken := errors.New("disk error")
	s, err := source.New(failingBrowser{broken}, sourceversion.KubeVersionRules)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(t.Context(), "kube-apiserver", domain.ResolvedSource{Commit: kubeCommit}); !errors.Is(err, broken) {
		t.Errorf("List = %v, want %v", err, broken)
	}
}

// 置き場所が変わったら、前に読んだ参照先も、新しい置き場所で読み直す。
func TestNewFromFollowsTheCurrentLayouts(t *testing.T) {
	layouts := source.Layouts()
	s, err := source.NewFrom(repo, sourceversion.KubeVersionRules, func() []source.Layout { return layouts })
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		t.Helper()
		gates, err := s.List(t.Context(), "kube-apiserver", domain.ResolvedSource{Commit: kubeCommit})
		if err != nil {
			t.Fatal(err)
		}
		return len(gates)
	}
	all := count()
	layouts = source.Layouts()
	layouts[0].Files = []string{"staging/src/k8s.io/apiserver/pkg/features/kube_features.go"}
	if got := count(); got != 2 || got == all {
		t.Errorf("got %d feature gates with the new layout, want 2 (the built-in layout gave %d)", got, all)
	}
	layouts = source.Layouts()
	if got := count(); got != all {
		t.Errorf("got %d feature gates after going back, want %d", got, all)
	}
	layouts = nil
	if _, err := s.List(t.Context(), "kube-apiserver", domain.ResolvedSource{Commit: kubeCommit}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("List without layouts: %v, want ErrNotFound", err)
	}
	if _, err := source.NewFrom(repo, sourceversion.KubeVersionRules, nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("NewFrom without layouts: %v, want ErrInvalidArgument", err)
	}
}
