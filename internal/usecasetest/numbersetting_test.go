package usecasetest_test

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	capturesfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 記録を終える時間は、変えたあとに始めた記録から使う。
func TestTracingReadsItsLimitsForEachRecording(t *testing.T) {
	ctx := testContext(t)
	tracer := tracerfake.New(kcmProcess)
	stopped := make(chan usecase.StopResult, 1)
	quiet, longest := time.Hour, time.Hour
	tracing, err := usecase.NewTracing(usecase.TracingConfig{
		Recorder: newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: storefake.New()}),
		Targets:  fixedTargets{{Process: kcmProcess, Source: deploymentHeader.Source}},
		Limits:   func() (time.Duration, time.Duration) { return quiet, longest },
		OnStop:   func(r usecase.StopResult) { stopped <- r },
	})
	if err != nil {
		t.Fatal(err)
	}
	wait := func() usecase.StopReason {
		t.Helper()
		select {
		case r := <-stopped:
			return r.Reason
		case <-time.After(10 * time.Second):
			t.Fatal("recording did not stop")
			return ""
		}
	}

	if _, err := tracing.Start(ctx, deploymentHeader); err != nil {
		t.Fatal(err)
	}
	longest = 50 * time.Millisecond
	select {
	case r := <-stopped:
		t.Fatalf("the recording started before the change stopped with %s, want it to go on", r.Reason)
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := tracing.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	wait()

	if _, err := tracing.Start(ctx, deploymentHeader); err != nil {
		t.Fatal(err)
	}
	if got := wait(); got != usecase.StopMaxDuration {
		t.Errorf("the next recording stopped with %s, want %s", got, usecase.StopMaxDuration)
	}
}

// 記録の途中でスナップショットの上限を変えても、途中でアタッチしたプロセスを含めて、その記録は始めたときの上限を使う。
func TestRecordKeepsTheCaptureBudgetItStartedWith(t *testing.T) {
	ctx := testContext(t)
	detailed := usecase.NewDetailedFunctions()
	if err := detailed.Set(ctx, domain.DetailedFunction{Component: kcm, Function: fnSyncDeployment}); err != nil {
		t.Fatal(err)
	}
	fns := []string{fnSyncDeployment}
	captures := capturesfake.New(capturesfake.Process{Process: kcmProcess, Functions: fns}, capturesfake.Process{Process: restartedKCM, Functions: fns})
	var budget atomic.Int64
	budget.Store(1 << 20) // スナップショット1つぶん
	recorder := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracerfake.New(kcmProcess, restartedKCM), Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: storefake.New(),
		Captures: captures, DetailedFunctions: detailed, ReadCaptureBudget: budget.Load,
	})
	rec, err := recorder.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}})
	if err != nil {
		t.Fatal(err)
	}
	captures.Hit(kcmProcess, fnSyncDeployment, 21)
	budget.Store(10 << 20)
	if err := rec.Attach(ctx, usecase.Target{Process: restartedKCM, Source: deploymentHeader.Source}); err != nil {
		t.Fatal(err)
	}
	captures.Hit(restartedKCM, fnSyncDeployment, 22)
	stop(t, rec)
	if stored, err := captures.List(ctx); err != nil || len(stored) != 1 {
		t.Errorf("stored %d captures, %v, want 1 within the budget at the start", len(stored), err)
	}
}

// 起動し直す回数の上限が 0 なら、リーダーを失っても起動し直さない。
func TestLeaderLossWithNoRestartsLeavesTheComponentFailed(t *testing.T) {
	ctx := testContext(t)
	h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{ReadRestartLimit: func() int { return 0 }})
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	for deadline := time.Now().Add(10 * time.Second); len(h.errs.all()) == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if errs := h.errs.all(); len(errs) != 1 || !errors.Is(errs[0], usecase.ErrRestartLimit) {
		t.Fatalf("errors = %v, want one ErrRestartLimit", errs)
	}
	if st, err := h.runtime.State(ctx, kcm); err != nil || st != domain.StateFailed {
		t.Errorf("state of %s = %v (%v), want it to stay failed", kcm, st, err)
	}
}

// 正式リリースは、いまの間隔がたったら確かめ直す。
func TestReleaseListUsesTheCurrentInterval(t *testing.T) {
	r := newRemoteTags()
	interval := 48 * time.Hour
	list := releaseListEvery(t, r, func() time.Duration { return interval }, usecase.ReleaseTags{Location: "k8s", CheckedAt: r.now}, usecase.ReleaseTags{Location: "etcd", CheckedAt: r.now})
	r.now = r.now.Add(30 * time.Hour)
	ask := func() int {
		r.asked = nil
		if _, err := list.List(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		return len(r.asked)
	}
	if got := ask(); got != 0 {
		t.Errorf("asked %d repositories within the interval, want none", got)
	}
	interval = time.Hour
	if got := ask(); got != 2 {
		t.Errorf("asked %d repositories after the interval is shortened, want 2", got)
	}
}
