package contract

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// TracerFixture は Tracer の契約テストの入力。
type TracerFixture struct {
	Tracer port.Tracer
	// Target はアタッチするプロセス。
	Target domain.Process
	// Probe は、Trigger を呼ぶと Target で1回発火する観測する箇所。関数の入口を観測する。
	Probe domain.Probe
	// LineProbe は、Probe と同じ関数の中の行を観測する箇所。Trigger の1回の実行で1回だけ通る行にする。
	// ID は Probe と別にする。nil なら行の確かめを飛ばす。
	LineProbe *domain.Probe
	// ReturnProbe は、Probe と同じ関数の戻りを観測する箇所。ID は Probe と別にする。nil なら戻りの確かめを飛ばす。
	ReturnProbe *domain.Probe
	// InlinedProbe は、Target で呼び出し側にインライン化された関数の入口を観測する箇所。Trigger の1回の実行で、
	// 埋め込まれた箇所を1回だけ通る関数にする。ID は Probe と別にする。インライン化は最適化したビルドでしか起きない
	// （Delve で追う `-N -l` のビルドでは作れない）ので、nil ならインライン化の確かめを飛ばす。
	InlinedProbe *domain.Probe
	// Trigger は、Probe の関数を Target で1回実行させる。
	Trigger func(t *testing.T)
	// Missing は存在しないプロセス。
	Missing domain.Process
	// Overflow は、Events を読まないまま、実装が溜められる数より多く Probe を Target で発火させ、
	// 発火させた回数を返す。nil なら溢れたときの確かめを飛ばす。
	Overflow func(t *testing.T) int
}

