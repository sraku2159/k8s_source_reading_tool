package agent_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// callLog は、止める、再開する、デバッガを付けるの呼ばれた順を覚える。
type callLog struct {
	mu    sync.Mutex
	calls []string
}

func (l *callLog) add(c string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, c)
}

func (l *callLog) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := l.calls
	l.calls = nil
	return c
}

// pausableCaptures は、止めたり再開したりを覚えるだけの agent.PausableCaptures。一覧などの操作は使わない。
type pausableCaptures struct {
	port.Captures
	log      *callLog
	pauseErr error
}

func (c *pausableCaptures) Capture(context.Context, domain.Process) (port.CaptureSession, error) {
	c.log.add("capture")
	return c.newSession(), nil
}

func (c *pausableCaptures) CapturePaused(context.Context, domain.Process) (port.CaptureSession, error) {
	c.log.add("capture paused")
	return c.newSession(), nil
}

func (c *pausableCaptures) newSession() *pausableSession {
	return &pausableSession{c: c, events: make(chan domain.CaptureEvent)}
}

type pausableSession struct {
	c      *pausableCaptures
	events chan domain.CaptureEvent
	once   sync.Once
}

func (s *pausableSession) SetPlan(context.Context, domain.CapturePlan) error { return nil }
func (s *pausableSession) Events() <-chan domain.CaptureEvent                { return s.events }
func (s *pausableSession) Close(context.Context) error {
	s.once.Do(func() { close(s.events) })
	return nil
}

func (s *pausableSession) Pause(context.Context) error {
	if s.c.pauseErr != nil {
		return s.c.pauseErr
	}
	s.c.log.add("pause")
	return nil
}

func (s *pausableSession) Resume(context.Context) error {
	s.c.log.add("resume")
	return nil
}

var _ agent.PausableCaptures = (*pausableCaptures)(nil)

// loggingDebugger は、Attach を覚え、attachErr があればそれを返す。
type loggingDebugger struct {
	*debuggerfake.Debugger
	log       *callLog
	attachErr error
}

func (d *loggingDebugger) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	d.log.add("attach")
	if d.attachErr != nil {
		return nil, d.attachErr
	}
	s, err := d.Debugger.Attach(ctx, p)
	if err != nil {
		return nil, err
	}
	return loggingSession{DebugSession: s, log: d.log}, nil
}

// loggingSession は、デバッガに止めさせる、戻すを覚える agent.DumpHolder。
type loggingSession struct {
	port.DebugSession
	log *callLog
}

func (s loggingSession) HoldForDump(context.Context) (func(context.Context, string) error, func(), error) {
	s.log.add("hold")
	return func(context.Context, string) error { return nil }, func() { s.log.add("release") }, nil
}

func startPausable(t *testing.T, caps *pausableCaptures, debugger *loggingDebugger) (*agent.Agent, domain.Process) {
	t.Helper()
	return agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}), agent.Config{Captures: caps, Debugger: debugger})
}

// loggingDumper は、止める、動かすを覚え、freezeErr があれば止めるときにそれを返す。
type loggingDumper struct {
	agent.Dumper
	log       *callLog
	freezeErr error
}

func (d *loggingDumper) Freeze(ctx context.Context, pids []int) error {
	d.log.add("freeze")
	if d.freezeErr != nil {
		return d.freezeErr
	}
	return d.Dumper.Freeze(ctx, pids)
}

func (d *loggingDumper) Thaw(ctx context.Context, pids []int) error {
	d.log.add("thaw")
	return d.Dumper.Thaw(ctx, pids)
}

func startPausableWithSnapshots(t *testing.T, log *callLog, freezeErr error) (*agent.Agent, domain.Process) {
	t.Helper()
	cfg := agent.Config{
		Captures:  &pausableCaptures{log: log},
		Debugger:  &loggingDebugger{Debugger: debuggerfake.New(agenttest.Process), log: log},
		Snapshots: agent.SnapshotConfig{Dir: t.TempDir(), Dumper: &loggingDumper{Dumper: newFakeDumper(), log: log, freezeErr: freezeErr}},
	}
	return agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}), cfg)
}

func expectPauseCalls(t *testing.T, log *callLog, want ...string) {
	t.Helper()
	if got := log.take(); !slices.Equal(got, want) {
		t.Errorf("calls: got %q, want %q", got, want)
	}
}

// デバッガを付ける前に同じプロセスのスナップショットを取る仕組みを止め、外したら再開する。
func TestAttachDebugPausesCaptures(t *testing.T) {
	log := &callLog{}
	a, p := startPausable(t, &pausableCaptures{log: log}, &loggingDebugger{Debugger: debuggerfake.New(agenttest.Process), log: log})
	ctx := t.Context()
	if _, err := a.AttachCapture(ctx, p); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "capture")
	id, err := a.AttachDebug(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "pause", "attach")
	if err := a.DetachDebug(ctx, id); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "resume")
}

