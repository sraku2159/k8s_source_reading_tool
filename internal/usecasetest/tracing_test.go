package usecasetest_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	factfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/fake"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// fixedTargets は決まった記録の対象を返す。
type fixedTargets []usecase.Target

func (f fixedTargets) Targets() []usecase.Target { return f }

// tracingSetup は、kube-controller-manager のフェイクのプロセスを1つ記録する Tracing と、その部品。
type tracingSetup struct {
	tracing *usecase.Tracing
	tracer  *tracerfake.Tracer
	store   *storefake.Store
	// targets は、記録の対象。要素を置き換えると、対象のプロセスを替えられる。
	targets fixedTargets
	stopped chan usecase.StopResult
}

// testRestartGrace は、テストで、どのアタッチのイベントも終わったあとアタッチし直しを待つ時間。
const testRestartGrace = 200 * time.Millisecond

func newTracing(t *testing.T, tracer port.Tracer, fake *tracerfake.Tracer, quiet, maxDuration time.Duration) tracingSetup {
	t.Helper()
	return newTracingWithGrace(t, tracer, fake, quiet, maxDuration, testRestartGrace)
}

func newTracingWithGrace(t *testing.T, tracer port.Tracer, fake *tracerfake.Tracer, quiet, maxDuration, grace time.Duration) tracingSetup {
	t.Helper()
	s := tracingSetup{
		tracer: fake, store: storefake.New(), stopped: make(chan usecase.StopResult, 4),
		targets: fixedTargets{{Process: kcmProcess, Source: deploymentHeader.Source}},
	}
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: s.store,
	})
	var err error
	s.tracing, err = usecase.NewTracing(usecase.TracingConfig{
		Recorder:     rec,
		Targets:      s.targets,
		QuietPeriod:  quiet,
		MaxDuration:  maxDuration,
		RestartGrace: grace,

		OnStop: func(r usecase.StopResult) { s.stopped <- r },
		Now:    func() time.Time { return deploymentHeader.StartedAt },
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// waitStopped は、OnStop に渡った結果を待つ。
func (s tracingSetup) waitStopped(t *testing.T) usecase.StopResult {
	t.Helper()
	select {
	case r := <-s.stopped:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("recording did not stop")
		return usecase.StopResult{}
	}
}

// TestTracingStartsWithoutSubmission は、送信のない（kubectl で送る前の）記録を始めて Stop で終え、
// トレースの開始の時刻が補われ、記録の途中が Current で分かることを確かめる。
func TestTracingStartsWithoutSubmission(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	s := newTracing(t, fake, fake, time.Hour, time.Hour)

	id, err := s.tracing.Start(ctx, domain.TraceHeader{Source: deploymentHeader.Source})
	if err != nil {
		t.Fatal(err)
	}
	if cur, ok := s.tracing.Current(); !ok || cur != id {
		t.Fatalf("Current = (%s, %v), want (%s, true)", cur, ok, id)
	}
	if cur, ok := s.tracing.CurrentRecording(); !ok || cur.ID != id || cur.Object != (domain.SubmittedObject{}) || len(cur.Startup) != 0 {
		t.Errorf("CurrentRecording = (%+v, %v), want %s without an object and startup", cur, ok, id)
	}
	if _, err := s.tracing.Start(ctx, deploymentHeader); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Errorf("second Start = %v, want ErrAlreadyExists", err)
	}
	fake.Run(kcmProcess, workqueueAdd("default/web"))
	fake.Run(kcmProcess, syncDeployment("default/web"))

	tr, err := s.tracing.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if tr.ID != id || tr.Result == nil || len(tr.Steps) != 2 {
		t.Fatalf("trace = %s (finished %v, %d steps), want %s finished with 2 steps", tr.ID, tr.Result != nil, len(tr.Steps), id)
	}
	if !tr.Header.StartedAt.Equal(deploymentHeader.StartedAt) || tr.Header.Object != (domain.SubmittedObject{}) {
		t.Errorf("header = %+v, want StartedAt %s and no object", tr.Header, deploymentHeader.StartedAt)
	}
	if r := s.waitStopped(t); r.Reason != usecase.StopRequested || r.ID != id || r.Err != nil {
		t.Errorf("OnStop = %+v, want requested for %s", r, id)
	}
	if _, ok := s.tracing.Current(); ok {
		t.Error("Current reports a recording after Stop")
	}
	if _, err := s.tracing.Stop(ctx); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Stop without a recording = %v, want ErrNotFound", err)
	}
	// 終えたあとは次の記録を始められる。
	if _, err := s.tracing.Start(ctx, deploymentHeader); err != nil {
		t.Fatalf("Start after Stop: %v", err)
	}
	if cur, ok := s.tracing.CurrentRecording(); !ok || cur.Object != deploymentHeader.Object || len(cur.Startup) != 0 {
		t.Errorf("CurrentRecording = (%+v, %v), want the submitted object %+v", cur, ok, deploymentHeader.Object)
	}
	if _, err := s.tracing.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestTracingStopTrace は、StopTrace が、指したトレースの記録だけを終え、ほかの記録を止めないことを確かめる。
func TestTracingStopTrace(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	s := newTracing(t, fake, fake, time.Hour, time.Hour)

	first, err := s.tracing.Start(ctx, deploymentHeader)
	if err != nil {
		t.Fatal(err)
	}
	if tr, err := s.tracing.StopTrace(ctx, first); err != nil || tr.ID != first || tr.Result == nil {
		t.Fatalf("StopTrace(%s) = %s (finished %v), %v, want it finished", first, tr.ID, tr.Result != nil, err)
	}
	if _, err := s.tracing.StopTrace(ctx, first); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("StopTrace without a recording = %v, want ErrNotFound", err)
	}
	second, err := s.tracing.Start(ctx, deploymentHeader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.tracing.StopTrace(ctx, first); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("StopTrace(%s) while recording %s = %v, want ErrNotFound", first, second, err)
	}
	if cur, ok := s.tracing.Current(); !ok || cur != second {
		t.Errorf("Current = (%s, %v), want %s still being recorded", cur, ok, second)
	}
	// 待つのをやめても、記録は終わる。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.tracing.StopTrace(canceled, second); err != nil && !errors.Is(err, context.Canceled) {
		t.Errorf("StopTrace with a canceled context = %v, want nil or canceled", err)
	}
	// 2つの記録の OnStop は、順番が入れ替わることがある。
	reasons := map[domain.TraceID]usecase.StopReason{}
	for range 2 {
		r := s.waitStopped(t)
		reasons[r.ID] = r.Reason
	}
	if want := (map[domain.TraceID]usecase.StopReason{first: usecase.StopByStarter, second: usecase.StopByStarter}); !maps.Equal(reasons, want) {
		t.Errorf("OnStop reasons = %v, want %v", reasons, want)
	}
}

