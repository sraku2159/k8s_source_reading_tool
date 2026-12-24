package httpapi_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// tracingRecording は、本物の usecase.Tracing で httpapi.Recording を満たす。
type tracingRecording struct{ *usecase.Tracing }

func (r tracingRecording) Start(ctx context.Context, object domain.SubmittedObject) (domain.TraceID, error) {
	return r.Tracing.Start(ctx, domain.TraceHeader{Object: object})
}

func (r tracingRecording) Stop(ctx context.Context) (domain.TraceID, error) {
	tr, err := r.Tracing.Stop(ctx)
	return tr.ID, err
}

func (r tracingRecording) StopTrace(ctx context.Context, id domain.TraceID) error {
	_, err := r.Tracing.StopTrace(ctx, id)
	return err
}

func (tracingRecording) RecordStart(ctx context.Context, _ domain.ComponentName, run func(context.Context) error) error {
	return run(ctx)
}

type oneTarget domain.Process

func (p oneTarget) Targets() []usecase.Target {
	return []usecase.Target{{Process: domain.Process(p)}}
}

const etcdTxn = "go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn"

// tracedSubmission は、etcd の Txn を記録する Tracing と、名前が a のものだけ時間切れになる送信先を組み込んだ fixture。
type tracedSubmission struct {
	*fixture
	tracing *usecase.Tracing
	stopped chan usecase.StopResult
	// txn は、etcd の Txn が1回呼ばれたことにする。
	txn func()
}

func newTracedSubmission(t *testing.T, quiet, limit time.Duration) tracedSubmission {
	t.Helper()
	return newTracedSubmissionOf(t, quiet, limit, context.DeadlineExceeded)
}

// newTracedSubmissionOf は、名前が a のものを refusal で断る送信先を組み込む。
func newTracedSubmissionOf(t *testing.T, quiet, limit time.Duration, refusal error) tracedSubmission {
	t.Helper()
	etcd := domain.Process{Component: "etcd", PID: 7, BinaryPath: "/bin/etcd"}
	tracer := tracerfake.New(etcd)
	recorder, err := usecase.NewRecorder(usecase.RecorderConfig{
		Tracer: tracer,
		Probes: probefake.New(domain.Probe{ID: "etcd-txn", Component: "etcd", Function: etcdTxn, Detail: domain.DetailStep, StepKind: "txn"}),
		Store:  tracestorefake.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := tracedSubmission{stopped: make(chan usecase.StopResult, 4)}
	s.tracing, err = usecase.NewTracing(usecase.TracingConfig{
		Recorder: recorder, Targets: oneTarget(etcd), QuietPeriod: quiet, MaxDuration: limit,
		OnStop: func(r usecase.StopResult) { s.stopped <- r },
	})
	if err != nil {
		t.Fatal(err)
	}
	s.fixture = newFixtureWith(t, rejecting("a", refusal), withRecording(tracingRecording{s.tracing}))
	s.txn = func() { tracer.Run(etcd, tracerfake.Call{Function: etcdTxn, Goroutine: 1}) }
	return s
}

// ended は、次に終わった記録を返す。
func (s tracedSubmission) ended(t *testing.T) usecase.StopResult {
	t.Helper()
	select {
	case r := <-s.stopped:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("the recording did not end")
		return usecase.StopResult{}
	}
}

func submitTimedOut(t *testing.T, s tracedSubmission) {
	t.Helper()
	if err := submitConfigMap(t.Context(), s.fixture, "a", ""); connect.CodeOf(err) != connect.CodeDeadlineExceeded {
		t.Fatalf("submit a = %v, want deadline_exceeded", err)
	}
}

// ブレークポイントで止めたまま送信が時間切れになっても、続きを実行したあとの処理が同じトレースに入る。そのあと、いつもと同じく
// 静かな時間が続けば終わる。
func TestStepsAfterATimedOutSubmissionAreRecorded(t *testing.T) {
	s := newTracedSubmission(t, 100*time.Millisecond, time.Hour)
	submitTimedOut(t, s)
	s.txn()
	if r := s.ended(t); r.Reason != usecase.StopQuiet || r.Err != nil || r.Trace.Header.Object.Name != "a" || len(r.Trace.Steps) != 1 {
		t.Errorf("ended = %s (%v) for %q with %d steps, want quiet for a with the step after the timeout", r.Reason, r.Err, r.Trace.Header.Object.Name, len(r.Trace.Steps))
	}
}

// 時間切れの送信の記録も、ステップが届かなければ上限の時間で終わる。
func TestRecordingOfATimedOutSubmissionEndsAtTheLimit(t *testing.T) {
	s := newTracedSubmission(t, time.Hour, 200*time.Millisecond)
	submitTimedOut(t, s)
	r := s.ended(t)
	if r.Reason != usecase.StopMaxDuration || r.Trace.Header.Object.Name != "a" {
		t.Errorf("ended = %s for %q, want max-duration for a", r.Reason, r.Trace.Header.Object.Name)
	}
	if f := r.Trace.Result.SubmitFailure; f == nil || !f.OutcomeUnknown || !strings.Contains(f.Reason, "deadline exceeded") {
		t.Errorf("the failure in the trace = %+v, want the timeout with an unknown outcome", f)
	}
}

// 断られた送信の記録には、断られた理由が残る。成功した送信の記録には何も残らない（#969）。
func TestTraceTellsWhyTheSubmissionWasRefused(t *testing.T) {
	s := newTracedSubmissionOf(t, time.Hour, time.Hour, fmt.Errorf("selector does not match: %w", domain.ErrInvalidArgument))
	if err := submitConfigMap(t.Context(), s.fixture, "a", ""); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("submit a = %v, want invalid_argument", err)
	}
	if f := s.ended(t).Trace.Result.SubmitFailure; f == nil || f.OutcomeUnknown || !strings.Contains(f.Reason, "selector does not match") {
		t.Errorf("the failure in the trace = %+v, want the reason the submission was refused", f)
	}
	if err := submitConfigMap(t.Context(), s.fixture, "b", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.tracing.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f := s.ended(t).Trace.Result.SubmitFailure; f != nil {
		t.Errorf("the failure of the accepted submission = %+v, want none", f)
	}
}

// 時間切れの送信の記録が続いているあいだに次を送ると、その記録を終えて、次のオブジェクトの記録を始める。
func TestSubmissionAfterATimedOutOneHasItsOwnRecording(t *testing.T) {
	s := newTracedSubmission(t, time.Hour, time.Hour)
	submitTimedOut(t, s)
	s.txn()
	if err := submitConfigMap(t.Context(), s.fixture, "b", ""); err != nil {
		t.Fatal(err)
	}
	if r := s.ended(t); r.Reason != usecase.StopByStarter || r.Trace.Header.Object.Name != "a" || len(r.Trace.Steps) != 1 {
		t.Errorf("ended = %s for %q with %d steps, want by-starter for a with 1 step", r.Reason, r.Trace.Header.Object.Name, len(r.Trace.Steps))
	}
	s.txn()
	if _, err := s.tracing.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if r := s.ended(t); r.Trace.Header.Object.Name != "b" || len(r.Trace.Steps) != 1 {
		t.Errorf("second trace is for %q with %d steps, want b with 1 step", r.Trace.Header.Object.Name, len(r.Trace.Steps))
	}
}
