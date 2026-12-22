package agent_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

func TestNewRejectsInvalidConfig(t *testing.T) {
	rt := runtimefake.New(runtimefake.Component{Name: "etcd"})
	for name, cfg := range map[string]agent.Config{
		"no runtime":   {Components: []domain.ComponentName{"etcd"}},
		"empty name":   {Components: []domain.ComponentName{""}, Runtime: rt},
		"listed twice": {Components: []domain.ComponentName{"etcd", "etcd"}, Runtime: rt},
	} {
		if _, err := agent.New(cfg); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: %v, want ErrInvalidArgument", name, err)
		}
	}
}

// コンポーネントを置かない Box（バックエンドの Box）のエージェントは、実装なしで作れ、どのコンポーネントも操作せず、
// 状態の流れは ctx が終わるまで何も流さない。
func TestAgentWithoutComponents(t *testing.T) {
	a, err := agent.New(agent.Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := a.Start(t.Context(), "etcd"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Start = %v, want ErrNotFound", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	states, err := a.States(ctx)
	if err != nil {
		t.Fatalf("States: %v", err)
	}
	select {
	case c, ok := <-states:
		t.Fatalf("States sent %v, %v before the context ended", c, ok)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case _, ok := <-states:
		if ok {
			t.Error("States sent a change after the context ended")
		}
	case <-time.After(5 * time.Second):
		t.Error("States did not close after the context ended")
	}
	if err := a.Close(t.Context()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// Box に置いていないコンポーネントは、Runtime が知っていても操作しない。
func TestOnlyComponentsInTheBox(t *testing.T) {
	rt := runtimefake.New(runtimefake.Component{Name: "etcd"}, runtimefake.Component{Name: "kube-scheduler"})
	a, err := agent.New(agent.Config{Components: []domain.ComponentName{"etcd"}, Runtime: rt})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	const other = domain.ComponentName("kube-scheduler")
	plan := domain.BuildPlan{Command: domain.Command{Args: []string{"true"}, Dir: "/"}, Binary: "/bin/x"}
	calls := map[string]error{
		"Build":     a.Build(ctx, other, plan, domain.Settings{}),
		"Stop":      a.Stop(ctx, other),
		"ResetData": a.ResetData(ctx, other),
	}
	_, calls["LastBuild"] = a.LastBuild(ctx, other)
	_, calls["Start"] = a.Start(ctx, other)
	_, calls["StartHeld"] = a.StartHeld(ctx, other)
	calls["Release"] = a.Release(ctx, other)
	_, calls["Restart"] = a.Restart(ctx, other)
	_, calls["State"] = a.State(ctx, other)
	_, calls["LoadedSettings"] = a.LoadedSettings(ctx, other)
	_, calls["Logs"] = a.Logs(ctx, other, domain.LogRun)
	for name, err := range calls {
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s(%s): %v, want ErrNotFound", name, other, err)
		}
	}

	// States は Box のコンポーネントの変化だけを流す。偽の実装は Build で変化を流す。
	statesCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	states, err := a.States(statesCtx)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Build(ctx, other, plan, domain.Settings{}); err != nil {
		t.Fatal(err)
	}
	if err := a.Build(ctx, "etcd", plan, domain.Settings{}); err != nil {
		t.Fatal(err)
	}
	select {
	case c := <-states:
		if c.Component != "etcd" {
			t.Fatalf("States passed a change of %s, which is not in the box", c.Component)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no state change for etcd")
	}
	cancel()
	for range states {
	}
}

func TestAttachOnlyToProcessesTheAgentStarted(t *testing.T) {
	tracer := tracerfake.New(agenttest.Process, domain.Process{Component: agenttest.Component, PID: 1})
	debugger := debuggerfake.New(agenttest.Process, domain.Process{Component: agenttest.Component, PID: 1})
	a, p := agenttest.Start(t, tracer, debugger)
	ctx := t.Context()

	// Tracer と Debugger が取り付けられても、エージェントが起動していないプロセス（PID 1 のエージェント自身など）は断る。
	self := domain.Process{Component: agenttest.Component, PID: 1}
	if _, err := a.AttachTrace(ctx, self); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("AttachTrace to PID 1: %v, want ErrNotFound", err)
	}
	if _, err := a.AttachDebug(ctx, self); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("AttachDebug to PID 1: %v, want ErrNotFound", err)
	}

	id, err := a.AttachTrace(ctx, p)
	if err != nil {
		t.Fatalf("AttachTrace to the started process: %v", err)
	}
	if err := a.DetachTrace(ctx, id); err != nil {
		t.Fatal(err)
	}

	// 止めたプロセスにも取り付けない。
	if err := a.Stop(ctx, agenttest.Component); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AttachTrace(ctx, p); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("AttachTrace after Stop: %v, want ErrNotFound", err)
	}
}

func TestUnknownAndDetachedIDs(t *testing.T) {
	tracer := tracerfake.New(agenttest.Process)
	debugger := debuggerfake.New(agenttest.Process)
	a, p := agenttest.Start(t, tracer, debugger)
	ctx := t.Context()

	tid, err := a.AttachTrace(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	did, err := a.AttachDebug(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.DetachTrace(ctx, tid); err != nil {
		t.Fatal(err)
	}
	if err := a.DetachDebug(ctx, did); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tid agent.TraceID
		did agent.DebugID
	}{{"unknown", "unknown"}, {tid, did}} {
		errs := map[string]error{
			"DetachTrace":     a.DetachTrace(ctx, tc.tid),
			"ClearBreakpoint": a.ClearBreakpoint(ctx, tc.did, "1"),
			"Continue":        a.Continue(ctx, tc.did),
			"DetachDebug":     a.DetachDebug(ctx, tc.did),
		}
		_, errs["SetProbes"] = a.SetProbes(ctx, tc.tid, nil)
		_, errs["TraceEvents"] = a.TraceEvents(ctx, tc.tid)
		_, errs["SetBreakpoint"] = a.SetBreakpoint(ctx, tc.did, domain.Location{Function: "main.f"})
		_, _, errs["Stack"] = a.Stack(ctx, tc.did, 1, 0)
		_, errs["LoadValue"] = a.LoadValue(ctx, tc.did, "ref")
		_, errs["Stopped"] = a.Stopped(ctx, tc.did)
		for name, err := range errs {
			if !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("%s(%q): %v, want ErrNotFound", name, tc.tid, err)
			}
		}
	}
}

func TestNoTracerOrDebuggerInTheBox(t *testing.T) {
	a, p := agenttest.Start(t, nil, nil)
	if _, err := a.AttachTrace(t.Context(), p); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("AttachTrace without a tracer: %v, want ErrNotReady", err)
	}
	if _, err := a.AttachDebug(t.Context(), p); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("AttachDebug without a debugger: %v, want ErrNotReady", err)
	}
}