// TestTracingStopsWhenQuiet は、静かな時間を最初のステップから測ること（ステップがないうちは終えないこと）と、
// ステップが途絶えたら自動で終えることを確かめる。
func TestTracingStopsWhenQuiet(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	const quiet = 50 * time.Millisecond
	s := newTracing(t, fake, fake, quiet, time.Hour)

	id, err := s.tracing.Start(ctx, deploymentHeader)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * quiet)
	if _, ok := s.tracing.Current(); !ok {
		t.Fatal("recording stopped before the first step")
	}
	fake.Run(kcmProcess, workqueueAdd("default/web"))
	r := s.waitStopped(t)
	if r.Reason != usecase.StopQuiet || r.ID != id || r.Err != nil || r.Trace.Result == nil || len(r.Trace.Steps) != 1 {
		t.Fatalf("OnStop = %+v, want quiet with a finished trace of 1 step", r)
	}
	if _, ok := s.tracing.Current(); ok {
		t.Error("Current reports a recording after it stopped")
	}
	got, err := s.store.Get(ctx, id)
	if err != nil || got.Result == nil {
		t.Errorf("stored trace = (finished %v, %v), want finished", got.Result != nil, err)
	}
}

// TestTracingStopsAtMaxDuration は、ステップがなくても上限の時間で終えることを確かめる。
func TestTracingStopsAtMaxDuration(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	s := newTracing(t, fake, fake, time.Hour, 50*time.Millisecond)

	if _, err := s.tracing.Start(ctx, deploymentHeader); err != nil {
		t.Fatal(err)
	}
	if r := s.waitStopped(t); r.Reason != usecase.StopMaxDuration || r.Err != nil || r.Trace.Result == nil {
		t.Fatalf("OnStop = %+v, want max-duration with a finished trace", r)
	}
}