// RunTracer は Tracer と TraceSession の契約テスト。
func RunTracer(t *testing.T, newFixture func(t *testing.T) TracerFixture) {
	t.Run("AttachToMissingProcess", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Tracer.Attach(testContext(t), f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "Attach to a missing process")
	})

	t.Run("EventForProbe", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		s, err := f.Tracer.Attach(ctx, f.Target)
		must(t, err, "Attach")
		t.Cleanup(func() { _ = s.Detach(ctx) })
		if s.Events() != s.Events() {
			t.Fatal("Events must return the same channel every time")
		}
		mustSetProbes(t, s, []domain.Probe{f.Probe}, "SetProbes")
		f.Trigger(t)
		e := receiveEvent(t, s.Events(), WaitTimeout, "event for the probe")
		if e.Probe != f.Probe.ID {
			t.Errorf("Probe = %q, want %q", e.Probe, f.Probe.ID)
		}
		if e.Component != f.Target.Component {
			t.Errorf("Component = %q, want %q", e.Component, f.Target.Component)
		}
		if e.Function != f.Probe.Function {
			t.Errorf("Function = %q, want %q", e.Function, f.Probe.Function)
		}
		if e.Time.IsZero() {
			t.Error("Time is zero")
		}
		if len(e.Stack) == 0 || e.Stack[0].Function != f.Probe.Function {
			t.Errorf("Stack must start with the probed function %q, got %+v", f.Probe.Function, e.Stack)
		}
		if len(e.Values) > len(e.Stack) {
			t.Errorf("Values has %d frames, more than Stack (%d)", len(e.Values), len(e.Stack))
		}
		for _, x := range f.Probe.Extract {
			if _, ok := e.Extracted[x.Name]; !ok {
				t.Errorf("Extracted lacks %q", x.Name)
			}
		}
		if v, ok := firstOpenable(e.Values); ok {
			t.Errorf("value %q has a Ref; a trace event's values are read only to the recorded depth", v.Name)
		}
		// 空間を付けない実装もある（SpaceUnknown）。付けるなら domain の決まりを守る。
		for i, fv := range e.Values {
			if err := fv.CheckSpaces(); err != nil {
				t.Errorf("frame %d: %v", i, err)
			}
		}
	})

	t.Run("RaiseDetailWithoutDetach", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		s, err := f.Tracer.Attach(ctx, f.Target)
		must(t, err, "Attach")
		t.Cleanup(func() { _ = s.Detach(ctx) })
		// Detail を上げることは、アタッチしたまま定義を置き換えればできる。置き換えた後の観測から効く。
		for _, detail := range []domain.DetailLevel{domain.DetailStep, domain.DetailFull} {
			p := f.Probe
			p.Detail = detail
			mustSetProbes(t, s, []domain.Probe{p}, "SetProbes with detail "+string(detail))
			f.Trigger(t)
			e := receiveEvent(t, s.Events(), WaitTimeout, "event with detail "+string(detail))
			if e.Probe != p.ID {
				t.Fatalf("event with detail %s is for %q, want %q", detail, e.Probe, p.ID)
			}
			if v, ok := firstOpenable(e.Values); ok {
				t.Errorf("detail %s: value %q has a Ref; a trace event's values are read only to the recorded depth", detail, v.Name)
			}
		}
	})

	t.Run("EventForInlinedFunction", func(t *testing.T) {
		f := newFixture(t)
		if f.InlinedProbe == nil {
			t.Skip("the fixture has no inlined function")
		}
		p := *f.InlinedProbe
		if p.Point() != domain.ProbeEntry || p.ID == f.Probe.ID {
			t.Fatalf("fixture InlinedProbe %q must observe a function entry with its own ID", p.ID)
		}
		ctx := testContext(t)
		s, err := f.Tracer.Attach(ctx, f.Target)
		must(t, err, "Attach")
		t.Cleanup(func() { _ = s.Detach(ctx) })
		mustSetProbes(t, s, []domain.Probe{p}, "SetProbes on an inlined function")
		f.Trigger(t)
		e := receiveEvent(t, s.Events(), WaitTimeout, "event for the inlined function")
		if e.Probe != p.ID || e.Function != p.Function {
			t.Errorf("event for %q in %q, want %q in %q", e.Probe, e.Function, p.ID, p.Function)
		}
		// 先頭は埋め込まれた関数のフレームで、次に埋め込んだ側のフレームが続く。
		if len(e.Stack) < 2 || e.Stack[0].Function != p.Function || e.Stack[1].Function == p.Function {
			t.Errorf("Stack must start with %q followed by its caller, got %+v", p.Function, e.Stack)
		}
	})

	t.Run("SetProbesRejectsInvalidPoint", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		s, err := f.Tracer.Attach(ctx, f.Target)
		must(t, err, "Attach")
		t.Cleanup(func() { _ = s.Detach(ctx) })
		invalid := map[string]func(p *domain.Probe){
			"line and return":   func(p *domain.Probe) { p.File, p.Line, p.Return = "main.go", 10, true },
			"line without file": func(p *domain.Probe) { p.Line = 10 },
			"file without line": func(p *domain.Probe) { p.File = "main.go" },
			"absolute file":     func(p *domain.Probe) { p.File, p.Line = "/src/main.go", 10 },
		}
		for name, mutate := range invalid {
			p := f.Probe
			mutate(&p)
			expectRejected(t, s, p, "SetProbes with "+name)
		}
	})

	t.Run("SetProbesRejectsInvalidExpr", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		s, err := f.Tracer.Attach(ctx, f.Target)
		must(t, err, "Attach")
		t.Cleanup(func() { _ = s.Detach(ctx) })
		// 観測の式の文法（docs/decisions/0008-probe-expressions.md）の外の式は、構文だけで断る。
		invalid := map[string]func(p *domain.Probe){
			"call in condition":    func(p *domain.Probe) { p.Condition = "f(x) == 1" },
			"assignment-like":      func(p *domain.Probe) { p.Condition = "x = 1" },
			"map index by string":  func(p *domain.Probe) { p.Extract = []domain.Extraction{{Name: "v", Expr: `m["k"]`}} },
			"slice expression":     func(p *domain.Probe) { p.Extract = []domain.Extraction{{Name: "v", Expr: "s[1:2]"}} },
			"address of":           func(p *domain.Probe) { p.Extract = []domain.Extraction{{Name: "v", Expr: "&x"}} },
			"comparison as value":  func(p *domain.Probe) { p.Extract = []domain.Extraction{{Name: "v", Expr: "x == 1"}} },
			"empty extraction":     func(p *domain.Probe) { p.Extract = []domain.Extraction{{Name: "v", Expr: ""}} },
			"too many extractions": func(p *domain.Probe) { p.Extract = manyExtractions(domain.MaxExtractions + 1) },
			"method call":          func(p *domain.Probe) { p.Extract = []domain.Extraction{{Name: "v", Expr: "x.String()"}} },
			"multiplication":       func(p *domain.Probe) { p.Extract = []domain.Extraction{{Name: "v", Expr: "x * 2"}} },
		}
		for name, mutate := range invalid {
			p := f.Probe
			mutate(&p)
			expectRejected(t, s, p, "SetProbes with "+name)
		}
	})

	// 1つの定義が誤っていても、残りの定義で観測する。
	t.Run("SetProbesKeepsTheRestOfTheProbes", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		s, err := f.Tracer.Attach(ctx, f.Target)
		must(t, err, "Attach")
		t.Cleanup(func() { _ = s.Detach(ctx) })
		before, after := f.Probe, f.Probe
		before.ID, before.Condition = f.Probe.ID+"-bad-condition", "x = 1"
		after.ID, after.Extract = f.Probe.ID+"-bad-value", []domain.Extraction{{Name: "v", Expr: "x * 2"}}
		rejected, err := s.SetProbes(ctx, []domain.Probe{before, f.Probe, after})
		must(t, err, "SetProbes with invalid probes")
		if len(rejected) != 2 || rejected[0].ID != before.ID || rejected[1].ID != after.ID || rejected[0].Reason == "" || rejected[1].Reason == "" {
			t.Fatalf("rejected = %+v, want %q and %q with reasons", rejected, before.ID, after.ID)
		}
		f.Trigger(t)
		if e := receiveEvent(t, s.Events(), WaitTimeout, "event for the valid probe"); e.Probe != f.Probe.ID {
			t.Errorf("event for %q, want %q", e.Probe, f.Probe.ID)
		}
		// エラーを直して置き直せば、すべて観測できる。
		mustSetProbes(t, s, []domain.Probe{f.Probe}, "SetProbes after fixing")
	})

	t.Run("EventsForLineAndReturn", func(t *testing.T) {
		f := newFixture(t)
		if f.LineProbe == nil && f.ReturnProbe == nil {
			t.Skip("the fixture has no line or return probe")
		}
		if f.Probe.Point() != domain.ProbeEntry {
			t.Fatalf("fixture Probe must observe the function entry, got %q", f.Probe.Point())
		}
		probes := []domain.Probe{f.Probe}
		for _, x := range []struct {
			p    *domain.Probe
			want domain.ProbePoint
		}{{f.LineProbe, domain.ProbeLine}, {f.ReturnProbe, domain.ProbeReturn}} {
			if x.p == nil {
				continue
			}
			if x.p.Point() != x.want || x.p.ValidatePoint() != nil || x.p.Function != f.Probe.Function || x.p.ID == f.Probe.ID {
				t.Fatalf("fixture probe %q must be a valid %s probe on %q with its own ID", x.p.ID, x.want, f.Probe.Function)
			}
			probes = append(probes, *x.p)
		}
		ctx := testContext(t)
		s, err := f.Tracer.Attach(ctx, f.Target)
		must(t, err, "Attach")
		t.Cleanup(func() { _ = s.Detach(ctx) })
		mustSetProbes(t, s, probes, "SetProbes")
		f.Trigger(t)
		// 同じ goroutine の1回の実行なので、入口、行、戻りの順に届き、時刻も戻らない。
		var prev domain.Event
		for i, want := range probes {
			e := receiveEvent(t, s.Events(), WaitTimeout, "event for probe "+string(want.ID))
			if e.Probe != want.ID {
				t.Fatalf("event %d is for %q, want %q (entry, line, return in order)", i, e.Probe, want.ID)
			}
			if e.Function != want.Function || len(e.Stack) == 0 || e.Stack[0].Function != want.Function {
				t.Errorf("event for %q: Function %q and Stack %+v must name %q", want.ID, e.Function, e.Stack, want.Function)
			}
			if want.Point() == domain.ProbeLine && (e.Stack[0].File != want.File || e.Stack[0].Line != want.Line) {
				t.Errorf("event for line probe %q: top frame at %s:%d, want %s:%d", want.ID, e.Stack[0].File, e.Stack[0].Line, want.File, want.Line)
			}
			if e.Time.IsZero() || (i > 0 && e.Time.Before(prev.Time)) {
				t.Errorf("event for %q: Time %v must not be zero or before the previous event (%v)", want.ID, e.Time, prev.Time)
			}
			if i > 0 && e.Goroutine != prev.Goroutine {
				t.Errorf("event for %q: goroutine %d, want %d as the entry", want.ID, e.Goroutine, prev.Goroutine)
			}
			for _, x := range want.Extract {
				if _, ok := e.Extracted[x.Name]; !ok {
					t.Errorf("event for %q: Extracted lacks %q", want.ID, x.Name)
				}
			}
			prev = e
		}
	})

	t.Run("NoEventWithoutProbes", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		s, err := f.Tracer.Attach(ctx, f.Target)
		must(t, err, "Attach")
		t.Cleanup(func() { _ = s.Detach(ctx) })
		mustSetProbes(t, s, []domain.Probe{f.Probe}, "SetProbes")
		mustSetProbes(t, s, nil, "SetProbes(nil)")
		f.Trigger(t)
		expectQuiet(t, s.Events(), "event after removing all probes")
	})

	t.Run("OverflowReportsLost", func(t *testing.T) {
		f := newFixture(t)
		if f.Overflow == nil {
			t.Skip("the fixture has no Overflow")
		}
		ctx := testContext(t)
		s, err := f.Tracer.Attach(ctx, f.Target)
		must(t, err, "Attach")
		t.Cleanup(func() { _ = s.Detach(ctx) })
		mustSetProbes(t, s, []domain.Probe{f.Probe}, "SetProbes")
		fired := f.Overflow(t)
		var observed, lost int
		count := func(e domain.TracerEvent) {
			if err := e.Validate(); err != nil {
				t.Errorf("Events sent %+v: %v", e, err)
				return
			}
			if e.Lost != nil {
				lost += e.Lost.Count
				if e.Lost.Component != f.Target.Component {
					t.Errorf("Lost.Component = %q, want %q", e.Lost.Component, f.Target.Component)
				}
				return
			}
			observed++
		}
		drain(s.Events(), count)
		must(t, s.Detach(ctx), "Detach")
		drain(s.Events(), count)
		if lost == 0 {
			t.Errorf("no Lost after firing %d times without reading", fired)
		}
		if observed+lost != fired {
			t.Errorf("observed %d + lost %d = %d, want %d fired", observed, lost, observed+lost, fired)
		}
	})

	t.Run("DetachClosesEvents", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		s, err := f.Tracer.Attach(ctx, f.Target)
		must(t, err, "Attach")
		must(t, s.Detach(ctx), "Detach")
		expectClosed(t, s.Events(), "Events after Detach")
		must(t, s.Detach(ctx), "second Detach")
	})
}

