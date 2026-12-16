package usecase

import (
	"slices"
	"testing"
)

func TestOverridePlan(t *testing.T) {
	for _, c := range []struct {
		name               string
		applied, next      []string
		clear, wantPending []string
	}{
		{"from nothing", nil, []string{"a.go", "b.go"}, nil, []string{"a.go", "b.go"}},
		{"to nothing", []string{"a.go", "b.go"}, nil, []string{"a.go", "b.go"}, []string{"a.go", "b.go"}},
		{"overlapping", []string{"a.go", "b.go"}, []string{"b.go", "c.go"}, []string{"a.go"}, []string{"a.go", "b.go", "c.go"}},
		{"disjoint", []string{"a.go"}, []string{"c.go"}, []string{"a.go"}, []string{"a.go", "c.go"}},
		{"same", []string{"a.go"}, []string{"a.go"}, nil, []string{"a.go"}},
		// 前の切り替えに失敗して、渡したかもしれないファイルが和のまま残っている。
		{"after a failed switch", []string{"a.go", "b.go", "c.go"}, []string{"b.go"}, []string{"a.go", "c.go"}, []string{"a.go", "b.go", "c.go"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			applied := slices.Clone(c.applied)
			clear, pending := overridePlan(applied, c.next)
			if !slices.Equal(clear, c.clear) || !slices.Equal(pending, c.wantPending) {
				t.Errorf("overridePlan(%q, %q) = %q, %q, want %q, %q", c.applied, c.next, clear, pending, c.clear, c.wantPending)
			}
			if !slices.Equal(applied, c.applied) {
				t.Errorf("overridePlan changed applied to %q", applied)
			}
		})
	}
}