// TestTracingHeldIgnoresQuietAndMaxDuration は、StartHeld で始めた記録が、静かな時間と上限の時間では終わらず、
// Stop で終わることを確かめる（追跡の重さの測定、#396）。
func TestTracingHeldIgnoresQuietAndMaxDuration(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	const limit = 30 * time.Millisecond
	s := newTracing(t, fake, fake, limit, limit)

	id, err := s.tracing.StartHeld(ctx, deploymentHeader)
	if err != nil {
		t.Fatal(err)
	}
	fake.Run(kcmProcess, workqueueAdd("default/web"))
	time.Sleep(10 * limit)
	if cur, ok := s.tracing.Current(); !ok || cur != id {
		t.Fatalf("Current = (%s, %v) after the quiet period and the limit, want (%s, true)", cur, ok, id)
	}
	tr, err := s.tracing.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if tr.ID != id || tr.Result == nil || len(tr.Steps) != 1 {
		t.Fatalf("trace = %s (finished %v, %d steps), want %s finished with 1 step", tr.ID, tr.Result != nil, len(tr.Steps), id)
	}
	if r := s.waitStopped(t); r.Reason != usecase.StopRequested {
		t.Errorf("OnStop reason = %q, want requested", r.Reason)
	}
	// 次に Start で始めた記録は、これまでどおり上限の時間で終わる。
	if _, err := s.tracing.Start(ctx, deploymentHeader); err != nil {
		t.Fatal(err)
	}
	if r := s.waitStopped(t); r.Reason != usecase.StopMaxDuration {
		t.Errorf("OnStop reason after Start = %q, want max-duration", r.Reason)
	}
}

// endingTracer は、テストが end を呼ぶと、アタッチしたセッションのイベントを終える（プロセスが終わった形）。
type endingTracer struct {
	*tracerfake.Tracer
	mu       sync.Mutex
	sessions []port.TraceSession
}

func (e *endingTracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	s, err := e.Tracer.Attach(ctx, p)
	if err == nil {
		e.mu.Lock()
		e.sessions = append(e.sessions, s)
		e.mu.Unlock()
	}
	return s, err
}

// endFirst は、最初にアタッチしたセッションだけを外す（そのプロセスが終わったときの模擬）。
func (e *endingTracer) endFirst(ctx context.Context) {
	e.mu.Lock()
	defer e.mu.Unlock()
	_ = e.sessions[0].Detach(ctx)
}

func (e *endingTracer) end(ctx context.Context) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range e.sessions {
		_ = s.Detach(ctx)
	}
}

// TestTracingStopsWhenTargetsEnd は、どのアタッチのイベントも終わり、アタッチし直しを待つ時間が過ぎたら
// 記録を終えることを確かめる。
func TestTracingStopsWhenTargetsEnd(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	ending := &endingTracer{Tracer: fake}
	s := newTracing(t, ending, fake, time.Hour, time.Hour)

	if _, err := s.tracing.Start(ctx, deploymentHeader); err != nil {
		t.Fatal(err)
	}
	fake.Run(kcmProcess, workqueueAdd("default/web"))
	ending.end(ctx)
	r := s.waitStopped(t)
	if r.Reason != usecase.StopTargetsEnded || r.Err != nil || len(r.Trace.Steps) != 1 {
		t.Fatalf("OnStop = %+v, want targets-ended with 1 step", r)
	}
}