// SetProbes は、s に probes を置き、追跡の方式が外した定義があれば、理由を並べた domain.ErrInvalidArgument を返す。どの定義も
// 観測できるはずのテストで使う。
func SetProbes(ctx context.Context, s port.TraceSession, probes []domain.Probe) error {
	rejected, err := s.SetProbes(ctx, probes)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range rejected {
		errs = append(errs, fmt.Errorf("probe %q rejected: %s: %w", r.ID, r.Reason, domain.ErrInvalidArgument))
	}
	return errors.Join(errs...)
}

func mustSetProbes(t *testing.T, s port.TraceSession, probes []domain.Probe, what string) {
	t.Helper()
	must(t, SetProbes(testContext(t), s, probes), what)
}

// expectRejected は、定義 p だけが、理由と一緒に外されることを確かめる。
func expectRejected(t *testing.T, s port.TraceSession, p domain.Probe, what string) {
	t.Helper()
	rejected, err := s.SetProbes(testContext(t), []domain.Probe{p})
	must(t, err, what)
	if len(rejected) != 1 || rejected[0].ID != p.ID || rejected[0].Reason == "" {
		t.Errorf("%s: rejected = %+v, want only %q with a reason", what, rejected, p.ID)
	}
}

// DebuggerFixture は Debugger の契約テストの入力。
type DebuggerFixture struct {
	Debugger port.Debugger
	Target   domain.Process
	// Location は、Trigger を呼ぶと Target が1回通る位置。
	Location domain.Location
	// Function は Location を含む関数の名前。止まったときのスタックの先頭になる。
	Function string
	// Trigger は Target に Location を1回通らせる。止まるのを待たずに戻る。
	Trigger func(t *testing.T)
	Missing domain.Process
}

