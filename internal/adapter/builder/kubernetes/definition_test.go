package kubernetes_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestLoadDefinitionRejectsInvalidFiles(t *testing.T) {
	file := func(variant, overlay string) string {
		return "debugVariants: [{id: a, " + variant + "}]\noverlays: [{id: a, " + overlay + "}]\n"
	}
	const vars, mode = "vars: ['DBG=1']", "mode: goflags"
	if _, err := kubernetes.LoadDefinition([]byte(file(vars, mode))); err != nil {
		t.Fatalf("LoadDefinition of a valid file: %v", err)
	}
	for name, body := range map[string]string{
		"not yaml":                "debugVariants: [",
		"no debugVariants":        "overlays: [{id: a, mode: goflags}]",
		"no overlays":             "debugVariants: [{id: a}]",
		"unknown field":           file(vars+", script: make", mode),
		"duplicate variant IDs":   "debugVariants: [{id: a}, {id: a}]\noverlays: [{id: a, mode: goflags}]",
		"duplicate overlay IDs":   "debugVariants: [{id: a}]\noverlays: [{id: a, mode: goflags}, {id: a, mode: goflags}]",
		"unknown operator":        file(vars+", conditions: [{fact: 'file:a', op: newer}]", mode),
		"unknown overlay op":      file(vars, mode+", conditions: [{fact: 'file:a', op: newer}]"),
		"unknown fact":            file(vars+", conditions: [{fact: 'go:version', op: present}]", mode),
		"file outside the source": file(vars, mode+", conditions: [{fact: 'file:../a', op: present}]"),
		"variable we set":         file("vars: ['WHAT=cmd/x']", mode),
		"GOFLAGS":                 file("vars: ['GOFLAGS=-overlay=x']", mode),
		"command in GOFLAGS":      file("vars: ['GOFLAGS=$(id)']", mode),
		"another flag in GOFLAGS": file("vars: ['GOFLAGS=-toolexec=x']", mode),
		"not a variable":          file("vars: ['-f']", mode),
		"variable twice":          file("vars: ['DBG=1', 'DBG=2']", mode),
		"command in make":         file("vars: ['GOGCFLAGS=$(shell id)']", mode),
		"external linker":         file("vars: ['GOLDFLAGS=-linkmode=external -extld=/tmp/x']", mode),
		"compiler output":         file("vars: ['GOGCFLAGS=all=-N -o=/tmp/x']", mode),
		"line break":              file(`vars: ["DBG=1\nx"]`, mode),
		"unknown mode":            file(vars, "mode: patch"),
		"cgo":                     file("vars: ['CGO_ENABLED=1']", mode),
		"unknown library":         file(vars+", standardLibrary: go install std", mode),
		"unknown symbols":         file(vars+", keepSymbols: -s=false", mode),
	} {
		if _, err := kubernetes.LoadDefinition([]byte(body)); err == nil {
			t.Errorf("%s: LoadDefinition returned no error", name)
		}
	}
}

// Builder は、渡した定義の変数と、書き換えたソースの渡し方を使う。
func TestPlanUsesTheDefinition(t *testing.T) {
	d, err := kubernetes.LoadDefinition([]byte(`
debugVariants: [{id: a, vars: ["GOLDFLAGS="]}]
overlays:
  - {id: none, conditions: [{fact: "file:hack/lib/golang.sh", op: contains, value: "all=-N -l"}], mode: unsupported}
  - {id: rest, conditions: [{fact: "file:go.work", op: present}], mode: goflags}
`))
	if err != nil {
		t.Fatal(err)
	}
	b := kubernetes.Builder{Definition: func() kubernetes.Definition { return d }}
	src := domain.BuildSource{Dir: sourceDir(t, "v1.36.0"), GoVersion: "1.26.2"}
	p, err := b.Plan(src, "cmd/kube-proxy")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"mise", "exec", "go@1.26.2", "--", "make", "WHAT=cmd/kube-proxy", "GOLDFLAGS="}; !reflect.DeepEqual(p.Command.Args, want) {
		t.Errorf("args = %q, want %q", p.Command.Args, want)
	}
	// v1.36.0 は unsupported に合い、v1.15.0 はどの候補にも合わない。
	for _, tag := range []string{"v1.36.0", "v1.15.0"} {
		dir := sourceDir(t, tag)
		src := domain.BuildSource{Dir: dir, GoVersion: "1.26.2", Edit: "abc", Overlay: filepath.Join(dir, "overlay.json")}
		if p, err := b.Plan(src, "cmd/kube-proxy"); err == nil {
			t.Errorf("%s: Plan with an edit = %q, want an error", tag, p.Command.Args)
		} else if !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: err = %v, want ErrInvalidArgument", tag, err)
		}
	}
}
