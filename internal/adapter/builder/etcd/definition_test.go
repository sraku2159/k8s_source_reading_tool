package etcd_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
)

func TestLoadDefinitionRejectsInvalidFiles(t *testing.T) {
	layoutOf := func(fields string) string { return "layouts: [{id: a, " + fields + "}]\n" }
	const variable = "gitShaVariable: example.com/etcd/version.GitSHA"
	if _, err := etcd.LoadDefinition([]byte(layoutOf(variable))); err != nil {
		t.Fatalf("LoadDefinition of a valid file: %v", err)
	}
	const gopath = variable + ", modules: gopath"
	if _, err := etcd.LoadDefinition([]byte(layoutOf(gopath + ", gopathSrc: cmd/vendor, importPath: github.com/coreos/etcd"))); err != nil {
		t.Fatalf("LoadDefinition of a valid GOPATH layout: %v", err)
	}
	for name, body := range map[string]string{
		"not yaml":                "layouts: [",
		"no layouts":              "{}",
		"unknown field":           layoutOf(variable + ", script: make"),
		"no ID":                   "layouts: [{" + variable + "}]",
		"unknown operator":        layoutOf(variable + ", conditions: [{fact: 'file:a', op: newer}]"),
		"unknown fact":            layoutOf(variable + ", conditions: [{fact: 'go:version', op: present}]"),
		"file outside the source": layoutOf(variable + ", conditions: [{fact: 'file:../a', op: present}]"),
		"dir outside the source":  layoutOf(variable + ", dir: ../server"),
		"absolute dir":            layoutOf(variable + ", dir: /server"),
		"no variable":             layoutOf("dir: server"),
		"variable without a name": layoutOf("gitShaVariable: version"),
		"unknown modules":         layoutOf(variable + ", modules: readonly"),
		"no GOPATH src":           layoutOf(gopath + ", importPath: example.com/etcd"),
		"GOPATH src outside":      layoutOf(gopath + ", gopathSrc: ../vendor, importPath: example.com/etcd"),
		"no import path":          layoutOf(gopath + ", gopathSrc: cmd/vendor"),
		"flag as an import path":  layoutOf(gopath + ", gopathSrc: cmd/vendor, importPath: -toolexec=x"),
		"import path pattern":     layoutOf(gopath + ", gopathSrc: cmd/vendor, importPath: example.com/..."),
		"GOPATH src with modules": layoutOf(variable + ", gopathSrc: cmd/vendor"),
		"import path of modules":  layoutOf(variable + ", importPath: example.com/etcd"),
		"more linker flags":       layoutOf("gitShaVariable: 'a.B=1 -extld=x a.C'"),
	} {
		if _, err := etcd.LoadDefinition([]byte(body)); err == nil {
			t.Errorf("%s: LoadDefinition returned no error", name)
		}
	}
}

// Builder は、渡した定義のディレクトリと変数でビルドする。
func TestPlanUsesTheDefinition(t *testing.T) {
	d, err := etcd.LoadDefinition([]byte("layouts: [{id: a, conditions: [{fact: 'file:main.go', op: contains, value: module}], dir: cmd/etcd, gitShaVariable: example.com/v.SHA}]"))
	if err != nil {
		t.Fatal(err)
	}
	dir := layout(t, "main.go", "cmd/etcd/main.go")
	p, err := etcd.Builder{Definition: func() etcd.Definition { return d }}.Plan(source(dir), etcd.Target)
	if err != nil {
		t.Fatal(err)
	}
	ran, args, out, err := runPlan(t, p)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if want := filepath.Join(dir, "cmd", "etcd"); ran != want {
		t.Errorf("go ran in %q, want %q", ran, want)
	}
	if want := "-ldflags=-X=example.com/v.SHA=" + commit[:7]; !slices.Contains(args, want) {
		t.Errorf("go args = %q, want %q", args, want)
	}
}
