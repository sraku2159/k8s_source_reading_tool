package contract

import (
	"context"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// CaptureFixture は Capturer と CaptureStore の契約テストの入力。
type CaptureFixture struct {
	Capturer port.Capturer
	Store    port.CaptureStore
	// Target は動いているプロセス。
	Target domain.Process
	// Function は、Trigger を呼ぶたびに Target が1回呼ぶ関数。
	Function string
	// Trigger は、Target に Function を1回呼ばせ、呼び終えるまで待つ。
	Trigger func(t *testing.T)
	// Missing は存在しないプロセス。
	Missing domain.Process
	// Running は、p が止まっていない（止めたままになっていない）ことを返す。
	Running func(t *testing.T, p domain.Process) bool
	// RemoveBuild は、コンポーネントをビルドし直して、Target を起動したときのビルドが消えたことにする。
	RemoveBuild func(t *testing.T)
	// LoseBinary は、スナップショット id を取ったときのバイナリが、どこにも残っていないことにする。
	LoseBinary func(t *testing.T, id domain.CaptureID)
}

// unknownFunction は、どのプロセスにもない関数。
const unknownFunction = "kaidoku/contract.noSuchFunction"

func startCapture(t *testing.T, f CaptureFixture) port.CaptureSession {
	t.Helper()
	ctx := testContext(t)
	s, err := f.Capturer.Capture(ctx, f.Target)
	must(t, err, "Capture")
	t.Cleanup(func() { _ = s.Close(context.WithoutCancel(ctx)) })
	return s
}

// closeAndDrain は、Close してから Events を閉じるまで読み、届いたものを返す。
func closeAndDrain(t *testing.T, s port.CaptureSession) []domain.CaptureEvent {
	t.Helper()
	ctx := testContext(t)
	must(t, s.Close(ctx), "Close")
	var out []domain.CaptureEvent
	for {
		select {
		case e, ok := <-s.Events():
			if !ok {
				return out
			}
			out = append(out, e)
		case <-ctx.Done():
			t.Fatal("Events was not closed after Close")
			return out
		}
	}
}

func taken(events []domain.CaptureEvent) []domain.Capture {
	var out []domain.Capture
	for _, e := range events {
		if e.Kind == domain.CaptureTaken {
			out = append(out, e.Capture)
		}
	}
	return out
}

func deleteCaptures(t *testing.T, f CaptureFixture, cs []domain.Capture) {
	t.Helper()
	ctx := context.WithoutCancel(testContext(t))
	t.Cleanup(func() {
		for _, c := range cs {
			_ = f.Store.Delete(ctx, c.ID)
		}
	})
}

// RunCapturer は Capturer と CaptureSession の契約テスト。
func RunCapturer(t *testing.T, newFixture func(t *testing.T) CaptureFixture) {
	t.Run("CaptureUpToLimit", func(t *testing.T) {
		f := newFixture(t)
		s := startCapture(t, f)
		f.Trigger(t) // 計画を渡す前はスナップショットを取らない
		must(t, s.SetPlan(testContext(t), domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: f.Function, Limit: 2}}}), "SetPlan")
		for range 3 {
			f.Trigger(t)
		}
		if !f.Running(t, f.Target) {
			t.Errorf("%s is left stopped after captures", f.Target.Component)
		}
		cs := taken(closeAndDrain(t, s))
		deleteCaptures(t, f, cs)
		if len(cs) != 2 {
			t.Fatalf("got %d captures, want 2 (the limit)", len(cs))
		}
		for _, c := range cs {
			if c.ID == "" || c.Component != f.Target.Component || c.PID != f.Target.PID || c.Function != f.Function || c.Goroutine <= 0 || c.At.IsZero() {
				t.Errorf("capture = %+v, want an ID, %s (PID %d), %s, a goroutine and a time", c, f.Target.Component, f.Target.PID, f.Function)
			}
		}
		if !f.Running(t, f.Target) {
			t.Errorf("%s is left stopped after Close", f.Target.Component)
		}
	})

	t.Run("RaiseLimitKeepsCount", func(t *testing.T) {
		f := newFixture(t)
		s := startCapture(t, f)
		ctx := testContext(t)
		plan := func(limit int) domain.CapturePlan {
			return domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: f.Function, Limit: limit}}}
		}
		must(t, s.SetPlan(ctx, plan(1)), "SetPlan with limit 1")
		f.Trigger(t)
		f.Trigger(t)
		must(t, s.SetPlan(ctx, plan(2)), "SetPlan with limit 2")
		f.Trigger(t)
		f.Trigger(t)
		cs := taken(closeAndDrain(t, s))
		deleteCaptures(t, f, cs)
		if len(cs) != 2 {
			t.Errorf("got %d captures, want 2 (raising the limit adds only the difference)", len(cs))
		}
	})

	t.Run("EmptyPlanStops", func(t *testing.T) {
		f := newFixture(t)
		s := startCapture(t, f)
		ctx := testContext(t)
		must(t, s.SetPlan(ctx, domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: f.Function, Limit: 5}}}), "SetPlan")
		must(t, s.SetPlan(ctx, domain.CapturePlan{}), "SetPlan with no targets")
		f.Trigger(t)
		if cs := taken(closeAndDrain(t, s)); len(cs) != 0 {
			deleteCaptures(t, f, cs)
			t.Errorf("got %d captures after an empty plan, want none", len(cs))
		}
	})

	t.Run("Errors", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		_, err := f.Capturer.Capture(ctx, f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "Capture a missing process")
		s := startCapture(t, f)
		_, err = f.Capturer.Capture(ctx, f.Target)
		expectErrorIs(t, err, domain.ErrAlreadyExists, "Capture the same process twice")
		bad := []domain.CapturePlan{
			{Targets: []domain.CaptureTarget{{Function: f.Function, Limit: 0}}},
			{Targets: []domain.CaptureTarget{{Function: f.Function, Limit: 1}, {Function: f.Function, Limit: 2}}},
			{Targets: []domain.CaptureTarget{{Function: "main.f x", Limit: 1}}},
			{MaxBytes: -1},
		}
		for _, p := range bad {
			expectErrorIs(t, s.SetPlan(ctx, p), domain.ErrInvalidArgument, "SetPlan with an invalid plan")
		}
		err = s.SetPlan(ctx, domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: unknownFunction, Limit: 1}}})
		expectErrorIs(t, err, domain.ErrNotFound, "SetPlan with an unknown function")
		must(t, s.Close(ctx), "Close")
		must(t, s.Close(ctx), "second Close")
		// 外したあとは、同じプロセスにもう一度アタッチできる。
		again, err := f.Capturer.Capture(ctx, f.Target)
		must(t, err, "Capture after Close")
		must(t, again.Close(ctx), "Close the second session")
	})
}

