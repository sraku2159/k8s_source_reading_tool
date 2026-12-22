package domain_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	parentGoid = domain.FactKey("dwarf-field:runtime.g#parentGoid")
	goid       = domain.FactKey("dwarf-field:runtime.g#goid")
)

func TestGoroutineFacts(t *testing.T) {
	probes := []domain.Probe{
		{Condition: "runtime.curg.goid > 0 && len(x) > 0", Extract: []domain.Extraction{{Name: "a", Expr: "x.curg.goid"}, {Name: "p", Expr: "runtime.curg.parentGoid"}}},
		{Extract: []domain.Extraction{{Name: "p", Expr: "runtime.curg.parentGoid"}, {Name: "bad", Expr: "x.("}}},
	}
	if got, want := domain.GoroutineFacts(probes), []domain.FactKey{goid, parentGoid}; !slices.Equal(got, want) {
		t.Errorf("GoroutineFacts = %q, want %q", got, want)
	}
	if got := domain.GoroutineFacts([]domain.Probe{{Extract: []domain.Extraction{{Name: "n", Expr: "pod.Name"}}}}); got != nil {
		t.Errorf("GoroutineFacts without runtime.curg = %q, want none", got)
	}
}

func TestFitProbes(t *testing.T) {
	name := domain.Extraction{Name: "name", Expr: "pod.Name"}
	parent := domain.Extraction{Name: "parentGoroutine", Expr: "runtime.curg.parentGoid"}
	probe := domain.Probe{ID: "bind", Function: "f", Extract: []domain.Extraction{name, parent}}
	conditional := domain.Probe{ID: "child", Function: "g", Condition: "runtime.curg.parentGoid == 1"}
	facts := func(set func(*domain.Facts)) domain.Facts {
		var f domain.Facts
		set(&f)
		return f
	}
	for _, tc := range []struct {
		name  string
		facts domain.Facts
		want  domain.FittedProbes
	}{
		{"the field exists", facts(func(f *domain.Facts) { f.Set(parentGoid, "uint64") }),
			domain.FittedProbes{Probes: []domain.Probe{probe, conditional}}},
		{"not known", facts(func(f *domain.Facts) { f.SetUnknown(parentGoid, "no DWARF") }),
			domain.FittedProbes{Probes: []domain.Probe{probe, conditional}}},
		{"no such field", facts(func(f *domain.Facts) { f.SetAbsent(parentGoid) }),
			domain.FittedProbes{
				Probes:  []domain.Probe{{ID: "bind", Function: "f", Extract: []domain.Extraction{name}}},
				Missing: []domain.MissingValue{{Probe: "bind", Name: "parentGoroutine", Expr: parent.Expr, Fact: parentGoid}},
				Unplaced: []domain.UnplacedProbe{{Probe: conditional, Point: domain.ProbeEntry, Reason: domain.UnplacedVariableMissing,
					Variables: []string{"runtime.curg.parentGoid"}}},
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := domain.FitProbes([]domain.Probe{probe, conditional}, tc.facts); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("FitProbes = %+v, want %+v", got, tc.want)
			}
		})
	}
	if len(probe.Extract) != 2 {
		t.Errorf("FitProbes changed its input: %+v", probe)
	}
}
