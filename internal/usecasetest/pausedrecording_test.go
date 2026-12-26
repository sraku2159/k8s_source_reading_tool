package usecasetest_test

import (
	"context"
	"slices"
	"testing"
	"time"

	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	publisherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// pausedRecording は、kube-controller-manager と etcd を記録しながら、どちらもブレークポイントで止められる組み立て。
type pausedRecording struct {
	tracingSetup
	breakpoints *usecase.Breakpoints
	debugger    *debuggerfake.Debugger
	ending      *endingTracer
}

var (
	pausedEtcd      = domain.Process{Component: etcd, PID: 200}
	pausedEtcdProbe = domain.Probe{ID: "etcd-put", Component: etcd, Function: "go.etcd.io/etcd/server/v3/mvcc.(*kvstore).put", Detail: domain.DetailStep, StepKind: "etcd-put"}
	// pausedRestarted は、起動し直した kube-controller-manager。
	pausedRestarted = domain.Process{Component: kcm, PID: 101, BinaryPath: kcmProcess.BinaryPath}
)

func newPausedRecording(t *testing.T, quiet, limit, grace time.Duration) pausedRecording {
	t.Helper()
	targets := &swappableTargets{targets: []usecase.Target{
		{Process: kcmProcess, Source: deploymentHeader.Source},
		{Process: pausedEtcd, Source: deploymentHeader.Source},
	}}
	p := pausedRecording{debugger: debuggerfake.New(kcmProcess, pausedEtcd)}
	var err error
	p.breakpoints, err = usecase.NewBreakpoints(usecase.BreakpointsConfig{
		Debugger: p.debugger, Targets: targets, Events: publisherfake.New(),
		OnError: func(err error) { t.Errorf("breakpoints reported %v", err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.breakpoints.Close(context.Background()) })
	for _, process := range []domain.Process{kcmProcess, pausedEtcd} {
		if _, err := p.breakpoints.Set(t.Context(), process.Component, bpLocation); err != nil {
			t.Fatal(err)
		}
	}
	p.tracer = tracerfake.New(kcmProcess, pausedEtcd, pausedRestarted)
	p.ending = &endingTracer{Tracer: p.tracer}
	p.store = storefake.New()
	p.stopped = make(chan usecase.StopResult, 4)
	p.tracing, err = usecase.NewTracing(usecase.TracingConfig{
		Recorder:     newRecorder(t, usecase.RecorderConfig{Tracer: p.ending, Probes: probefake.New(append(slices.Clone(kcmProbes), pausedEtcdProbe)...), Rules: builtinRules(t), Store: p.store}),
		Targets:      targets,
		QuietPeriod:  quiet,
		MaxDuration:  limit,
		RestartGrace: grace,
		Pauses:       p.breakpoints,
		OnStop:       func(r usecase.StopResult) { p.stopped <- r },
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// slowAttach は、component にアタッチするのを release が閉じるまで待たせるデバッガ。待ち始めたら waiting を閉じる。
type slowAttach struct {
	*debuggerfake.Debugger
	component        domain.ComponentName
	waiting, release chan struct{}
}

func (d slowAttach) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	if p.Component == d.component {
		close(d.waiting)
		<-d.release
	}
	return d.Debugger.Attach(ctx, p)
}

// ほかのコンポーネントにデバッガをアタッチしているあいだに止まっても、アタッチが終わるのを待たずに、止まっている時間を数え始める。
func TestPausesDoNotWaitForAnotherAttach(t *testing.T) {
	d := slowAttach{Debugger: debuggerfake.New(kcmProcess, pausedEtcd), component: etcd, waiting: make(chan struct{}), release: make(chan struct{})}
	b, err := usecase.NewBreakpoints(usecase.BreakpointsConfig{
		Debugger: d, Events: publisherfake.New(),
		Targets: &swappableTargets{targets: []usecase.Target{{Process: kcmProcess}, {Process: pausedEtcd}}},
		OnError: func(err error) { t.Errorf("breakpoints reported %v", err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close(context.Background()) })
	if _, err := b.Set(t.Context(), kcm, bpLocation); err != nil {
		t.Fatal(err)
	}
	attached := make(chan error, 1)
	go func() {
		_, err := b.Set(context.WithoutCancel(t.Context()), etcd, bpLocation)
		attached <- err
	}()
	<-d.waiting
	d.Hit(kcmProcess, debuggerfake.Call{Goroutine: 1, Stack: []domain.Frame{bpFrame}})
	paused := false
	for deadline := time.Now().Add(2 * time.Second); !paused && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		paused = b.Pauses().Paused()
	}
	close(d.release)
	if err := <-attached; err != nil {
		t.Fatal(err)
	}
	if !paused {
		t.Fatal("not paused while another component is being attached, want paused")
	}
	waitStop(t, b, kcm)
	if err := b.Continue(t.Context(), kcm); err != nil {
		t.Fatal(err)
	}
	if b.Pauses().Paused() {
		t.Error("still paused after Continue")
	}
}

// pause は、process がブレークポイントで止まり、止まったことが伝わるまで待つ。
func (p pausedRecording) pause(t *testing.T, process domain.Process) {
	t.Helper()
	p.debugger.Hit(process, debuggerfake.Call{Goroutine: 1, Stack: []domain.Frame{bpFrame}})
	waitStop(t, p.breakpoints, process.Component)
}

// waitStop は、component が止まったことが b に伝わるまで待つ。
func waitStop(t *testing.T, b *usecase.Breakpoints, component domain.ComponentName) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if slices.ContainsFunc(b.Stops(), func(s usecase.BreakpointStop) bool { return s.Component == component }) {
			return
		}
	}
	t.Fatalf("%s did not stop", component)
}

func (p pausedRecording) resume(t *testing.T, process domain.Process) {
	t.Helper()
	if err := p.breakpoints.Continue(t.Context(), process.Component); err != nil {
		t.Fatal(err)
	}
}

// restart は、終わった kube-controller-manager を起動し直したことを伝える。
func (p pausedRecording) restart(t *testing.T) {
	t.Helper()
	target := usecase.Target{Process: pausedRestarted, Source: deploymentHeader.Source}
	mark := domain.RestartMark{Component: kcm, At: deploymentHeader.StartedAt.Add(time.Second), Reason: domain.RestartLeaderLost}
	if err := p.tracing.Restarted(testContext(t), target, mark); err != nil {
		t.Fatal(err)
	}
}

func (p pausedRecording) start(t *testing.T) {
	t.Helper()
	if _, err := p.tracing.Start(testContext(t), deploymentHeader); err != nil {
		t.Fatal(err)
	}
}

// stillRecording は、d のあいだ記録が終わらないことを確かめる。
func (p pausedRecording) stillRecording(t *testing.T, d time.Duration, what string) {
	t.Helper()
	select {
	case r := <-p.stopped:
		t.Fatalf("%s: the recording ended (%s), want it to go on", what, r.Reason)
	case <-time.After(d):
	}
}

// 止めているあいだは静かな時間を数えない。続きを実行したら、静かな時間を初めから測るので、続きの処理も同じトレースに入る。
// そのあとは、いつもと同じく途切れたら終わる（Issue #962）。
func TestRecordingGoesOnWhilePaused(t *testing.T) {
	const quiet = 200 * time.Millisecond
	p := newPausedRecording(t, quiet, time.Hour, time.Hour)
	p.start(t)
	p.tracer.Run(kcmProcess, workqueueAdd("default/web"))
	p.pause(t, kcmProcess)
	p.stillRecording(t, 2*quiet, "while paused")
	p.resume(t, kcmProcess)
	p.stillRecording(t, quiet/2, "right after resuming")
	p.tracer.Run(kcmProcess, syncDeployment("default/web"))
	if r := p.waitStopped(t); r.Reason != usecase.StopQuiet || r.Err != nil || len(r.Trace.Steps) != 2 {
		t.Errorf("ended = %s (%v) with %d steps, want quiet with the 2 steps before and after the pause", r.Reason, r.Err, len(r.Trace.Steps))
	}
}

// 止めているあいだは上限の時間も数えない。続きを実行したら、残りの時間で終わる。
func TestPausedTimeDoesNotCountTowardTheLimit(t *testing.T) {
	const limit = 200 * time.Millisecond
	p := newPausedRecording(t, time.Hour, limit, time.Hour)
	p.start(t)
	p.pause(t, kcmProcess)
	p.stillRecording(t, 2*limit, "while paused")
	p.resume(t, kcmProcess)
	if r := p.waitStopped(t); r.Reason != usecase.StopMaxDuration {
		t.Errorf("ended = %s, want max-duration", r.Reason)
	}
}

// 2つのコンポーネントが重なって止まっていれば、どちらも動き出すまで記録を続ける。
func TestRecordingGoesOnUntilEveryComponentResumes(t *testing.T) {
	const quiet = 100 * time.Millisecond
	p := newPausedRecording(t, quiet, time.Hour, time.Hour)
	p.start(t)
	p.tracer.Run(kcmProcess, workqueueAdd("default/web"))
	p.pause(t, kcmProcess)
	p.pause(t, pausedEtcd)
	p.resume(t, kcmProcess)
	p.stillRecording(t, 3*quiet, "while etcd is paused")
	p.resume(t, pausedEtcd)
	if r := p.waitStopped(t); r.Reason != usecase.StopQuiet {
		t.Errorf("ended = %s, want quiet", r.Reason)
	}
}

// 止めたまま放置すると、記録は自動では終わらない。本人が終えれば、止まったままでも終わる。
func TestPausedRecordingCanBeStoppedByHand(t *testing.T) {
	const quiet = 50 * time.Millisecond
	p := newPausedRecording(t, quiet, 2*quiet, time.Hour)
	p.pause(t, kcmProcess) // 止まったあとで記録を始めても同じ。
	p.start(t)
	p.tracer.Run(kcmProcess, workqueueAdd("default/web"))
	p.stillRecording(t, 6*quiet, "while paused")
	if last, ok := p.tracing.LastEnded(); ok {
		t.Errorf("LastEnded while recording = %+v, want none", last)
	}
	if _, err := p.tracing.Stop(testContext(t)); err != nil {
		t.Fatal(err)
	}
	r := p.waitStopped(t)
	if r.Reason != usecase.StopRequested || len(r.Trace.Steps) != 1 {
		t.Errorf("ended = %s with %d steps, want requested with 1 step", r.Reason, len(r.Trace.Steps))
	}
	if last, ok := p.tracing.LastEnded(); !ok || last.ID != r.ID || last.Reason != usecase.StopRequested || last.At.IsZero() || last.Err != nil {
		t.Errorf("LastEnded = %+v (%t), want %s with the reason requested", last, ok, r.ID)
	}
}

// 止めているあいだに、記録しているプロセスが落ちて起動し直しても、続きを実行するまで記録を続け、起動し直したプロセスの処理も入る
// （etcd を止めたので kube-controller-manager がリーダーを失ったとき）。
func TestRecordingGoesOnWhenAComponentRestartsWhilePaused(t *testing.T) {
	const quiet = 100 * time.Millisecond
	p := newPausedRecording(t, quiet, time.Hour, quiet)
	p.start(t)
	p.tracer.Run(kcmProcess, workqueueAdd("default/web"))
	p.pause(t, pausedEtcd)
	p.ending.endFirst(testContext(t))
	p.stillRecording(t, 3*quiet, "while etcd is paused and the traced process is gone")

	p.restart(t)
	p.resume(t, pausedEtcd)
	p.tracer.Run(pausedRestarted, syncDeployment("default/web"))
	if r := p.waitStopped(t); r.Reason != usecase.StopQuiet || len(r.Trace.Steps) != 2 {
		t.Errorf("ended = %s with %d steps, want quiet with the 2 steps before and after the restart", r.Reason, len(r.Trace.Steps))
	}
}

// 続きを実行したあとで、止めているあいだにリーダーを失ったプロセスが落ちたときは、静かな時間が過ぎても起動し直しを待ち、
// 起動し直したプロセスの処理も入る。
func TestRecordingWaitsForARestartAfterResuming(t *testing.T) {
	const quiet = 100 * time.Millisecond
	p := newPausedRecording(t, quiet, time.Hour, time.Hour)
	p.start(t)
	p.tracer.Run(kcmProcess, workqueueAdd("default/web"))
	p.pause(t, pausedEtcd)
	p.resume(t, pausedEtcd)
	p.ending.endFirst(testContext(t))
	p.stillRecording(t, 3*quiet, "while kube-controller-manager restarts")
	p.restart(t)
	p.tracer.Run(pausedRestarted, syncDeployment("default/web"))
	if r := p.waitStopped(t); r.Reason != usecase.StopQuiet || len(r.Trace.Steps) != 2 {
		t.Errorf("ended = %s with %d steps, want quiet with the 2 steps before and after the restart", r.Reason, len(r.Trace.Steps))
	}
}

// 一度も止めていない記録は、コンポーネントが1つ落ちても、いつもと同じ静かな時間で終わる。
func TestRecordingWithoutAPauseDoesNotWaitForARestart(t *testing.T) {
	p := newPausedRecording(t, 100*time.Millisecond, time.Hour, time.Hour)
	p.start(t)
	p.tracer.Run(kcmProcess, workqueueAdd("default/web"))
	p.ending.endFirst(testContext(t))
	if r := p.waitStopped(t); r.Reason != usecase.StopQuiet {
		t.Errorf("ended = %s, want quiet", r.Reason)
	}
}
