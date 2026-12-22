package main

import (
	"context"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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

// feature gate の置き場所、公式ドキュメントの読み方、バイナリの読み方を、外の定義で置き換えられる。
func TestTablesCanBeReplaced(t *testing.T) {
	dir := writeDefinitions(t, map[string]string{
		"featuregates/x.yaml": layoutYAML, "docs/x.yaml": docsYAML, "binary/x.yaml": binaryYAML,
	})
	reports, unused, err := definitionReport(definitions.Read(dir))
	if err != nil {
		t.Fatal(err)
	}
	used, problems := definitionLines(reports, unused)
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
	docs, err := docsDefinitions.CurrentWhole(store)
	if err != nil {
		t.Fatal(err)
	}
	if f := docs(); !slices.Equal(f.Branches, []string{"main"}) || len(f.Shortcodes) != 0 {
		t.Errorf("docs format = %+v, want the external one", f)
	}
}

// バイナリの読み方は、Delve とスナップショットのヘルパーにも、外の定義で置き換えたものが届く。
func TestBinaryDefinitionsReachTheirUsers(t *testing.T) {
	dir := writeDefinitions(t, map[string]string{"binary/x.yaml": binaryYAML})
	external, err := binfo.Load([]byte(binaryYAML))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		store *definitions.Store
		want  binfo.Definitions
	}{{"external", definitions.Open(dir), external}, {"built-in", nil, binfo.Builtin()}} {
		cfg, err := delveConfig(Env{Definitions: tc.store})
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Binaries(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: Delve reads binaries with %+v, want %+v", tc.name, got, tc.want)
		}
	}
	args := forksnapDefinitionArgs(definitions.Open(dir))
	if !slices.Equal(args, []string{"-definitions", dir}) || forksnapDefinitionArgs(nil) != nil {
		t.Errorf("helper args = %q, want -definitions %s only with external definitions", args, dir)
	}
	// ヘルパーは -definitions を受け取り、次の誤り（読めないバイナリ）まで進む。
	missing := filepath.Join(dir, "missing")
	args = append(append([]string{forksnapCommand}, args...), "-pid", "1", "-binary", missing)
	if err := run(context.Background(), args, io.Discard); err == nil || !strings.Contains(err.Error(), missing) {
		t.Errorf("run forksnap = %v, want an error about %s", err, missing)
	}
}