// デバッガを付けているプロセスには、止めた状態でアタッチし、デバッガを外したら再開する。
func TestAttachCaptureWhileDebugging(t *testing.T) {
	log := &callLog{}
	a, p := startPausable(t, &pausableCaptures{log: log}, &loggingDebugger{Debugger: debuggerfake.New(agenttest.Process), log: log})
	ctx := t.Context()
	id, err := a.AttachDebug(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "attach")
	if _, err := a.AttachCapture(ctx, p); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "capture paused")
	if err := a.DetachDebug(ctx, id); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "resume")
}

// デバッガを付けられなければ、止めたものを再開する。
func TestAttachDebugFailureResumesCaptures(t *testing.T) {
	log := &callLog{}
	attachErr := errors.New("attach failed")
	a, p := startPausable(t, &pausableCaptures{log: log}, &loggingDebugger{Debugger: debuggerfake.New(agenttest.Process), log: log, attachErr: attachErr})
	ctx := t.Context()
	if _, err := a.AttachCapture(ctx, p); err != nil {
		t.Fatal(err)
	}
	log.take()
	if _, err := a.AttachDebug(ctx, p); !errors.Is(err, attachErr) {
		t.Fatalf("AttachDebug: got %v, want %v", err, attachErr)
	}
	expectPauseCalls(t, log, "pause", "attach", "resume")
}

// 止められなければ、デバッガを付けずにエラーを返す。
func TestAttachDebugFailsWhenCapturesCannotPause(t *testing.T) {
	log := &callLog{}
	pauseErr := errors.New("pause failed")
	a, p := startPausable(t, &pausableCaptures{log: log, pauseErr: pauseErr}, &loggingDebugger{Debugger: debuggerfake.New(agenttest.Process), log: log})
	ctx := t.Context()
	if _, err := a.AttachCapture(ctx, p); err != nil {
		t.Fatal(err)
	}
	log.take()
	if _, err := a.AttachDebug(ctx, p); !errors.Is(err, pauseErr) {
		t.Fatalf("AttachDebug: got %v, want %v", err, pauseErr)
	}
	expectPauseCalls(t, log)
}

// スナップショットのために止める前に（gcore も ptrace を付ける）同じプロセスのアタッチを止め、動かしたら再開する。
func TestFreezeForSnapshotPausesCaptures(t *testing.T) {
	log := &callLog{}
	a, p := startPausableWithSnapshots(t, log, nil)
	ctx := t.Context()
	if _, err := a.AttachCapture(ctx, p); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "capture")
	if err := a.FreezeForSnapshot(ctx, []domain.Process{p}); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "pause", "freeze")
	if err := a.ThawAfterSnapshot(ctx); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "thaw", "resume")
}

// 止めているプロセスには止めた状態でアタッチし、動かしたら再開する。
func TestAttachCaptureWhileFrozen(t *testing.T) {
	log := &callLog{}
	a, p := startPausableWithSnapshots(t, log, nil)
	ctx := t.Context()
	if err := a.FreezeForSnapshot(ctx, []domain.Process{p}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AttachCapture(ctx, p); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "freeze", "capture paused")
	if err := a.ThawAfterSnapshot(ctx); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "thaw", "resume")
}

// デバッガを付けたまま動かしても再開せず、デバッガを外したら再開する。止めているあいだにデバッガを外しても再開しない。
func TestResumeWaitsForDebuggerAndSnapshot(t *testing.T) {
	log := &callLog{}
	a, p := startPausableWithSnapshots(t, log, nil)
	ctx := t.Context()
	if _, err := a.AttachCapture(ctx, p); err != nil {
		t.Fatal(err)
	}
	id, err := a.AttachDebug(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.FreezeForSnapshot(ctx, []domain.Process{p}); err != nil {
		t.Fatal(err)
	}
	log.take()
	if err := a.ThawAfterSnapshot(ctx); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "release")
	if err := a.FreezeForSnapshot(ctx, []domain.Process{p}); err != nil {
		t.Fatal(err)
	}
	if err := a.DetachDebug(ctx, id); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "pause", "hold")
	if err := a.ThawAfterSnapshot(ctx); err != nil {
		t.Fatal(err)
	}
	expectPauseCalls(t, log, "release", "resume")
}

// 止められなければ、アタッチを再開する。
func TestFreezeFailureResumesCaptures(t *testing.T) {
	log := &callLog{}
	freezeErr := errors.New("freeze failed")
	a, p := startPausableWithSnapshots(t, log, freezeErr)
	ctx := t.Context()
	if _, err := a.AttachCapture(ctx, p); err != nil {
		t.Fatal(err)
	}
	log.take()
	if err := a.FreezeForSnapshot(ctx, []domain.Process{p}); !errors.Is(err, freezeErr) {
		t.Fatalf("FreezeForSnapshot: got %v, want %v", err, freezeErr)
	}
	expectPauseCalls(t, log, "pause", "freeze", "thaw", "resume")
}
