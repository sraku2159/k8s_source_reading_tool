package agent_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// ptraced は、ptrace と同じく、1つのプロセスに1つしか付かないデバッガ（Box の中の側）。onSet は、ブレークポイントを置く前に呼ぶ。
type ptraced struct {
	port.Debugger
	attached atomic.Int32
	onSet    func(context.Context) error
}

type ptracedSession struct {
	port.DebugSession
	d *ptraced
}

func (d *ptraced) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	if !d.attached.CompareAndSwap(0, 1) {
		return nil, errors.New("could not attach: operation not permitted")
	}
	s, err := d.Debugger.Attach(ctx, p)
	return &ptracedSession{DebugSession: s, d: d}, err
}

func (s *ptracedSession) SetBreakpoint(ctx context.Context, loc domain.Location) (domain.Breakpoint, error) {
	if f := s.d.onSet; f != nil {
		if err := f(ctx); err != nil {
			return domain.Breakpoint{}, err
		}
	}
	return s.DebugSession.SetBreakpoint(ctx, loc)
}

func (s *ptracedSession) Detach(ctx context.Context) error {
	s.d.attached.Store(0)
	return s.DebugSession.Detach(ctx)
}

// leavingBox は、バックエンドから見たエージェント。unreachable の回数だけ、デタッチの要求がエージェントに届かない。onCleared は、
// ブレークポイントを外した答えが届いたあとに呼ぶ。
type leavingBox struct {
	boxagent.API
	unreachable atomic.Int32
	onCleared   func()
}

func (b *leavingBox) ClearBreakpoint(ctx context.Context, id boxagent.DebugID, bp domain.BreakpointID) error {
	err := b.API.ClearBreakpoint(ctx, id, bp)
	if b.onCleared != nil {
		b.onCleared()
	}
	return err
}

func (b *leavingBox) DetachDebug(ctx context.Context, id boxagent.DebugID) error {
	if b.unreachable.Add(-1) >= 0 {
		return domain.ErrAgentUnreachable
	}
	return b.API.DetachDebug(ctx, id)
}

type oneTarget domain.Process

func (t oneTarget) Targets() []usecase.Target {
	return []usecase.Target{{Process: domain.Process(t)}}
}

type noEvents struct{}

func (noEvents) Publish(context.Context, domain.UIEventKind, []byte) (domain.UIEventID, error) {
	return 1, nil
}

// newLeaving は、本物の Connect と mTLS の通信の向こうの d にアタッチする Breakpoints と、そのあいだの leavingBox を返す。
func newLeaving(t *testing.T, d *ptraced) (*usecase.Breakpoints, *leavingBox) {
	t.Helper()
	d.Debugger = fake.New(agenttest.Process)
	a, target := agenttest.Start(t, nil, d)
	box := &leavingBox{API: agentrpctest.Serve(t, a)}
	b, err := usecase.NewBreakpoints(usecase.BreakpointsConfig{
		Debugger: agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: box}),
		Targets:  oneTarget(target), Events: noEvents{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close(context.Background()) })
	return b, box
}

var somewhere = domain.Location{Function: "main.f"}

// ブレークポイントを置く途中で、頼んだ相手がいなくなっても（タブを閉じたなど）、デバッガは外れていて、次に置ける。
func TestCallerLeavesWhileSettingABreakpoint(t *testing.T) {
	ctx, leave := context.WithCancel(t.Context())
	d := &ptraced{}
	d.onSet = func(ctx context.Context) error {
		leave()
		<-ctx.Done()
		return ctx.Err()
	}
	b, _ := newLeaving(t, d)
	if _, err := b.Set(ctx, agenttest.Component, somewhere); !errors.Is(err, context.Canceled) {
		t.Fatalf("Set = %v, want context.Canceled", err)
	}
	if n := d.attached.Load(); n != 0 {
		t.Errorf("%d debuggers are still attached after the caller left", n)
	}
	d.onSet = nil
	if _, err := b.Set(t.Context(), agenttest.Component, somewhere); err != nil {
		t.Errorf("Set after that = %v", err)
	}
}

// 最後のブレークポイントを外したところで、頼んだ相手がいなくなっても、デバッガを外す。
func TestCallerLeavesWhileClearingTheLastBreakpoint(t *testing.T) {
	d := &ptraced{}
	b, box := newLeaving(t, d)
	bp, err := b.Set(t.Context(), agenttest.Component, somewhere)
	if err != nil {
		t.Fatal(err)
	}
	ctx, leave := context.WithCancel(t.Context())
	box.onCleared = leave
	if err := b.Clear(ctx, bp.ID); err != nil {
		t.Errorf("Clear = %v", err)
	}
	if n := d.attached.Load(); n != 0 {
		t.Errorf("%d debuggers are still attached after the last breakpoint was cleared", n)
	}
}

// デバッガを外せなかったら（エージェントにつながらないなど）、覚えておいて、次に置くとき、対象が変わったとき、終えるときに外し直す。
func TestDebuggerThatCouldNotBeDetachedIsDetachedLater(t *testing.T) {
	set := func(ctx context.Context, b *usecase.Breakpoints) error {
		_, err := b.Set(ctx, agenttest.Component, somewhere)
		return err
	}
	refresh := func(ctx context.Context, b *usecase.Breakpoints) error { return b.Refresh(ctx) }
	closeAll := func(ctx context.Context, b *usecase.Breakpoints) error { return b.Close(ctx) }
	for _, tt := range []struct {
		name     string
		next     func(context.Context, *usecase.Breakpoints) error
		attached int32 // 外し直したあとに付いているデバッガの数
	}{
		{"Set", set, 1},
		{"Refresh", refresh, 0},
		{"Close", closeAll, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := &ptraced{}
			b, box := newLeaving(t, d)
			bp, err := b.Set(t.Context(), agenttest.Component, somewhere)
			if err != nil {
				t.Fatal(err)
			}
			box.unreachable.Store(2)
			if err := b.Clear(t.Context(), bp.ID); !errors.Is(err, domain.ErrAgentUnreachable) {
				t.Fatalf("Clear = %v, want ErrAgentUnreachable", err)
			}
			if err := tt.next(t.Context(), b); !errors.Is(err, domain.ErrAgentUnreachable) {
				t.Errorf("%s while the agent is still unreachable = %v, want ErrAgentUnreachable", tt.name, err)
			}
			if err := tt.next(t.Context(), b); err != nil {
				t.Errorf("%s after the agent came back = %v", tt.name, err)
			}
			if n := d.attached.Load(); n != tt.attached {
				t.Errorf("%d debuggers are attached, want %d", n, tt.attached)
			}
			if got := len(b.List()); got != int(tt.attached) {
				t.Errorf("%d breakpoints are left, want %d", got, tt.attached)
			}
		})
	}
}