// TestTracingFollowsRestartedProcess は、記録の途中に起動し直したコンポーネントのマークをトレースに足し、
// 新しいプロセスのイベントを同じトレースに足し続けることを確かめる。起動し直しでは古いプロセスが先に終わるので、
// 古いプロセスのイベントが終わってから伝える。
func TestTracingFollowsRestartedProcess(t *testing.T) {
	ctx := testContext(t)
	restarted := domain.Process{Component: kcm, PID: 101, BinaryPath: kcmProcess.BinaryPath}
	fake := tracerfake.New(kcmProcess, restarted)
	ending := &endingTracer{Tracer: fake}
	s := newTracing(t, ending, fake, time.Hour, time.Hour)
	mark := domain.RestartMark{Component: kcm, At: deploymentHeader.StartedAt.Add(time.Second), Reason: domain.RestartLeaderLost}
	target := usecase.Target{Process: restarted, Source: deploymentHeader.Source}

	// 記録していなければ何もしない。
	if err := s.tracing.Restarted(ctx, target, mark); err != nil {
		t.Fatalf("Restarted while not recording = %v", err)
	}
	id, err := s.tracing.Start(ctx, deploymentHeader)
	if err != nil {
		t.Fatal(err)
	}
	fake.Run(kcmProcess, workqueueAdd("default/web"))
	waitSteps(t, s.store, id, 1)
	ending.endFirst(ctx) // 古いプロセスが終わった。
	if err := s.tracing.Restarted(ctx, target, mark); err != nil {
		t.Fatalf("Restarted = %v", err)
	}
	fake.Run(restarted, workqueueAdd("default/web"))
	waitSteps(t, s.store, id, 2)

	tr, err := s.tracing.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Steps) != 2 || len(tr.Restarts) != 1 || tr.Restarts[0] != mark {
		t.Fatalf("trace = %d steps, restarts %+v, want 2 steps and [%+v]", len(tr.Steps), tr.Restarts, mark)
	}
	// 記録を終えたあとは何もしない。
	if err := s.tracing.Restarted(ctx, target, mark); err != nil {
		t.Fatalf("Restarted after Stop = %v", err)
	}
}

// TestTracingWaitsForRestartWithoutQuiet は、どのアタッチのイベントも終わったあと、アタッチし直しを待つあいだは
// 静かな時間で記録を終えず、アタッチし直したら静かな時間を測り直すことを確かめる（起動し直しには静かな時間より
// 長くかかることがある）。
func TestTracingWaitsForRestartWithoutQuiet(t *testing.T) {
	ctx := testContext(t)
	restarted := domain.Process{Component: kcm, PID: 101, BinaryPath: kcmProcess.BinaryPath}
	fake := tracerfake.New(kcmProcess, restarted)
	ending := &endingTracer{Tracer: fake}
	const quiet = 100 * time.Millisecond
	s := newTracingWithGrace(t, ending, fake, quiet, time.Hour, time.Hour)
	id, err := s.tracing.Start(ctx, deploymentHeader)
	if err != nil {
		t.Fatal(err)
	}
	fake.Run(kcmProcess, workqueueAdd("default/web"))
	waitSteps(t, s.store, id, 1)
	ending.endFirst(ctx)

	select {
	case r := <-s.stopped:
		t.Fatalf("the recording stopped while waiting for the restarted process: %+v", r)
	case <-time.After(5 * quiet):
	}
	mark := domain.RestartMark{Component: kcm, At: deploymentHeader.StartedAt, Reason: domain.RestartLeaderLost}
	if err := s.tracing.Restarted(ctx, usecase.Target{Process: restarted, Source: deploymentHeader.Source}, mark); err != nil {
		t.Fatalf("Restarted = %v", err)
	}
	if r := s.waitStopped(t); r.Reason != usecase.StopQuiet || r.Err != nil || len(r.Trace.Restarts) != 1 {
		t.Fatalf("OnStop = %+v, want quiet with the restart mark", r)
	}
}