// RunDebugger は Debugger と DebugSession の契約テスト。
func RunDebugger(t *testing.T, newFixture func(t *testing.T) DebuggerFixture) {
	attach := func(t *testing.T) (DebuggerFixture, port.DebugSession) {
		f := newFixture(t)
		ctx := testContext(t)
		s, err := f.Debugger.Attach(ctx, f.Target)
		must(t, err, "Attach")
		t.Cleanup(func() { _ = s.Detach(ctx) })
		if s.Stopped() != s.Stopped() {
			t.Fatal("Stopped must return the same channel every time")
		}
		return f, s
	}

	t.Run("AttachToMissingProcess", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Debugger.Attach(testContext(t), f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "Attach to a missing process")
	})

	t.Run("StopInspectContinue", func(t *testing.T) {
		f, s := attach(t)
		ctx := testContext(t)
		bp, err := s.SetBreakpoint(ctx, f.Location)
		must(t, err, "SetBreakpoint")
		if bp.ID == "" {
			t.Fatal("breakpoint ID is empty")
		}
		_, _, err = s.Stack(ctx, 1, 0)
		expectErrorIs(t, err, domain.ErrNotReady, "Stack while running")

		f.Trigger(t)
		stop := receive(t, s.Stopped(), WaitTimeout, "stop at the breakpoint")
		if stop.Breakpoint != bp.ID {
			t.Errorf("stopped at %q, want %q", stop.Breakpoint, bp.ID)
		}
		frames, values, err := s.Stack(ctx, stop.Goroutine, 0)
		must(t, err, "Stack")
		if len(frames) == 0 || frames[0].Function != f.Function {
			t.Fatalf("stack must start with %q, got %+v", f.Function, frames)
		}
		if len(values) > len(frames) {
			t.Errorf("values has %d frames, more than the stack (%d)", len(values), len(frames))
		}
		limited, _, err := s.Stack(ctx, stop.Goroutine, 1)
		must(t, err, "Stack with depth 1")
		if len(limited) != 1 {
			t.Errorf("Stack with depth 1 returned %d frames", len(limited))
		}
		if unopened, ok := firstOpenable(values); ok {
			ref := unopened.Ref
			v, err := s.LoadValue(ctx, ref)
			must(t, err, "LoadValue")
			if v.Ref == ref {
				t.Errorf("LoadValue(%q) returned the same unopened reference", ref)
			}
		}
		must(t, s.Continue(ctx), "Continue")
		expectErrorIs(t, s.Continue(ctx), domain.ErrNotReady, "Continue while running")
	})

	t.Run("LoadUnknownValue", func(t *testing.T) {
		_, s := attach(t)
		_, err := s.LoadValue(testContext(t), "kaidoku-contract-unknown-ref")
		expectErrorIs(t, err, domain.ErrNotFound, "LoadValue with an unknown reference")
	})

	t.Run("ClearBreakpoint", func(t *testing.T) {
		f, s := attach(t)
		ctx := testContext(t)
		bp, err := s.SetBreakpoint(ctx, f.Location)
		must(t, err, "SetBreakpoint")
		must(t, s.ClearBreakpoint(ctx, bp.ID), "ClearBreakpoint")
		expectErrorIs(t, s.ClearBreakpoint(ctx, bp.ID), domain.ErrNotFound, "ClearBreakpoint twice")
		f.Trigger(t)
		expectQuiet(t, s.Stopped(), "stop after clearing the breakpoint")
	})

	t.Run("DetachClosesStopped", func(t *testing.T) {
		_, s := attach(t)
		ctx := testContext(t)
		must(t, s.Detach(ctx), "Detach")
		expectClosed(t, s.Stopped(), "Stopped after Detach")
		must(t, s.Detach(ctx), "second Detach")
	})
}

