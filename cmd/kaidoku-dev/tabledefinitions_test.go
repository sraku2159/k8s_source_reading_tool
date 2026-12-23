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
layouts: [{syntax: hugo, pagesDir: docs}]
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
	if f := docs(); !slices.Equal(f.Branches, []string{"main"}) || len(f.Layouts) != 1 || f.Layouts[0].PagesDir != "docs" {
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