// listedCapture は、一覧にあるスナップショット id を返す。なければテストを止める。
func listedCapture(t *testing.T, f CaptureFixture, id domain.CaptureID) domain.Capture {
	t.Helper()
	list, err := f.Store.List(testContext(t))
	must(t, err, "List")
	i := slices.IndexFunc(list, func(x domain.Capture) bool { return x.ID == id })
	if i < 0 {
		t.Fatalf("List does not contain capture %s", id)
	}
	return list[i]
}

// RunCaptureStore は CaptureStore の契約テスト。
func RunCaptureStore(t *testing.T, newFixture func(t *testing.T) CaptureFixture) {
	takeOne := func(t *testing.T) (CaptureFixture, domain.Capture) {
		t.Helper()
		f := newFixture(t)
		s := startCapture(t, f)
		must(t, s.SetPlan(testContext(t), domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: f.Function, Limit: 1}}}), "SetPlan")
		f.Trigger(t)
		cs := taken(closeAndDrain(t, s))
		deleteCaptures(t, f, cs)
		if len(cs) != 1 {
			t.Fatalf("got %d captures, want 1", len(cs))
		}
		return f, cs[0]
	}

	t.Run("ListOpenDelete", func(t *testing.T) {
		f, c := takeOne(t)
		ctx := testContext(t)
		list, err := f.Store.List(ctx)
		must(t, err, "List")
		if !slices.ContainsFunc(list, func(x domain.Capture) bool { return x.ID == c.ID }) {
			t.Fatalf("List does not contain capture %s", c.ID)
		}
		if !slices.IsSortedFunc(list, func(a, b domain.Capture) int { return a.At.Compare(b.At) }) {
			t.Error("List must be sorted by At, oldest first")
		}
		v, err := f.Store.Open(ctx, c.ID)
		must(t, err, "Open")
		gs, err := v.Goroutines(ctx)
		must(t, err, "Goroutines")
		if !slices.ContainsFunc(gs, func(g domain.Goroutine) bool { return g.ID == c.Goroutine }) {
			t.Errorf("the capture has no goroutine %d", c.Goroutine)
		}
		frames, _, err := v.Stack(ctx, c.Goroutine, 0)
		must(t, err, "Stack of the captured goroutine")
		if !slices.ContainsFunc(frames, func(fr domain.Frame) bool { return fr.Function == f.Function }) {
			t.Errorf("the captured goroutine's stack does not contain %s", f.Function)
		}
		must(t, v.Close(ctx), "Close the view")
		must(t, f.Store.Delete(ctx, c.ID), "Delete")
		_, err = f.Store.Open(ctx, c.ID)
		expectErrorIs(t, err, domain.ErrNotFound, "Open after Delete")
		expectErrorIs(t, f.Store.Delete(ctx, c.ID), domain.ErrNotFound, "Delete twice")
	})

	t.Run("OpenAfterRebuild", func(t *testing.T) {
		f, c := takeOne(t)
		f.RemoveBuild(t)
		if listed := listedCapture(t, f, c.ID); listed.Missing {
			t.Error("the capture is listed as missing after the component was built again")
		}
		ctx := testContext(t)
		v, err := f.Store.Open(ctx, c.ID)
		must(t, err, "Open after the component was built again")
		must(t, v.Close(ctx), "Close the view")
	})

	t.Run("MissingBinary", func(t *testing.T) {
		f, c := takeOne(t)
		f.LoseBinary(t, c.ID)
		if listed := listedCapture(t, f, c.ID); !listed.Missing {
			t.Error("a capture whose binary is gone must be listed as missing")
		}
		ctx := testContext(t)
		_, err := f.Store.Open(ctx, c.ID)
		expectErrorIs(t, err, domain.ErrNotFound, "Open without the binary")
		must(t, f.Store.Delete(ctx, c.ID), "Delete without the binary")
	})

	t.Run("Unknown", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		_, err := f.Store.Open(ctx, "kaidoku-contract-unknown-capture")
		expectErrorIs(t, err, domain.ErrNotFound, "Open an unknown capture")
		expectErrorIs(t, f.Store.Delete(ctx, "kaidoku-contract-unknown-capture"), domain.ErrNotFound, "Delete an unknown capture")
	})
}
