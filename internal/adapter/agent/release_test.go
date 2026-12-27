package agent_test

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forkcapture"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	netfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// silentDebugger は、外そうとしても答えない Delve の代わり。Detach は ctx が終わるまで戻らない。
type silentDebugger struct{ *debuggerfake.Debugger }

func (d silentDebugger) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	s, err := d.Debugger.Attach(ctx, p)
	return silentSession{s}, err
}

type silentSession struct{ port.DebugSession }

func (s silentSession) Detach(ctx context.Context) error {
	<-ctx.Done()
	return errors.Join(ctx.Err(), s.DebugSession.Detach(ctx))
}

// デバッガが答えなくても、外すのを決まった時間で打ち切り、止める操作を終える。呼び出し側は期限を付けないので、待ち続けると、
// クラスタの停止も起動も終わらない。
func TestSilentDebuggerDoesNotBlock(t *testing.T) {
	for name, op := range map[string]func(context.Context, *agent.Agent, agent.DebugID) error{
		"Stop": func(ctx context.Context, a *agent.Agent, _ agent.DebugID) error {
			return a.Stop(ctx, agenttest.Component)
		},
		"Restart": func(ctx context.Context, a *agent.Agent, _ agent.DebugID) error {
			_, err := a.Restart(ctx, agenttest.Component)
			return err
		},
		"DetachDebug": func(ctx context.Context, a *agent.Agent, id agent.DebugID) error {
			if err := a.DetachDebug(ctx, id); !errors.Is(err, context.DeadlineExceeded) {
				return errors.Join(errors.New("want context.DeadlineExceeded"), err)
			}
			return nil
		},
		"ReleaseAttachments": func(ctx context.Context, a *agent.Agent, _ agent.DebugID) error {
			if err := a.ReleaseAttachments(ctx); !errors.Is(err, context.DeadlineExceeded) {
				return errors.Join(errors.New("want context.DeadlineExceeded"), err)
			}
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				components := runtimefake.New(runtimefake.Component{Name: agenttest.Component})
				a, p := agenttest.StartWith(t, components, tracerfake.New(agenttest.Process), silentDebugger{debuggerfake.New(agenttest.Process)})
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				id, err := a.AttachDebug(ctx, p)
				if err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() { done <- op(ctx, a, id) }()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(time.Minute):
					t.Errorf("%s did not end within a minute", name)
					cancel()
					<-done
				}
			})
		})
	}
}

// slowDebugger は、アタッチを始めると attaching を閉じ、proceed が閉じるまで終えない。
type slowDebugger struct {
	*debuggerfake.Debugger
	attaching chan struct{}
	proceed   chan struct{}
}

func (d slowDebugger) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	close(d.attaching)
	<-d.proceed
	return d.Debugger.Attach(ctx, p)
}

// waitingForLock は、この package の関数 fn が鍵を待っているかを返す。
func waitingForLock(fn string) bool {
	buf := make([]byte, 1<<20)
	for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if strings.Contains(g, "sync.Mutex.Lock") && strings.Contains(g, "agent.(*Agent)."+fn+"(") {
			return true
		}
	}
	return false
}

// 前のバックエンドが残したものを外す操作が、頼んだ側が待つのをやめたあとに進んでも、そのあとで付けたものは外さない。
func TestLateReleaseKeepsNewAttachments(t *testing.T) {
	debugger := slowDebugger{Debugger: debuggerfake.New(agenttest.Process), attaching: make(chan struct{}), proceed: make(chan struct{})}
	a, p := agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}), agent.Config{
		Tracer: tracerfake.New(agenttest.Process), Debugger: debugger, Net: netfake.New(agenttest.Component),
	})
	ctx := t.Context()
	attach := func() (agent.TraceID, agent.NetID) {
		t.Helper()
		tid, err := a.AttachTrace(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		nid, err := a.AttachNet(ctx, agenttest.Component)
		if err != nil {
			t.Fatal(err)
		}
		return tid, nid
	}
	oldTrace, oldNet := attach()
	// アタッチの途中のデバッガが、外す操作を待たせる。
	go func() { _, _ = a.AttachDebug(ctx, p) }()
	<-debugger.attaching
	waiting, leave := context.WithCancel(ctx)
	released := make(chan struct{})
	go func() {
		defer close(released)
		_ = a.ReleaseAttachments(waiting)
	}()
	for deadline := time.Now().Add(10 * time.Second); !waitingForLock("ReleaseAttachments"); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("ReleaseAttachments did not wait for the debugger that is being attached")
		}
	}

	// バックエンドは待つのをやめて、新しく付ける。
	leave()
	newTrace, newNet := attach()
	close(debugger.proceed)
	<-released

	if err := errors.Join(a.DetachTrace(ctx, newTrace), a.DetachNet(ctx, newNet)); err != nil {
		t.Errorf("the attachments made after the caller left are gone: %v", err)
	}
	if err := a.DetachTrace(ctx, oldTrace); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("detach the old trace = %v, want ErrNotFound", err)
	}
	if err := a.DetachNet(ctx, oldNet); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("detach the old net = %v, want ErrNotFound", err)
	}
}

// noForks は、デバッガが付いているあいだ使われない、ヘルパーとコアダンプの実装。
type noForks struct{}

func (noForks) Fork(context.Context, domain.Process) (forkcapture.ForkSession, error) {
	return nil, errors.New("must not fork")
}

func (noForks) Dump(context.Context, int, string) error { return errors.New("must not dump") }

func (noForks) OpenDump(context.Context, string, string) (port.SnapshotView, error) {
	return nil, errors.New("must not open")
}

// queues は、読まれるのを待っている通知の待ち行列（internal/queue）の数。
func queues() int {
	buf := make([]byte, 1<<20)
	return strings.Count(string(buf[:runtime.Stack(buf, true)]), "created by github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/internal/queue.New[")
}

// 前のバックエンドが読まずにいなくなった関数の入口のスナップショットの通知は、アタッチを外すときに捨てる。捨てないと、バックエンドが
// 強制終了するたびに、通知と goroutine が残る。
func TestReleaseDiscardsUnreadCaptureEvents(t *testing.T) {
	captures, err := forkcapture.New(forkcapture.Config{Dir: t.TempDir(), Forker: noForks{}, Dumper: noForks{}, Opener: noForks{}})
	if err != nil {
		t.Fatal(err)
	}
	components := runtimefake.New(runtimefake.Component{Name: agenttest.Component})
	a, p := agenttest.StartWithConfig(t, components, agent.Config{Debugger: debuggerfake.New(agenttest.Process), Captures: captures})
	before := queues()
	const backends = 5
	for range backends {
		if _, err := a.AttachDebug(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		// デバッガが付いているので、止めていることを知らせる通知が、読まれないまま溜まる。
		if _, err := a.AttachCapture(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		if n := queues(); n <= before {
			t.Fatalf("%d queues while captures are attached, want more than %d", n, before)
		}
		if err := a.ReleaseAttachments(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	n := queues()
	for deadline := time.Now().Add(5 * time.Second); n > before && time.Now().Before(deadline); n = queues() {
		time.Sleep(time.Millisecond)
	}
	if n > before {
		t.Errorf("%d queues of unread events are left after %d backends, want %d", n, backends, before)
	}
}
