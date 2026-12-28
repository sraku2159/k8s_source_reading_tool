//go:build linux

package ebpf

import (
	"cmp"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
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

// 関数の入口では引数だけを読む（#597）。DWARF では、入口のアドレスでもローカル変数の場所が読めると書かれているが、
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
			// 根拠: -N -l のビルドの DWARF では、入口のアドレスでローカル変数 doubled の場所が読めると書かれている。
			// 場所だけで判定すると、入口でスタックに残った前の値を読んでしまう。
			all, err := bin.Vars(fs[0], addr)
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

			// 断るときは、画面で文にできるように、原因の種類を付ける。
			for _, tc := range []struct {
				probe domain.Probe
				want  domain.RejectCause
				vars  []string
			}{
				{domain.Probe{Function: "main.handle", Extract: []domain.Extraction{{Name: "d", Expr: "doubled"}}}, domain.RejectVariableMissing, []string{"doubled"}},
				{domain.Probe{Function: "main.handle", Condition: "r.NoSuchField == 1"}, domain.RejectBadExpression, nil},
				{domain.Probe{Function: "main.noSuchFunction"}, domain.RejectFunctionMissing, nil},
			} {
				tc.probe.ID = "rejected"
				_, err := s.plan(tc.probe)
				if err == nil {
					t.Errorf("plan(%+v) = nil, want an error", tc.probe)
					continue
				}
				if r := domain.NewRejectedProbe(tc.probe.ID, err); r.Cause != tc.want || !slices.Equal(r.Variables, tc.vars) {
					t.Errorf("plan(%+v) is rejected because of %q %v, want %q %v", tc.probe, r.Cause, r.Variables, tc.want, tc.vars)
				}
			}
		})
	}
}

// 同じ名前の変数を中で宣言していても、名前のある戻り値を入口で読まず、関数リテラルが外から受け取った変数を行で読む。前の Go は
// KAIDOKU_BINFO_GO_VERSIONS に挙げて確かめる。
func TestTargetsWithShadowedNames(t *testing.T) {
	for _, tc := range testtarget.Toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			bin, err := binfo.Open(testtarget.OldGo(t, tc, runtime.GOARCH))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = bin.Close() })
			s := &session{bin: bin}
			read := func(p domain.Probe) (names []string, doubts map[string]domain.ValueDoubt) {
				ts, err := s.targets(p)
				if err != nil || len(ts) != 1 {
					t.Fatalf("targets(%+v) = %d targets, %v", p, len(ts), err)
				}
				doubts = map[string]domain.ValueDoubt{}
				for _, v := range ts[0].vars {
					names = append(names, sourceName(v.Name))
					if v.Doubt != "" {
						doubts[sourceName(v.Name)] = v.Doubt
					}
				}
				return names, doubts
			}
			// 宣言が2行にまたがる関数でも、ソースの宣言と結び付く。
			names, doubts := read(domain.Probe{ID: "entry", Function: "main.retry"})
			if !slices.Equal(names, []string{"key", "n"}) || len(doubts) > 0 {
				t.Errorf("entry reads %v (doubts %v), want key and n without doubts", names, doubts)
			}
			names, doubts = read(domain.Probe{ID: "captured", Function: "main.retry.func1", File: "testdata/oldgo/main.go", Line: testtarget.OldGoCapturedLine(t)})
			for _, name := range []string{"key", "n", "err"} {
				if !slices.Contains(names, name) {
					t.Errorf("the literal reads %v, want the captured %s", names, name)
				}
			}
			if doubts["key"] != "" {
				t.Errorf("the captured key is doubtful: %v", doubts)
			}
		})
	}
}

// 同じ名前で型の違う変数があり、デバッグ情報からはどれがその行の変数か分からないとき（Go 1.8 以前）は、式の型に合うものを読む。前の Go は
// KAIDOKU_BINFO_GO_VERSIONS に挙げて確かめる。
func TestPlanWithShadowedNames(t *testing.T) {
	for _, tc := range testtarget.Toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			bin, err := binfo.Open(testtarget.OldGo(t, tc, runtime.GOARCH))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = bin.Close() })
			s := &session{bin: bin}
			p := domain.Probe{
				ID: "shadowed", Function: "main.answer", File: "testdata/oldgo/main.go", Line: testtarget.OldGoShadowedLine(t),
				Extract: []domain.Extraction{{Name: "name", Expr: "reply.(*main.pod).Name"}},
			}
			if ps, err := s.plan(p); err != nil || len(ps) != 1 {
				t.Errorf("plan(%+v) = %d places, %v; want 1", p, len(ps), err)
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

// 決められない定義と、同じアドレスに付けられる数を超えた定義だけを外し、残りを置く。
func TestPlanAllSkipsOnlyTheRejected(t *testing.T) {
	bin := openTarget(t, testtarget.Build{})
	s := &session{process: domain.Process{Component: "target"}, bin: bin}
	var probes []domain.Probe
	add := func(id domain.ProbeID, change func(*domain.Probe)) {
		p := domain.Probe{ID: id, Component: "target", Function: "main.handle"}
		if change != nil {
			change(&p)
		}
		probes = append(probes, p)
	}
	add("bad-expr", func(p *domain.Probe) { p.Extract = []domain.Extraction{{Name: "v", Expr: "noSuchVariable"}} })
	add("no-function", func(p *domain.Probe) { p.Function = "main.noSuchFunction" })
	add("other-component", func(p *domain.Probe) { p.Component = "other"; p.Function = "main.noSuchFunction" })
	for i := range uprobe.MaxPerAddress + 1 {
		add(domain.ProbeID(fmt.Sprintf("same-%d", i)), nil)
	}
	plan, rejected := s.planAll(probes)
	var got []domain.ProbeID
	for _, r := range rejected {
		if r.Reason == "" {
			t.Errorf("%q was rejected without a reason", r.ID)
		}
		got = append(got, r.ID)
	}
	want := []domain.ProbeID{"bad-expr", "no-function", domain.ProbeID(fmt.Sprintf("same-%d", uprobe.MaxPerAddress))}
	if !slices.Equal(got, want) {
		t.Errorf("rejected %v, want %v", got, want)
	}
	if len(plan) != uprobe.MaxPerAddress {
		t.Errorf("planned %d sites, want %d", len(plan), uprobe.MaxPerAddress)
	}
}

// 観測する位置の合計は、カーネルに置ける数ちょうどまで使える。超える定義は何も使わず、あとの小さい定義は置ける。
func TestUsageCountsAllPlaces(t *testing.T) {
	places := func(from, n int) []planned {
		out := make([]planned, n)
		for i := range out {
			out[i].addr = uint64(from + i)
		}
		return out
	}
	u := usage{perAddr: map[uint64]int{}}
	for _, step := range []struct {
		id domain.ProbeID
		ps []planned
		ok bool
	}{
		{"first", places(0, uprobe.MaxProbes-2), true},
		{"too many", places(10000, 3), false},
		{"exactly full", places(20000, 2), true},
		{"one more", places(30000, 1), false},
	} {
		err := u.add(step.id, step.ps)
		if (err == nil) != step.ok {
			t.Errorf("%s: got %v, want accepted=%v", step.id, err, step.ok)
		}
		if r := domain.NewRejectedProbe(step.id, cmp.Or(err, errors.New("accepted"))); !step.ok && r.Cause != domain.RejectTooManyProbes {
			t.Errorf("%s: cause %q, want %q", step.id, r.Cause, domain.RejectTooManyProbes)
		}
	}
}
