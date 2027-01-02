package usecasetest_test

import (
	"cmp"
	"context"
	"errors"
	"sync/atomic"
	"testing"

	capturesfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// captureWorld は、スナップショットを取る記録のテストの道具。
type captureWorld struct {
	tracer   *tracerfake.Tracer
	captures *capturesfake.Capturer
	store    *storefake.Store
	recorder *usecase.Recorder
	// budget は、残すスナップショットの大きさの上限。記録と記録のあいだで変えられる。
	budget *atomic.Int64
}

func newCaptureWorld(t *testing.T, budget int64, process capturesfake.Process, fns ...domain.DetailedFunction) captureWorld {
	t.Helper()
	detailed := usecase.NewDetailedFunctions()
	for _, f := range fns {
		if err := detailed.Set(context.Background(), f); err != nil {
			t.Fatal(err)
		}
	}
	w := captureWorld{tracer: tracerfake.New(kcmProcess), captures: capturesfake.New(process), store: storefake.New(), budget: new(atomic.Int64)}
	w.budget.Store(cmp.Or(budget, usecase.DefaultCaptureBudget))
	w.recorder = newRecorder(t, usecase.RecorderConfig{
		Tracer: w.tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: w.store,
		Captures: w.captures, DetailedFunctions: detailed, ReadCaptureBudget: w.budget.Load,
	})
	return w
}

func (w captureWorld) start(t *testing.T) *usecase.Recording {
	t.Helper()
	rec, err := w.recorder.Start(context.Background(), deploymentHeader, []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}})
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func stop(t *testing.T, rec *usecase.Recording) domain.Trace {
	t.Helper()
	tr, err := rec.Stop(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Validate(); err != nil {
		t.Fatal(err)
	}
	return tr
}

// syncAndHit は、goroutine g の syncDeployment を観測し、同じ goroutine がその入口に当たったことにする。
// 続けて呼ぶときは g を変える（同じ goroutine の呼び出しが domain.CaptureStepWindow の中に並ぶと、どのステップと
// 結びつくかが時刻の揺れで変わるため）。
func (w captureWorld) syncAndHit(g domain.GoroutineID) {
	call := syncDeployment("default/web")
	call.Goroutine = g
	w.tracer.Run(kcmProcess, call)
	w.captures.Hit(kcmProcess, fnSyncDeployment, g)
}

var kcmCaptureProcess = capturesfake.Process{Process: kcmProcess, Functions: []string{fnSyncDeployment, fnWorkqueueAdd}}

// 詳しく記録する関数の入口でスナップショットを取ったマークが、同じ呼び出しのステップと結びついてトレースに残る。回数は関数ごとの上限まで。
func TestRecordCapturesDetailedFunctions(t *testing.T) {
	w := newCaptureWorld(t, 0, kcmCaptureProcess,
		domain.DetailedFunction{Component: kcm, Function: fnSyncDeployment, Limit: 2})
	rec := w.start(t)
	w.syncAndHit(21)
	w.tracer.Run(kcmProcess, workqueueAdd("default/web"))
	w.captures.Hit(kcmProcess, fnWorkqueueAdd, 11) // 指定していない関数はスナップショットを取らない
	w.syncAndHit(22)
	w.syncAndHit(23) // 3回目は上限を超えるので取らない
	tr := stop(t, rec)

	syncs := stepIDs(t, tr, "controller-sync")
	if len(syncs) != 3 {
		t.Fatalf("steps = %+v", tr.Steps)
	}
	stored, err := w.captures.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	marks := tr.Result.Captures
	if len(marks) != 2 || len(stored) != 2 || len(tr.Result.CaptureSkips) != 0 {
		t.Fatalf("captures = %+v, skips = %+v, stored = %+v", marks, tr.Result.CaptureSkips, stored)
	}
	for i, m := range marks {
		c := stored[i]
		if m.Capture != c.ID || m.Component != kcm || m.Function != fnSyncDeployment || m.Goroutine != domain.GoroutineID(21+i) ||
			!m.At.Equal(c.At) || m.Paused != c.Paused || m.Step != syncs[i] {
			t.Errorf("mark %d = %+v, want capture %+v at step %s", i, m, c, syncs[i])
		}
	}
	// 記録を終えたらデタッチしている（次の記録で同じプロセスにアタッチできる）。
	stop(t, w.start(t))
}

// 上限に達したらスナップショットを取らず、取らなかったマークを残す。残しているスナップショットで上限に達していれば、アタッチせずにマークだけ残す。
func TestRecordCaptureBudget(t *testing.T) {
	w := newCaptureWorld(t, 1<<20, kcmCaptureProcess, // スナップショット1つぶん
		domain.DetailedFunction{Component: kcm, Function: fnSyncDeployment})
	rec := w.start(t)
	w.syncAndHit(21)
	w.syncAndHit(22)
	tr := stop(t, rec)
	syncs := stepIDs(t, tr, "controller-sync")
	if len(tr.Result.Captures) != 1 || tr.Result.Captures[0].Step != syncs[0] {
		t.Fatalf("captures = %+v", tr.Result.Captures)
	}
	skips := tr.Result.CaptureSkips
	if len(skips) != 1 || skips[0].Reason != domain.CaptureOverBudget || skips[0].Goroutine != 22 || skips[0].Step != syncs[1] {
		t.Fatalf("skips = %+v, want over-budget at %s", skips, syncs[1])
	}

	// 次の記録では、残しているスナップショットで上限に達しているのでアタッチしない。
	rec = w.start(t)
	w.syncAndHit(21)
	tr = stop(t, rec)
	skips = tr.Result.CaptureSkips
	if len(tr.Result.Captures) != 0 || len(skips) != 1 || skips[0].Reason != domain.CaptureOverBudget ||
		skips[0].Function != fnSyncDeployment || skips[0].Goroutine != 0 || skips[0].Step != "" {
		t.Fatalf("captures = %+v, skips = %+v", tr.Result.Captures, skips)
	}
	// 上限を大きくすれば、次の記録でまた取る。
	w.budget.Store(2 << 20)
	if tr := stop(t, w.start(t)); len(tr.Result.CaptureSkips) != 0 {
		t.Fatalf("skips after the budget is raised = %+v, want none", tr.Result.CaptureSkips)
	}
	w.budget.Store(1 << 20)
	// スナップショットを消せば、また取る。
	stored, _ := w.captures.List(context.Background())
	if err := w.captures.Delete(context.Background(), stored[0].ID); err != nil {
		t.Fatal(err)
	}
	rec = w.start(t)
	w.syncAndHit(21)
	if tr := stop(t, rec); len(tr.Result.Captures) != 1 {
		t.Fatalf("captures after delete = %+v", tr.Result.Captures)
	}
}

// スナップショットのアタッチや計画に失敗しても記録は続け、関数ごとに取らなかったマークを残す。
func TestRecordCaptureFailuresDoNotStopRecording(t *testing.T) {
	for name, process := range map[string]capturesfake.Process{
		// プロセスにない関数は計画で断られる。
		"function not in process": {Process: kcmProcess, Functions: []string{fnWorkqueueAdd}},
		// スナップショットを取る側が知らないプロセスにはアタッチできない。
		"unknown process": {Process: domain.Process{Component: kcm, PID: 999}, Functions: []string{fnSyncDeployment}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newCaptureWorld(t, 0, process,
				domain.DetailedFunction{Component: kcm, Function: fnSyncDeployment})
			rec := w.start(t)
			w.syncAndHit(21)
			tr := stop(t, rec)
			if len(tr.Steps) != 1 || len(tr.Result.Captures) != 0 {
				t.Fatalf("steps = %+v, captures = %+v", tr.Steps, tr.Result.Captures)
			}
			skips := tr.Result.CaptureSkips
			if len(skips) != 1 || skips[0].Reason != domain.CaptureFailed || skips[0].Function != fnSyncDeployment || skips[0].Component != kcm {
				t.Fatalf("skips = %+v", skips)
			}
		})
	}
}

// スナップショットを取る先か詳しく記録する関数がなければ取らない。上限が負なら組み立てない。
func TestRecordWithoutCaptures(t *testing.T) {
	tracer := tracerfake.New(kcmProcess)
	r := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(kcmProbes...), Store: storefake.New(),
		Captures: capturesfake.New(kcmCaptureProcess)})
	rec, err := r.Start(context.Background(), deploymentHeader, []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}})
	if err != nil {
		t.Fatal(err)
	}
	tracer.Run(kcmProcess, syncDeployment("default/web"))
	if tr := stop(t, rec); tr.Result.Captures != nil || tr.Result.CaptureSkips != nil {
		t.Errorf("captures = %+v, skips = %+v", tr.Result.Captures, tr.Result.CaptureSkips)
	}

	_, err = usecase.NewRecorder(usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(), Store: storefake.New(), CaptureBudget: -1})
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("negative budget: err = %v", err)
	}
}
