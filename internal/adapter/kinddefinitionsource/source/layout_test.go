package source_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kinddefinitionsource/source"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 組み込みの置き場所（layouts.yaml）。参照先にないディレクトリはエラーにせずに飛ばすので、パスの誤字に気づけるよう、すべて比べる。
func TestLayouts(t *testing.T) {
	const (
		apiTypes   = domain.FactKey("file:staging/src/k8s.io/api/core/v1/types.go")
		oldTypes   = domain.FactKey("file:pkg/api/v1/types.go")
		oldFactory = "pkg/client/informers/informers_generated/externalversions"
	)
	staging := []source.Root{
		{GroupsDir: "staging/src/k8s.io/apiextensions-apiserver/pkg/apis"},
		{GroupsDir: "staging/src/k8s.io/kube-aggregator/pkg/apis"},
	}
	want := []source.Layout{
		{
			Name:       "kubernetes",
			Conditions: []domain.Condition{{Fact: apiTypes, Op: domain.OpPresent}},
			Roots: append([]source.Root{
				{GroupsDir: "staging/src/k8s.io/api", Informers: source.Informers{Dir: "staging/src/k8s.io/client-go/informers"}},
				{GroupsDir: "staging/src/k8s.io/apiextensions-api/pkg/apis"},
			}, staging...),
		},
		{
			Name:       "kubernetes-before-api-module",
			Conditions: []domain.Condition{{Fact: apiTypes, Op: domain.OpAbsent}, {Fact: oldTypes, Op: domain.OpPresent}},
			Roots: append([]source.Root{
				{GroupDir: "pkg/api", Informers: source.Informers{Dir: oldFactory, Group: "core"}},
				{GroupsDir: "pkg/apis", Informers: source.Informers{Dir: oldFactory}},
			}, staging...),
		},
	}
	if got := source.Layouts(); !reflect.DeepEqual(got, want) {
		t.Errorf("Layouts =\n%+v\nwant\n%+v", got, want)
	}
}

// informer のファイルは、参照先に合う置き場所だけから決める。
func TestInformerFile(t *testing.T) {
	const (
		current = "staging/src/k8s.io/client-go/informers"
		old     = "pkg/client/informers/informers_generated/externalversions"
	)
	newer, older := newRepo(), &repo{files: map[string]string{"pkg/api/v1/types.go": "package v1\n"}}
	for _, c := range []struct {
		repo                *repo
		typeFile, file, dir string
	}{
		{newer, "staging/src/k8s.io/api/core/v1/types.go", current + "/core/v1/interface.go", current},
		{newer, "staging/src/k8s.io/api/apps/v1/types.go", current + "/apps/v1/interface.go", current},
		{newer, "staging/src/k8s.io/api/apiserverinternal/v1alpha1/t.go", current + "/apiserverinternal/v1alpha1/interface.go", current},
		{newer, "staging/src/k8s.io/api/types.go", "", ""},
		{newer, "staging/src/k8s.io/kube-aggregator/pkg/apis/apiregistration/v1/types.go", "", ""},
		{newer, "pkg/api/v1/types.go", "", ""},
		{newer, "types.go", "", ""},
		{older, "pkg/api/v1/types.go", old + "/core/v1/interface.go", old},
		{older, "pkg/apis/extensions/v1beta1/types.go", old + "/extensions/v1beta1/interface.go", old},
		{older, "pkg/apis/core/types.go", "", ""},
		{&repo{}, "staging/src/k8s.io/api/core/v1/types.go", "", ""},
	} {
		file, dir, ok, err := newSource(t, c.repo).InformerFile(t.Context(), commit, c.typeFile)
		if err != nil || file != c.file || dir != c.dir || ok != (c.file != "") {
			t.Errorf("InformerFile(%q) = %q, %q, %v, %v, want %q, %q", c.typeFile, file, dir, ok, err, c.file, c.dir)
		}
	}
}

func TestLayoutErrors(t *testing.T) {
	const valid = `layouts:
  - name: a
    conditions: [{fact: "file:go.mod", op: present}]
    roots: [{groupsDir: api, informers: {dir: informers}}]
`
	replace := func(from, to string) string { return strings.Replace(valid, from, to, 1) }
	for name, c := range map[string]struct{ yaml, want string }{
		"no conditions":           {replace(`[{fact: "file:go.mod", op: present}]`, "[]"), "conditions and roots are required"},
		"no roots":                {replace("[{groupsDir: api, informers: {dir: informers}}]", "[]"), "conditions and roots are required"},
		"no directory":            {replace("groupsDir: api, ", ""), "either groupsDir or groupDir"},
		"condition of a value":    {replace("op: present", "op: contains, value: x"), "only present and absent"},
		"condition of a flag":     {replace("file:go.mod", "flag:--port"), "unknown fact"},
		"path out of the source":  {replace("groupsDir: api", "groupsDir: ../api"), "not a clean path"},
		"informers out of source": {replace("dir: informers", "dir: /informers"), "not a clean path"},
		"group without informers": {replace("dir: informers", "group: core"), "has no informers.dir"},
		"group with a slash":      {replace("dir: informers", "dir: informers, group: a/b"), "not a directory name"},
		"same name":               {valid + strings.TrimPrefix(valid, "layouts:\n"), "a"},
	} {
		t.Run(name, func(t *testing.T) {
			ls, err := source.LoadLayouts([]byte(c.yaml))
			if err == nil {
				err = source.Kind().Validate(ls)
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %v, want %q", err, c.want)
			}
		})
	}
	if _, err := source.LoadLayouts([]byte("layouts:\n  - {name: a, script: x}\n")); err == nil {
		t.Error("LoadLayouts accepted an unknown field")
	}
	if err := source.Kind().Validate(source.Layouts()); err != nil {
		t.Errorf("built-in layouts: %v", err)
	}
}
