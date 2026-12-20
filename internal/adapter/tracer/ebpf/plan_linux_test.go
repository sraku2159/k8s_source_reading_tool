//go:build linux

package ebpf

import (
	"errors"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func openTarget(t *testing.T, b testtarget.Build) *binfo.Binary {
	t.Helper()
	bin, err := binfo.Open(testtarget.Binary(t, b))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bin.Close() })
	return bin
}

func varNames(vs []binfo.Var) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.Name
	}
	return out
}

// 関数の入口では引数だけを読む（#597）。DWARF では、入口の番地でもローカル変数の場所が読めると書かれているが、
// そこにはまだ値が入っていない。
func TestEntryTargetsReadOnlyArguments(t *testing.T) {
	for _, tc := range testtarget.Toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			bin := openTarget(t, testtarget.Build{Toolchain: tc})
			fs, err := bin.Funcs("main.handle")
			if err != nil {
				t.Fatal(err)
			}
			addr, err := bin.EntryAfterStackCheck(fs[0])
			if err != nil {
				t.Fatal(err)
			}
			// 根拠: -N -l のビルドの DWARF では、入口の番地でローカル変数 doubled の場所が読めると書かれている。
			// 場所だけで判定すると、入口でスタックに残った前の値を読んでしまう。
			all, err := bin.Vars(fs[0], addr, 0)
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(all, func(v binfo.Var) bool { return v.Name == "doubled" })
			if i < 0 || all[i].Param || all[i].LocErr != nil {
				t.Fatalf("Vars(main.handle entry) = %v, want the local doubled with a location", varNames(all))
			}

			s := &session{bin: bin}
			ts, err := s.targets(domain.Probe{ID: "entry", Function: "main.handle"})
			if err != nil {
				t.Fatal(err)
			}
			if len(ts) == 0 {
				t.Fatal("targets(main.handle) = none")
			}
			for _, tg := range ts {
				if got := varNames(tg.vars); !slices.Equal(got, []string{"r"}) {
					t.Errorf("entry of main.handle at %#x reads %v, want only the argument r (no locals, no named result total)", tg.addr, got)
				}
			}

			// 入口ではローカル変数を式に書けない（domain.Probe.Extract の「入口では引数」）。
			_, err = s.plan(domain.Probe{ID: "entry-local", Function: "main.handle", Extract: []domain.Extraction{{Name: "d", Expr: "doubled"}}})
			if !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("plan(entry extracting the local doubled) = %v, want ErrInvalidArgument", err)
			}
		})
	}
}

// 呼び出し側に埋め込まれた箇所の入口でも、引数だけを読む。
func TestInlinedEntryTargetsReadOnlyArguments(t *testing.T) {
	bin := openTarget(t, testtarget.Build{Optimized: true})
	s := &session{bin: bin}
	ts, err := s.targets(domain.Probe{ID: "entry", Function: "main.label"})
	if err != nil {
		t.Fatal(err)
	}
	var inlined int
	for _, tg := range ts {
		if tg.inlined == nil {
			continue
		}
		inlined++
		for _, v := range tg.vars {
			if !v.Param || v.Return {
				t.Errorf("inlined entry of main.label at %#x reads %s (param %v, return %v), want arguments only", tg.addr, v.Name, v.Param, v.Return)
			}
		}
	}
	if inlined == 0 {
		t.Fatal("main.label must be inlined somewhere in the optimized build")
	}
}
