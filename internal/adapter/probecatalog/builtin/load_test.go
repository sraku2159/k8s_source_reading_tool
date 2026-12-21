package builtin

import (
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestLoad(t *testing.T) {
	in := `
sources:
  - {name: "v1", commit: c1}
probes:
  - id: entry
    component: comp
    function: pkg.F
    condition: "len(x) > 0"
    stepKind: kind
    extract:
      - {name: key, expr: "x[0]"}
  - id: ret
    component: comp
    function: pkg.F
    return: true
    stepKind: kind
    description: "F から戻る。"
  - id: line
    component: comp
    function: pkg.F
    file: f.go
    lines: {"v1": 12}
    stepKind: kind
`
	got, err := load([]byte(in))
	if err != nil {
		t.Fatalf("load() = %v", err)
	}
	want := definitions{
		sources: map[string]sourceVersion{"c1": "v1"},
		probes: []domain.Probe{
			{ID: "entry", Component: "comp", Function: "pkg.F", Detail: domain.DetailStep, Condition: "len(x) > 0", StepKind: "kind",
				Extract: []domain.Extraction{{Name: "key", Expr: "x[0]"}}},
			{ID: "ret", Component: "comp", Function: "pkg.F", Return: true, Detail: domain.DetailStep, StepKind: "kind", Description: "F から戻る。"},
		},
		lines: []lineProbe{{
			probe: domain.Probe{ID: "line", Component: "comp", Function: "pkg.F", File: "f.go", Detail: domain.DetailStep, StepKind: "kind"},
			lines: map[sourceVersion]int{"v1": 12},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("load() = %+v, want %+v", got, want)
	}
}

func TestLoadRejects(t *testing.T) {
	cases := map[string]string{
		"unknown field":   "probes:\n  - id: p\n    detail: full\n",
		"unknown source":  "probes:\n  - {id: p, file: f.go, lines: {v9: 1}}\n",
		"line no file":    "sources: [{name: v1, commit: c}]\nprobes:\n  - {id: p, lines: {v1: 1}}\n",
		"line and return": "sources: [{name: v1, commit: c}]\nprobes:\n  - {id: p, file: f.go, return: true, lines: {v1: 1}}\n",
		"source no name":  "sources: [{commit: c}]\n",
		"not yaml":        "probes: [\n",
	}
	for name, in := range cases {
		if _, err := load([]byte(in)); err == nil {
			t.Errorf("%s: load() = nil error, want an error", name)
		}
	}
}

// 組み込みの定義（probes.yaml）は読める。
func TestBuiltinDefinitionsLoad(t *testing.T) {
	d, err := load(probesYAML)
	if err != nil {
		t.Fatalf("load(probes.yaml) = %v", err)
	}
	if len(d.sources) == 0 || len(d.probes) == 0 || len(d.lines) == 0 {
		t.Errorf("probes.yaml: %d sources, %d probes, %d lines, want some of each", len(d.sources), len(d.probes), len(d.lines))
	}
}
