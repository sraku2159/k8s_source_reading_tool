package builtin

import (
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestLoad(t *testing.T) {
	in := `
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
    function: "pkg.(*T[string]).M"
    file: f.go
    anchor: {at: "x := 1", before: "y := 2"}
    stepKind: kind
  - id: gen
    component: comp
    function: "a/pkg.(*T[string]).Add"
    generated: true
    stepKind: kind
`
	got, err := load([]byte(in))
	if err != nil {
		t.Fatalf("load() = %v", err)
	}
	want := []definition{
		{
			probe: domain.Probe{ID: "entry", Component: "comp", Function: "pkg.F", Detail: domain.DetailStep, Condition: "len(x) > 0", StepKind: "kind",
				Extract: []domain.Extraction{{Name: "key", Expr: "x[0]"}}},
			point: domain.ProbeEntry, pkg: "pkg", fn: "F",
		},
		{
			probe: domain.Probe{ID: "ret", Component: "comp", Function: "pkg.F", Return: true, Detail: domain.DetailStep, StepKind: "kind", Description: "F から戻る。"},
			point: domain.ProbeReturn, pkg: "pkg", fn: "F",
		},
		{
			probe: domain.Probe{ID: "line", Component: "comp", Function: "pkg.(*T[string]).M", File: "f.go", Detail: domain.DetailStep, StepKind: "kind"},
			point: domain.ProbeLine, pkg: "pkg", recv: "T", fn: "M",
			anchor: lineAnchor{At: "x := 1", Before: "y := 2"},
		},
		{
			probe: domain.Probe{ID: "gen", Component: "comp", Function: "a/pkg.(*T[string]).Add", Detail: domain.DetailStep, StepKind: "kind"},
			point: domain.ProbeEntry, pkg: "a/pkg", recv: "T", fn: "Add", generated: true,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("load() = %+v, want %+v", got, want)
	}
}

func TestLoadRejects(t *testing.T) {
	cases := map[string]string{
		"unknown field":     "probes:\n  - id: p\n    detail: full\n",
		"old lines":         "probes:\n  - {id: p, file: f.go, lines: {v1: 1}}\n",
		"old sources":       "sources: [{name: v1, commit: c}]\n",
		"anchor no file":    "probes:\n  - {id: p, function: pkg.F, anchor: {at: x}}\n",
		"anchor no at":      "probes:\n  - {id: p, function: pkg.F, file: f.go, anchor: {before: x}}\n",
		"anchor no name":    "probes:\n  - {id: p, function: pkg, file: f.go, anchor: {at: x}}\n",
		"anchor and return": "probes:\n  - {id: p, function: pkg.F, file: f.go, return: true, anchor: {at: x}}\n",
		"anchor generated":  "probes:\n  - {id: p, function: pkg.F, file: f.go, generated: true, anchor: {at: x}}\n",
		"file no anchor":    "probes:\n  - {id: p, function: pkg.F, file: f.go}\n",
		"entry no name":     "probes:\n  - {id: p, function: pkg}\n",
		"not yaml":          "probes: [\n",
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
	points := map[domain.ProbePoint]int{}
	for _, x := range d {
		points[x.point]++
	}
	if points[domain.ProbeEntry] == 0 || points[domain.ProbeLine] == 0 || points[domain.ProbeReturn] == 0 {
		t.Errorf("probes.yaml: %v definitions by point, want some of each", points)
	}
}
