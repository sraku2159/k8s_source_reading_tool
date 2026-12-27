package usecasetest_test

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	capturesfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// failingFinish は、Finish が残りの回数 left だけ失敗する port.TraceStore。ほかの操作は、包んだ保存先（本物のファイル）が行う。
type failingFinish struct {
	port.TraceStore
	left atomic.Int64
}

func (s *failingFinish) Finish(ctx context.Context, id domain.TraceID, r domain.TraceResult) error {
	if s.left.Add(-1) >= 0 {
		return errDisk
	}
	return s.TraceStore.Finish(ctx, id, r)
}

// captureTracing は、fnSyncDeployment の入口で、スナップショットを1つだけ残す上限で取る Tracing と、その部品を返す。
func captureTracing(t *testing.T, store port.TraceStore) (*usecase.Tracing, *tracerfake.Tracer, *capturesfake.Capturer) {
	t.Helper()
	detailed := usecase.NewDetailedFunctions()
	if err := detailed.Set(t.Context(), domain.DetailedFunction{Component: kcm, Function: fnSyncDeployment, Limit: 2}); err != nil {
		t.Fatal(err)
	}
	tracer := tracerfake.New(kcmProcess)
	captures := capturesfake.New(capturesfake.Process{Process: kcmProcess, Functions: []string{fnSyncDeployment}})
	tracing, err := usecase.NewTracing(usecase.TracingConfig{
		Recorder: newRecorder(t, usecase.RecorderConfig{
			Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store, Captures: captures, DetailedFunctions: detailed, CaptureBudget: 1,
		}),
		Targets: fixedTargets{{Process: kcmProcess, Source: deploymentHeader.Source}}, QuietPeriod: time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	return tracing, tracer, captures
}

// checkKnownOutcome は、途中で終わったものとして完了したトレースに、スナップショットを取ったマーク、取らなかったマーク、送信の失敗、
// 測った重さが残っているかを確かめる。
func checkKnownOutcome(t *testing.T, tr domain.Trace) {
	t.Helper()
	r := tr.Result
	if r == nil || !r.Interrupted {
		t.Fatalf("result = %+v, want an interrupted one", r)
	}
	if len(r.Captures) != 1 || len(r.CaptureSkips) != 1 {
		t.Fatalf("captures = %+v, skips = %+v, want one of each", r.Captures, r.CaptureSkips)
	}
	if r.SubmitFailure == nil || r.SubmitFailure.Reason != "denied" || r.Overhead == nil {
		t.Errorf("submit failure = %+v, overhead = %+v, want both", r.SubmitFailure, r.Overhead)
	}
	if at := r.Captures[0].At; at.After(r.FinishedAt) {
		t.Errorf("finished at %v, before the capture at %v", r.FinishedAt, at)
	}
	if err := tr.Validate(); err != nil {
		t.Error(err)
	}
}

// addKnownOutcome は、記録 id に、完了するまでメモリにだけあるものを足す。
func addKnownOutcome(t *testing.T, tracing *usecase.Tracing, captures *capturesfake.Capturer, id domain.TraceID) {
	t.Helper()
	hit(captures, kcmProcess, fnSyncDeployment, 1, 2) // 1つ取ると上限に届き、2つめは取らなかったマークになる。
	tracing.SubmissionFailed(id, domain.SubmitFailure{Reason: "denied"})
	if err := tracing.SetOverhead(id, domain.Overhead{}); err != nil {
		t.Fatal(err)
	}
}

// 記録を終えるときの保存に1回だけ失敗しても、取ったスナップショットのマークなどはトレースに残り、ゴールに結んだトレースの
// スナップショットを、上限のために消さない。
func TestInterruptedTraceKeepsWhatIsOnlyInMemory(t *testing.T) {
	ctx := testContext(t)
	s := newDiskStores(t)
	store := &failingFinish{TraceStore: s.traces}
	store.left.Store(1)
	tracing, _, captures := captureTracing(t, store)
	id, err := tracing.Start(ctx, deploymentHeader)
	if err != nil {
		t.Fatal(err)
	}
	linkedGoal(t, s.goals, id)
	addKnownOutcome(t, tracing, captures, id)
	if _, err := tracing.Stop(ctx); err == nil {
		t.Fatal("Stop succeeded though the store failed")
	}
	tr, err := s.traces.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	checkKnownOutcome(t, tr)

	space := newCaptureSpace(t, captures, s.traces, s.goals, 1)
	res, err := space.Evict(ctx, usecase.CaptureSpaceRequest{Processes: []domain.Process{spaceProc}})
	if err != nil || len(res.Deleted) != 0 {
		t.Errorf("Evict deleted %v (%v), want the capture of the goal kept", capIDs(res.Deleted), err)
	}
}

// 完了できなかったトレースは、保存できるようになったら、次の記録を待たずに完了する。記録の途中は試さず、いまの記録も完了しない。
// 時間は synctest で進める。
func TestRetryUnfinishedWaitsForTheRecording(t *testing.T) {
	s := newDiskStores(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		store := &failingFinish{TraceStore: s.traces}
		tracing, _, captures := captureTracing(t, store)
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			tracing.RetryUnfinished(ctx)
		}()
		finished := func(id domain.TraceID) bool {
			t.Helper()
			tr, err := s.traces.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			return tr.Result != nil
		}

		left, err := tracing.Start(ctx, deploymentHeader)
		if err != nil {
			t.Fatal(err)
		}
		addKnownOutcome(t, tracing, captures, left)
		store.left.Store(1 << 30)
		if _, err := tracing.Stop(ctx); err == nil {
			t.Fatal("Stop succeeded though the store failed")
		}
		time.Sleep(2 * time.Minute) // 何度か試して、どれも失敗する。
		current, err := tracing.Start(ctx, deploymentHeader)
		if err != nil {
			t.Fatal(err)
		}
		store.left.Store(0)
		time.Sleep(2 * time.Minute)
		if finished(left) || finished(current) {
			t.Fatalf("while recording: the left trace finished %v, the current one %v, want neither", finished(left), finished(current))
		}

		if _, err := tracing.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(31 * time.Second)
		synctest.Wait()
		tr, err := s.traces.Get(ctx, left)
		if err != nil {
			t.Fatal(err)
		}
		checkKnownOutcome(t, tr)
		if tr, err := s.traces.Get(ctx, current); err != nil || tr.Result == nil || tr.Result.Interrupted {
			t.Errorf("the current trace = %+v, %v, want it finished normally", tr.Result, err)
		}

		cancel()
		<-stopped // 残っていれば、synctest がデッドロックとして落とす。
	})
}