// drain は、チャネルが閉じるか QuietPeriod のあいだ何も来なくなるまで、届いた値を f に渡す。
// WaitTimeout を過ぎたら打ち切る。
func drain[T any](ch <-chan T, f func(T)) {
	deadline := time.After(WaitTimeout)
	for {
		select {
		case v, ok := <-ch:
			if !ok {
				return
			}
			f(v)
		case <-time.After(QuietPeriod):
			return
		case <-deadline:
			return
		}
	}
}

// receiveEvent は、追跡のチャネルから1つ受け取り、それが決まり（domain.TracerEvent.Validate）を満たす観測した
// イベントであることを確かめて返す。捨てた数の通知が届いたら、テストを止める（溢れさせていないので）。
func receiveEvent(t *testing.T, ch <-chan domain.TracerEvent, timeout time.Duration, what string) domain.Event {
	t.Helper()
	e := receive(t, ch, timeout, what)
	if err := e.Validate(); err != nil {
		t.Fatalf("%s: got %+v: %v", what, e, err)
	}
	if e.Lost != nil {
		t.Fatalf("%s: got Lost %+v, want an event", what, *e.Lost)
	}
	return *e.Event
}

// firstOpenable は、あとから開ける（Ref を持つ）値を Children の中まで探し、最初に見つけた値を返す。
func firstOpenable(frames []domain.FrameValues) (domain.Value, bool) {
	var walk func([]domain.Value) (domain.Value, bool)
	walk = func(vs []domain.Value) (domain.Value, bool) {
		for _, v := range vs {
			if v.Ref != "" {
				return v, true
			}
			if found, ok := walk(v.Children); ok {
				return found, true
			}
		}
		return domain.Value{}, false
	}
	for _, f := range frames {
		for _, vs := range [][]domain.Value{f.Args, f.Locals} {
			if found, ok := walk(vs); ok {
				return found, true
			}
		}
	}
	return domain.Value{}, false
}

// manyExtractions は、n 個の取り出す式を作る。
func manyExtractions(n int) []domain.Extraction {
	out := make([]domain.Extraction, n)
	for i := range out {
		out[i] = domain.Extraction{Name: fmt.Sprintf("v%d", i), Expr: "x"}
	}
	return out
}
