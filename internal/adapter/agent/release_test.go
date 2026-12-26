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
