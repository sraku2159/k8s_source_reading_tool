package main

import (
	"reflect"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
)

const (
	layoutYAML = `layouts:
  - name: etcd
    conditions: [{fact: "file:features.go", op: present}]
    files: [features.go]
`
	docsYAML = `branches: [main]
`
	binaryYAML = `debugSections: [{prefix: .debug_, decode: plain}]
goroutineRegisters:
  - {name: amd64, arch: amd64, register: 1}
  - {name: arm64, arch: arm64, register: 2}
runtimeFields:
  - {name: itab-type, names: [{type: a.Itab, field: T}]}
  - {name: type-size, names: [{type: a.Type, field: S}]}
  - {name: pointer-elem, names: [{type: a.Ptr, field: E}]}
`
)

// 種類の型の置き場所、送信のテンプレート、起動オプションの定義の行を並べる順を、外の定義で足し、置き換えられる。
func TestSourceAndSubmitDefinitionsCanBeReplaced(t *testing.T) {
	dir := writeDefinitions(t, map[string]string{
		"kind-definitions/x.yaml": `layouts:
  - {name: mine, conditions: [{fact: "file:go.mod", op: present}], roots: [{groupsDir: api, informers: {dir: informers}}]}
`,
		"object-templates/x.yaml": `templates:
  - {name: deployment, kind: Deployment, apiVersions: [apps/v1], manifest: "metadata: {name: mine}"}
`,
		"flag-definitions/x.yaml": `commandDirs: ["commands/{component}"]
`,
	})
	report, err := definitionReport(definitions.Read(dir))
	if err != nil {
		t.Fatal(err)
	}
	if used, problems := definitionLines(report); len(used) != 3 || len(problems) != 0 {
		t.Fatalf("used %q, problems %q, want three kinds", used, problems)
	}
	env := Env{WorkDir: t.TempDir(), Definitions: definitions.Open(dir)}
	informers, err := newInformerLocator(env)
	if err != nil {
		t.Fatal(err)
	}
	for typeFile, want := range map[string]string{
		"api/apps/v1/types.go": "informers/apps/v1/interface.go",
		"pkg/api/v1/types.go":  "pkg/client/informers/informers_generated/externalversions/core/v1/interface.go",
	} {
		if file, _, ok := informers(typeFile); !ok || file != want {
			t.Errorf("informer file of %s = %q %v, want %q", typeFile, file, ok, want)
		}
	}
	templates, err := objectTemplateDefinitions.Current(env.Definitions)
	if err != nil {
		t.Fatal(err)
	}
	if ts := templates(); ts[0].Manifest != "metadata: {name: mine}" || len(ts) != 3 {
		t.Errorf("templates = %+v, want the external deployment and the other built-in ones", ts)
	}
	places, err := definitions.CurrentWhole(flagDefinitionPlaces, env.Definitions)
	if err != nil {
		t.Fatal(err)
	}
	if p := places(); !slices.Equal(p.CommandDirs, []string{"commands/{component}"}) || len(p.LaterDirs) != 0 {
		t.Errorf("places = %+v, want the external ones", p)
	}
}

// feature gate の置き場所、公式ドキュメントの読み方、バイナリの読み方を、外の定義で置き換えられる。
func TestTablesCanBeReplaced(t *testing.T) {
	dir := writeDefinitions(t, map[string]string{
		"featuregates/x.yaml": layoutYAML, "docs/x.yaml": docsYAML, "binary/x.yaml": binaryYAML,
	})
	report, err := definitionReport(definitions.Read(dir))
	if err != nil {
		t.Fatal(err)
	}
	used, problems := definitionLines(report)
	if len(used) != 3 || len(problems) != 0 {
		t.Fatalf("used %q, problems %q, want three replaced kinds", used, problems)
	}
	store := definitions.Open(dir)
	layouts, err := featureGateDefinitions.Current(store)
	if err != nil {
		t.Fatal(err)
	}
	if ls := layouts(); len(ls) != 2 || ls[0].Name != "kubernetes" || !slices.Equal(ls[1].Files, []string{"features.go"}) {
		t.Errorf("layouts = %+v, want the built-in kubernetes and the external etcd", ls)
	}
	docs, err := definitions.CurrentWhole(docsDefinitions, store)
	if err != nil {
		t.Fatal(err)
	}
	if f := docs(); !slices.Equal(f.Branches, []string{"main"}) || len(f.Shortcodes) != 0 {
		t.Errorf("docs format = %+v, want the external one", f)
	}
	external, err := binfo.Load([]byte(binaryYAML))
	if err != nil {
		t.Fatal(err)
	}
	binary, err := definitions.CurrentWhole(binaryDefinitions, store)
	if err != nil {
		t.Fatal(err)
	}
	if got := binary(); !reflect.DeepEqual(got, external) {
		t.Errorf("binary definitions = %+v, want the external ones", got)
	}
}
