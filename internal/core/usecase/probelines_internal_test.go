package usecase

import (
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestMoveProbeLines(t *testing.T) {
	const f = "pkg/a.go"
	// コミットの中身の3行目に1行足し、5行目を書き換えたバージョン。
	lm := domain.NewLineMap([]byte("1\n2\n3\n4\n5\n6\n"), []byte("1\n2\nadded\n3\n4\nfive\n6\n"))
	line := func(id domain.ProbeID, file string, n int) domain.Probe {
		return domain.Probe{ID: id, Component: "c", Function: "f", File: file, Line: n}
	}
	entry := domain.Probe{ID: "entry", Component: "c", Function: "f"}
	ret := domain.Probe{ID: "return", Component: "c", Function: "f", Return: true}
	for _, c := range []struct {
		name        string
		probes      []domain.Probe
		maps        map[string]domain.LineMap
		wantLines   []int // 返した probes の Line の並び
		wantDropped []domain.ProbeID
	}{
		{"no maps", []domain.Probe{line("a", f, 4), entry}, nil, []int{4, 0}, nil},
		{"moves after the added line", []domain.Probe{line("a", f, 1), line("b", f, 3), line("c", f, 6)}, map[string]domain.LineMap{f: lm}, []int{1, 4, 7}, nil},
		{"drops a rewritten line", []domain.Probe{line("a", f, 5), line("b", f, 4)}, map[string]domain.LineMap{f: lm}, []int{5}, []domain.ProbeID{"a"}},
		{"keeps other files and points", []domain.Probe{line("a", "pkg/b.go", 5), entry, ret}, map[string]domain.LineMap{f: lm}, []int{5, 0, 0}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := slices.Clone(c.probes)
			got, dropped := moveProbeLines(c.probes, c.maps)
			var lines []int
			for _, p := range got {
				lines = append(lines, p.Line)
			}
			if !slices.Equal(lines, c.wantLines) || !slices.Equal(dropped, c.wantDropped) {
				t.Errorf("moveProbeLines = lines %v dropped %v, want %v %v", lines, dropped, c.wantLines, c.wantDropped)
			}
			for i := range in {
				if in[i].Line != c.probes[i].Line {
					t.Errorf("moveProbeLines changed the input")
				}
			}
		})
	}
}