// 前のバックエンドが残したトレースを、起動したときに完了できなくても、保存できるようになったら完了する。
func TestRetryUnfinishedFinishesTheTracesOfThePreviousBackend(t *testing.T) {
	s := newDiskStores(t)
	left, err := s.traces.Create(t.Context(), domain.TraceHeader{StartedAt: retentionStart})
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		store := &failingFinish{TraceStore: s.traces}
		store.left.Store(1)
		tracing, _, _ := captureTracing(t, store)
		if err := tracing.FinishInterrupted(t.Context()); err == nil {
			t.Fatal("FinishInterrupted succeeded though the store failed")
		}
		go tracing.RetryUnfinished(t.Context())
		time.Sleep(31 * time.Second)
		synctest.Wait()
		if tr, err := s.traces.Get(t.Context(), left); err != nil || tr.Result == nil || !tr.Result.Interrupted {
			t.Errorf("the trace of the previous backend = %+v, %v, want it finished as interrupted", tr.Result, err)
		}
	})
}

// 続けて2つ完了できなくても、どちらも忘れない。
func TestNextRecordingFinishesEveryTraceLeft(t *testing.T) {
	ctx := testContext(t)
	s := newDiskStores(t)
	store := &failingFinish{TraceStore: s.traces}
	tracing, _, _ := captureTracing(t, store)
	var left []domain.TraceID
	store.left.Store(1 << 30)
	for range 2 {
		id, err := tracing.Start(ctx, deploymentHeader)
		if err != nil {
			t.Fatal(err)
		}
		left = append(left, id)
		if _, err := tracing.Stop(ctx); err == nil {
			t.Fatal("Stop succeeded though the store failed")
		}
	}
	store.left.Store(0)
	if _, err := tracing.Start(ctx, deploymentHeader); err != nil {
		t.Fatal(err)
	}
	list, err := s.traces.List(ctx, domain.TraceFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, sum := range list {
		if slices.Contains(left, sum.ID) != sum.Finished {
			t.Errorf("trace %s finished = %v, want only the two left ones finished", sum.ID, sum.Finished)
		}
	}
	if _, err := tracing.Stop(ctx); err != nil {
		t.Error(err)
	}
}