func TestCloseDetachesEverything(t *testing.T) {
	a, p := agenttest.Start(t, tracerfake.New(agenttest.Process), debuggerfake.New(agenttest.Process))
	ctx := t.Context()
	tid, err := a.AttachTrace(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	did, err := a.AttachDebug(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	events, _ := a.TraceEvents(ctx, tid)
	stopped, _ := a.Stopped(ctx, did)
	if err := a.Close(ctx); err != nil {
		t.Fatal(err)
	}
	for range events {
	}
	for range stopped {
	}
	if _, err := a.TraceEvents(ctx, tid); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("TraceEvents after Close: %v, want ErrNotFound", err)
	}
}

// recordingTracer は、Attach に渡されたプロセスを覚える。
type recordingTracer struct {
	*tracerfake.Tracer
	got domain.Process
}

func (r *recordingTracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	r.got = p
	return r.Tracer.Attach(ctx, p)
}

// recordingDebugger は、Attach に渡されたプロセスを覚える。
type recordingDebugger struct {
	*debuggerfake.Debugger
	got domain.Process
}

func (r *recordingDebugger) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	r.got = p
	return r.Debugger.Attach(ctx, p)
}

func TestAttachUsesTheBinaryTheAgentStarted(t *testing.T) {
	tracer := &recordingTracer{Tracer: tracerfake.New(agenttest.Process)}
	debugger := &recordingDebugger{Debugger: debuggerfake.New(agenttest.Process)}
	a, p := agenttest.Start(t, tracer, debugger)
	if p.BinaryPath == "" {
		t.Fatal("started process has no BinaryPath")
	}

	// 呼び出し側が別のファイルを指しても、エージェントが起動したときのファイルに取り付ける。
	other := p
	other.BinaryPath = "/etc/passwd"
	if _, err := a.AttachTrace(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	if tracer.got.BinaryPath != p.BinaryPath {
		t.Errorf("Tracer got BinaryPath %q, want %q", tracer.got.BinaryPath, p.BinaryPath)
	}
	if _, err := a.AttachDebug(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	if debugger.got.BinaryPath != p.BinaryPath {
		t.Errorf("Debugger got BinaryPath %q, want %q", debugger.got.BinaryPath, p.BinaryPath)
	}
}

// exitingRuntime は、exited にすると、コンポーネントが自分で終わったように状態を failed で返す。
type exitingRuntime struct {
	*runtimefake.Runtime
	exited atomic.Bool
}

func (r *exitingRuntime) State(ctx context.Context, name domain.ComponentName) (domain.ComponentState, error) {
	if r.exited.Load() {
		return domain.StateFailed, nil
	}
	return r.Runtime.State(ctx, name)
}

func TestAttachRefusesAProcessThatExited(t *testing.T) {
	runtime := &exitingRuntime{Runtime: runtimefake.New(runtimefake.Component{Name: agenttest.Component})}
	// 偽の起動の実装は、起動し直したプロセスに次の PID を付ける。
	next := domain.Process{Component: agenttest.Component, PID: agenttest.Process.PID + 1}
	tracer := tracerfake.New(agenttest.Process, next)
	debugger := debuggerfake.New(agenttest.Process, next)
	a, p := agenttest.StartWith(t, runtime, tracer, debugger)
	ctx := t.Context()

	runtime.exited.Store(true)
	if _, err := a.AttachTrace(ctx, p); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("AttachTrace to an exited process: %v, want ErrNotFound", err)
	}
	// 一度断ったら、動いているように見えても（PID が使い回されても）取り付けない。
	runtime.exited.Store(false)
	if _, err := a.AttachDebug(ctx, p); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("AttachDebug after the process exited: %v, want ErrNotFound", err)
	}
	// 起動し直したプロセスには取り付ける。
	p2, err := a.Restart(ctx, agenttest.Component)
	if err != nil {
		t.Fatal(err)
	}
	if p2.PID != next.PID {
		t.Fatalf("restarted PID %d, want %d", p2.PID, next.PID)
	}
	if _, err := a.AttachTrace(ctx, p2); err != nil {
		t.Errorf("AttachTrace to the restarted process: %v", err)
	}
}
