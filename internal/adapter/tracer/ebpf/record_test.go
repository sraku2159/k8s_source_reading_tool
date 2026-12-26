//go:build linux

package ebpf

import (
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 記録をイベントに直す関数の単体テスト。root も本物のバイナリも使わない（振る舞い全体は契約テストが確かめる）。

type fakeFrames map[uint64]binfo.Frame

func (f fakeFrames) PCToFrame(pc uint64) (binfo.Frame, bool) {
	fr, ok := f[pc]
	return fr, ok
}

func TestStackPCs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rec    uprobe.Record
		pushAt bool
		want   []uint64
	}{
		{"no stack uses IP", uprobe.Record{IP: 0x10}, false, []uint64{0x10}},
		{"no return address", uprobe.Record{IP: 0x10, Stack: []uint64{0x10, 0x30}}, false, []uint64{0x10, 0x30}},
		{"return address second", uprobe.Record{IP: 0x10, RetAddr: 0x20, Stack: []uint64{0x10, 0x30}}, false, []uint64{0x10, 0x20, 0x30}},
		{"return address without stack", uprobe.Record{IP: 0x10, RetAddr: 0x20}, false, []uint64{0x10, 0x20}},
		{"kernel already added it at push", uprobe.Record{IP: 0x10, RetAddr: 0x20, Stack: []uint64{0x10, 0x20, 0x30}}, true, []uint64{0x10, 0x20, 0x30}},
		{"same address but not at push", uprobe.Record{IP: 0x10, RetAddr: 0x20, Stack: []uint64{0x10, 0x20, 0x30}}, false, []uint64{0x10, 0x20, 0x20, 0x30}},
		{"at push but another address", uprobe.Record{IP: 0x10, RetAddr: 0x20, Stack: []uint64{0x10, 0x30}}, true, []uint64{0x10, 0x20, 0x30}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.rec.Stack)
			if got := stackPCs(tc.rec, tc.pushAt); !slices.Equal(got, tc.want) {
				t.Errorf("stackPCs = %#x, want %#x", got, tc.want)
			}
			if !slices.Equal(tc.rec.Stack, before) {
				t.Errorf("record stack changed to %#x", tc.rec.Stack)
			}
		})
	}
}

func TestResolveFrames(t *testing.T) {
	r := fakeFrames{
		0x100: {Function: "main.leaf", File: "/src/main.go", Line: 10},
		0x1ff: {Function: "main.caller", File: "/src/sub/a.go", Line: 20},
		0x2ff: {Function: "main.outer", File: "/elsewhere/b.go", Line: 30},
	}
	// 1番目のフレームはアドレスそのまま、2番目のフレームからは1つ前のアドレスで引く。bias を引き、root の下のパスは相対にする。
	got := resolveFrames([]uint64{0x1100, 0x1200, 0x1300, 0x9000}, 0x1000, sourcepath.NewTree("/src/main.go", nil), r)
	want := []domain.Frame{
		{Function: "main.leaf", File: "main.go", Line: 10},
		{Function: "main.caller", File: "sub/a.go", Line: 20},
		{Function: "main.outer", File: "/elsewhere/b.go", Line: 30},
		{},
	}
	if !slices.Equal(got, want) {
		t.Errorf("resolveFrames = %+v, want %+v", got, want)
	}
}

func TestWithProbeFrame(t *testing.T) {
	frames := []domain.Frame{{Function: "main.f[go.shape.int]", File: "x.go", Line: 5}, {Function: "main.main", File: "main.go", Line: 9}}
	before := slices.Clone(frames)
	entry := withProbeFrame(frames, domain.Probe{Function: "main.f"})
	if want := (domain.Frame{Function: "main.f", File: "x.go", Line: 5}); entry[0] != want || entry[1] != frames[1] {
		t.Errorf("entry = %+v", entry)
	}
	line := withProbeFrame(frames, domain.Probe{Function: "main.f", File: "pkg/x.go", Line: 7})
	if want := (domain.Frame{Function: "main.f", File: "pkg/x.go", Line: 7}); line[0] != want {
		t.Errorf("line = %+v", line)
	}
	if !slices.Equal(frames, before) {
		t.Errorf("frames changed to %+v", frames)
	}
}

func TestWithInlinedCalls(t *testing.T) {
	frames := []domain.Frame{{Function: "main.label"}, {Function: "main.main", File: "main.go", Line: 3}}
	before := slices.Clone(frames)
	if got := withInlinedCalls(frames, nil, sourcepath.NewTree("/src/main.go", nil)); !slices.Equal(got, frames) {
		t.Errorf("not inlined = %+v", got)
	}
	in := &binfo.InlinedSite{Calls: []binfo.InlinedCall{
		{Function: "main.label", File: "/src/main.go", Line: 40},
		{Function: "main.handle", File: "/src/main.go", Line: 50},
	}}
	got := withInlinedCalls(frames, in, sourcepath.NewTree("/src/main.go", nil))
	want := []domain.Frame{
		{Function: "main.label"},
		{Function: "main.label", File: "main.go", Line: 40},
		{Function: "main.handle", File: "main.go", Line: 50},
		{Function: "main.main", File: "main.go", Line: 3},
	}
	if !slices.Equal(got, want) {
		t.Errorf("inlined = %+v, want %+v", got, want)
	}
	if !slices.Equal(frames, before) {
		t.Errorf("frames changed to %+v", frames)
	}
}

func TestExtractedByName(t *testing.T) {
	if got := extractedByName(nil, nil); got != nil {
		t.Errorf("no extract = %v, want nil", got)
	}
	got := extractedByName([]domain.Extraction{{Name: "key", Expr: "k"}, {Name: "rev", Expr: "r"}}, []string{"/a", ""})
	if len(got) != 2 || got["key"] != "/a" || got["rev"] != "" {
		t.Errorf("extracted = %v", got)
	}
}