// waitSteps は、記録の途中のトレースのステップが n 個になるまで待つ。
func waitSteps(t *testing.T, store port.TraceStore, id domain.TraceID, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		tr, err := store.Get(context.Background(), id)
		if err == nil && len(tr.Steps) >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("trace %s has %d steps (err %v), want %d", id, len(tr.Steps), err, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestTracingErrors は、組み立ての入力の欠けと、記録の対象がないときに、トレースを作らずに失敗することを確かめる。
func TestTracingErrors(t *testing.T) {
	ctx := testContext(t)
	if _, err := usecase.NewTracing(usecase.TracingConfig{}); err == nil {
		t.Error("NewTracing without inputs succeeded")
	}
	store := storefake.New()
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracerfake.New(kcmProcess), Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store,
	})
	if _, err := usecase.NewTracing(usecase.TracingConfig{Recorder: rec, Targets: fixedTargets{}, QuietPeriod: -time.Second}); err == nil {
		t.Error("NewTracing with a negative quiet period succeeded")
	}
	if _, err := usecase.NewTracing(usecase.TracingConfig{Recorder: rec, Targets: fixedTargets{}, RestartGrace: -time.Second}); err == nil {
		t.Error("NewTracing with a negative restart grace succeeded")
	}
	tracing, err := usecase.NewTracing(usecase.TracingConfig{Recorder: rec, Targets: fixedTargets{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tracing.Start(ctx, deploymentHeader); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("Start without targets = %v, want ErrNotReady", err)
	}
	if list, err := store.List(ctx, domain.TraceFilter{}); err != nil || len(list) != 0 {
		t.Errorf("traces after failed Start = (%v, %v), want none", list, err)
	}
	if _, ok := tracing.Current(); ok {
		t.Error("Current reports a recording after a failed Start")
	}
}

// TestTracingStarting は、記録の途中なら、動き出す前のプロセスに追跡をアタッチし、あとで Restarted が同じプロセスを伝えても
// 二重にアタッチしないことと、記録していなければ何もしないことを確かめる（#822）。
func TestTracingStarting(t *testing.T) {
	ctx := testContext(t)
	restarted := domain.Process{Component: kcm, PID: 101, BinaryPath: kcmProcess.BinaryPath}
	fake := tracerfake.New(kcmProcess, restarted)
	s := newTracing(t, fake, fake, time.Hour, time.Hour)
	mark := domain.RestartMark{Component: kcm, At: deploymentHeader.StartedAt.Add(time.Second), Reason: domain.RestartLeaderLost}
	target := usecase.Target{Process: restarted, Source: deploymentHeader.Source}
	again := usecase.Launch{Target: target, Again: true}
	if err := s.tracing.Starting(ctx, again); err != nil {
		t.Fatalf("Starting while not recording = %v", err)
	}
	id, err := s.tracing.Start(ctx, deploymentHeader)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.tracing.Starting(ctx, again); err != nil {
		t.Fatalf("Starting = %v", err)
	}
	fake.Run(restarted, workqueueAdd("default/web"))
	waitSteps(t, s.store, id, 1)
	if err := s.tracing.Restarted(ctx, target, mark); err != nil {
		t.Fatalf("Restarted = %v", err)
	}
	fake.Run(restarted, workqueueAdd("default/web"))
	tr, err := s.tracing.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Steps) != 2 || len(tr.Restarts) != 1 {
		t.Errorf("trace = %d steps, restarts %+v, want each of the 2 calls once and the mark", len(tr.Steps), tr.Restarts)
	}
	if err := s.tracing.Starting(ctx, again); err != nil {
		t.Errorf("Starting after Stop = %v", err)
	}

	// 記録の途中にビルドし直したプロセスは、見出しの参照先や設定値と合わないので、そのあと定義を変えても、起動し直しても、アタッチしない。
	// ここから先が入らないことを、マークで1度だけ残す。
	if _, err := s.tracing.Start(ctx, deploymentHeader); err != nil {
		t.Fatal(err)
	}
	if err := s.tracing.Starting(ctx, usecase.Launch{Target: target}); err != nil {
		t.Fatalf("Starting a rebuilt process = %v", err)
	}
	s.targets[0] = target
	if err := errors.Join(s.tracing.ReloadProbes(ctx), s.tracing.Starting(ctx, again), s.tracing.Restarted(ctx, target, mark)); err != nil {
		t.Fatalf("after the rebuild: %v", err)
	}
	fake.Run(restarted, workqueueAdd("default/rebuilt"))
	if tr, err = s.tracing.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if len(tr.Steps) != 0 || len(tr.Restarts) != 1 || tr.Restarts[0].Component != kcm || tr.Restarts[0].Reason != domain.RestartUnrecorded {
		t.Errorf("trace after the rebuild = %d steps, restarts %+v, want no steps and one unrecorded mark", len(tr.Steps), tr.Restarts)
	}
}

// TestRecordStart は、起動の操作を最初から記録し、最初のコンポーネントを動かす前に始め、続くコンポーネントにも動かす前に
// アタッチして、操作が終わったら（失敗でも）記録を終えて、操作のエラーをそのまま返すことを確かめる（#823）。
func TestRecordStart(t *testing.T) {
	ctx := testContext(t)
	second := domain.Process{Component: kcm, PID: 101, BinaryPath: kcmProcess.BinaryPath}
	unobserved := domain.Process{Component: "no-probes", PID: 102, BinaryPath: kcmProcess.BinaryPath}
	fake := tracerfake.New(kcmProcess, second, unobserved)
	s := newTracing(t, fake, fake, time.Millisecond, time.Millisecond)
	target := func(p domain.Process) usecase.Launch {
		return usecase.Launch{Target: usecase.Target{Process: p, Source: deploymentHeader.Source}}
	}
	plan := func() (domain.TraceHeader, []usecase.Target) {
		return domain.TraceHeader{Source: deploymentHeader.Source}, []usecase.Target{target(kcmProcess).Target}
	}
	failed := errors.New("a component exited at once")
	err := s.tracing.RecordStart(ctx, plan, func(ctx context.Context) error {
		// ソースの取得とビルドのあいだに、ほかの記録を始めさせない。
		if _, err := s.tracing.Start(ctx, deploymentHeader); !errors.Is(err, domain.ErrAlreadyExists) {
			t.Errorf("Start before the first component starts = %v, want ErrAlreadyExists", err)
		}
		if err := s.tracing.Starting(ctx, target(unobserved)); err != nil {
			t.Errorf("Starting(%v) = %v", unobserved, err)
		}
		if id, ok := s.tracing.Current(); ok {
			t.Errorf("recording %s before a component with probes started", id)
		}
		for _, p := range []domain.Process{kcmProcess, second} {
			if err := s.tracing.Starting(ctx, target(p)); err != nil {
				t.Errorf("Starting(%v) = %v", p, err)
			}
			fake.Run(p, workqueueAdd("default/web"))
		}
		id, ok := s.tracing.Current()
		if !ok {
			t.Fatal("not recording after a component started")
		}
		if cur, _ := s.tracing.CurrentRecording(); !slices.Contains(cur.Startup, kcmProcess.Component) || cur.Object != (domain.SubmittedObject{}) {
			t.Errorf("CurrentRecording = %+v, want the startup with %s and no object", cur, kcmProcess.Component)
		}
		waitSteps(t, s.store, id, 2)
		if err := s.tracing.RecordStart(ctx, plan, func(context.Context) error {
			t.Error("the second start ran")
			return nil
		}); !errors.Is(err, domain.ErrAlreadyExists) {
			t.Errorf("RecordStart while recording = %v, want ErrAlreadyExists", err)
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Errorf("RecordStart = %v, want the error of run", err)
	}
	r := s.waitStopped(t)
	if r.Reason != usecase.StopStartDone || r.Err != nil || len(r.Trace.Steps) != 2 {
		t.Errorf("OnStop = %+v, want start-done with 2 steps", r)
	}
	// 動かしたコンポーネントと、起動に失敗した理由が残る。
	if got := r.Trace.Header.Startup; !slices.Equal(got, []domain.ComponentName{kcm}) {
		t.Errorf("header.Startup = %v, want %v", got, kcm)
	}
	if got := r.Trace.Result.StartError; got != failed.Error() {
		t.Errorf("result.StartError = %q, want %q", got, failed)
	}
	if id, ok := s.tracing.Current(); ok {
		t.Errorf("still recording %s after the start ended", id)
	}
	if err := s.tracing.Starting(ctx, target(second)); err != nil {
		t.Errorf("Starting after the start = %v", err)
	}
	if id, ok := s.tracing.Current(); ok {
		t.Errorf("recording %s though no start is being recorded", id)
	}
}

// TestRecordStartKeepsReasonAfterTargetsEnd は、起動してすぐ終わったコンポーネントを起動の操作が待っているあいだは記録を
// 終えず、操作が失敗した理由をトレースに残すことを確かめる。
func TestRecordStartKeepsReasonAfterTargetsEnd(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	ending := &endingTracer{Tracer: fake}
	s := newTracingWithGrace(t, ending, fake, time.Millisecond, time.Millisecond, time.Millisecond)
	plan := func() (domain.TraceHeader, []usecase.Target) { return domain.TraceHeader{}, nil }
	failed := errors.New("the component did not become ready")
	err := s.tracing.RecordStart(ctx, plan, func(ctx context.Context) error {
		if err := s.tracing.Starting(ctx, usecase.Launch{Target: usecase.Target{Process: kcmProcess}}); err != nil {
			return err
		}
		fake.Run(kcmProcess, workqueueAdd("default/web"))
		ending.end(ctx)
		select {
		case r := <-s.stopped:
			t.Errorf("OnStop = %+v while the start is running", r)
		case <-time.After(50 * time.Millisecond): // アタッチし直しを待つ時間より十分に長い
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatalf("RecordStart = %v, want the error of run", err)
	}
	r := s.waitStopped(t)
	if r.Reason != usecase.StopStartDone || r.Err != nil || len(r.Trace.Steps) != 1 || r.Trace.Result.StartError != failed.Error() {
		t.Errorf("OnStop = %+v, want start-done with 1 step and the reason of the failure", r)
	}
	if got := r.Trace.Header.Startup; !slices.Equal(got, []domain.ComponentName{kcm}) {
		t.Errorf("header.Startup = %v, want %v", got, kcm)
	}
}

// TestRecordStartStoppedByHand は、起動の途中で記録を終えたら、続くコンポーネントで記録を始め直さず、起動は続くことを
// 確かめる。記録の途中のとき（別の記録）は、起動せずに断る。
func TestRecordStartStoppedByHand(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	s := newTracing(t, fake, fake, time.Hour, time.Hour)
	target := usecase.Launch{Target: usecase.Target{Process: kcmProcess, Source: deploymentHeader.Source}}
	plan := func() (domain.TraceHeader, []usecase.Target) { return domain.TraceHeader{}, nil }
	if err := s.tracing.RecordStart(ctx, plan, func(ctx context.Context) error {
		if err := s.tracing.Starting(ctx, target); err != nil {
			return err
		}
		if _, err := s.tracing.Stop(ctx); err != nil {
			return err
		}
		if err := s.tracing.Starting(ctx, target); err != nil {
			return err
		}
		if id, ok := s.tracing.Current(); ok {
			t.Errorf("recording %s again after Stop", id)
		}
		return nil
	}); err != nil {
		t.Fatalf("RecordStart = %v", err)
	}

	if _, err := s.tracing.Start(ctx, deploymentHeader); err != nil {
		t.Fatal(err)
	}
	if err := s.tracing.RecordStart(ctx, plan, func(context.Context) error {
		t.Error("the start ran while another trace is being recorded")
		return nil
	}); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Errorf("RecordStart while recording = %v, want ErrAlreadyExists", err)
	}
	if _, err := s.tracing.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

// brokenTracer は、broken のプロセスへのアタッチに失敗する Tracer。
type brokenTracer struct {
	port.Tracer
	broken domain.Process
}

func (b brokenTracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	if p == b.broken {
		return nil, errors.New("attach is broken")
	}
	return b.Tracer.Attach(ctx, p)
}

// TestRecordStartTellsWhatIsMissing は、起動の記録が、すべてのコンポーネントの置けなかった定義を見出しに書くことと、
// 記録できなかったときに、起動は失敗にせず、手順の失敗として知らせることを確かめる。最初のコンポーネントで始められなければ、
// 途中のコンポーネントから始めない。
func TestRecordStartTellsWhatIsMissing(t *testing.T) {
	ctx := testContext(t)
	second := domain.Process{Component: "second", PID: 101, BinaryPath: kcmProcess.BinaryPath}
	launch := func(p domain.Process) usecase.Launch {
		return usecase.Launch{Target: usecase.Target{Process: p, Source: deploymentHeader.Source}}
	}
	// 2つめのコンポーネントの値は、読む項目がバイナリにない。まだ動かしていないときに書く見出しにも、その理由を残す。
	secondProbe := domain.Probe{ID: "second-main", Component: second.Component, Function: fnLeaseRenew, Detail: domain.DetailStep, StepKind: "main",
		Extract: []domain.Extraction{{Name: "parent", Expr: "runtime.curg.parentGoid"}}}
	facts, err := usecase.NewFactCollector(factfake.New(domain.FactDWARFField))
	mustDo(t, err)
	unplaced := domain.UnplacedProbe{Probe: domain.Probe{ID: "second-line", Component: second.Component, Function: fnLeaseRenew, Detail: domain.DetailStep, StepKind: "line"}, Point: domain.ProbeEntry, Reason: domain.UnplacedFunctionMissing}
	cases := []struct {
		name   string
		broken domain.Process
		probes []domain.Probe
		// wantFailed は、手順 record の失敗の対象。wantTrace は、トレースが残るか。
		wantFailed []string
		wantTrace  bool
	}{
		{name: "all recorded", probes: append([]domain.Probe{secondProbe}, kcmProbes...), wantTrace: true},
		{name: "first cannot be attached", broken: kcmProcess, probes: append([]domain.Probe{secondProbe}, kcmProbes...), wantFailed: []string{string(kcm)}},
		{name: "second cannot be attached", broken: second, probes: append([]domain.Probe{secondProbe}, kcmProbes...), wantFailed: []string{"second"}, wantTrace: true},
		{name: "no probes", wantFailed: []string{""}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			events := &recordedEvents{}
			stopped := make(chan usecase.StopResult, 1)
			tracing, err := usecase.NewTracing(usecase.TracingConfig{
				Recorder: newRecorder(t, usecase.RecorderConfig{
					Tracer: brokenTracer{Tracer: tracerfake.New(kcmProcess, second), broken: c.broken},
					Probes: probefake.New(c.probes...).WithUnplaced(unplaced),
					Rules:  builtinRules(t), Store: storefake.New(), Events: events, Facts: facts,
				}),
				Targets: fixedTargets{}, OnStop: func(r usecase.StopResult) { stopped <- r },
			})
			if err != nil {
				t.Fatal(err)
			}
			plan := func() (domain.TraceHeader, []usecase.Target) {
				return domain.TraceHeader{Source: deploymentHeader.Source}, []usecase.Target{launch(kcmProcess).Target, launch(second).Target}
			}
			if err := tracing.RecordStart(ctx, plan, func(ctx context.Context) error {
				for _, p := range []domain.Process{kcmProcess, second} {
					if err := tracing.Starting(ctx, launch(p)); (err != nil) != (p == c.broken) {
						t.Errorf("Starting(%s) = %v", p.Component, err)
					}
				}
				return nil
			}); err != nil {
				t.Errorf("RecordStart = %v, want no error because the start itself succeeded", err)
			}
			if got := events.failedRecords(); !slices.Equal(got, c.wantFailed) {
				t.Errorf("failed records = %q, want %q", got, c.wantFailed)
			}
			select {
			case r := <-stopped:
				if !c.wantTrace || len(r.Trace.Header.Unplaced[second.Component]) != 1 {
					t.Errorf("trace with unplaced %v, want a trace: %v, with the unplaced probe of the second component", r.Trace.Header.Unplaced, c.wantTrace)
				}
				if len(r.Trace.Header.MissingValues[second.Component]) != 1 {
					t.Errorf("missing values = %+v, want the value of the second component", r.Trace.Header.MissingValues)
				}
			case <-time.After(100 * time.Millisecond):
				if c.wantTrace {
					t.Error("no trace was recorded")
				}
			}
		})
	}
}

// recordedEvents は、配信されたイベントを覚える port.EventPublisher。
type recordedEvents struct {
	mu     sync.Mutex
	events []domain.UIEvent
}

func (r *recordedEvents) Publish(_ context.Context, kind domain.UIEventKind, data []byte) (domain.UIEventID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := domain.UIEventID(len(r.events) + 1)
	r.events = append(r.events, domain.UIEvent{ID: id, Kind: kind, Data: data})
	return id, nil
}

func (r *recordedEvents) failedRecords() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.events {
		var p usecase.ProgressEvent
		if e.Kind == domain.UIEventClusterProgress && json.Unmarshal(e.Data, &p) == nil && p.Step == usecase.StepRecord && p.Status == usecase.StatusFailed {
			out = append(out, p.Target)
		}
	}
	return out
}
