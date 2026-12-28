// Package agent は、プロセスを置いた Box のエージェントにデバッガをアタッチさせる port.Debugger の実装（バックエンドの
// 側）。domain.Process のコンポーネントで Box を選ぶ（docs/decisions/0006-runtime-topology.md の「決めたこと」の3と6）。
package agent

import (
	"context"
	"fmt"
	"time"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// detachTimeout は、エージェントがデバッガを外すのを待つ上限。エージェントは10秒で打ち切る（agent の debugDetachTimeout）ので、順番を
// 待つ分を足す。待つあいだ、ほかのブレークポイントの操作も待つ（usecase.Breakpoints）。
const detachTimeout = 30 * time.Second

// Debugger は port.Debugger を満たす。
type Debugger struct {
	byName map[domain.ComponentName]boxagent.DebugAPI
}

var _ port.Debugger = (*Debugger)(nil)

// New は、コンポーネントの名前から、それを置いた Box のエージェントを引く Debugger を返す。
func New[A boxagent.DebugAPI](agents map[domain.ComponentName]A) *Debugger {
	byName := make(map[domain.ComponentName]boxagent.DebugAPI, len(agents))
	for c, a := range agents {
		byName[c] = a
	}
	return &Debugger{byName: byName}
}

// Attach は port.Debugger を満たす。
func (d *Debugger) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	a, ok := d.byName[p.Component]
	if !ok {
		return nil, fmt.Errorf("agent debugger: no box has component %q: %w", p.Component, domain.ErrNotFound)
	}
	id, err := a.AttachDebug(ctx, p)
	if err != nil {
		return nil, err
	}
	// 1回の停止に通知は1つで、Continue するまで次は来ないので、溜めるのは1つで足りる。
	stream, err := boxagent.OpenStream(ctx, boxagent.Attachment[domain.StopEvent]{
		Open:          func(ctx context.Context) (boxagent.Feed[domain.StopEvent], error) { return a.Stopped(ctx, id) },
		Detach:        func(ctx context.Context) error { return a.DetachDebug(ctx, id) },
		DetachTimeout: detachTimeout,
		Buffer:        1,
	})
	if err != nil {
		return nil, err
	}
	return &session{agent: a, id: id, stream: stream}, nil
}

type session struct {
	agent  boxagent.DebugAPI
	id     boxagent.DebugID
	stream *boxagent.Stream[domain.StopEvent]
}

func (s *session) live() error {
	if s.stream.Detached() {
		return fmt.Errorf("agent debugger: session is detached: %w", domain.ErrNotReady)
	}
	return nil
}

func (s *session) SetBreakpoint(ctx context.Context, loc domain.Location) (domain.Breakpoint, error) {
	if err := s.live(); err != nil {
		return domain.Breakpoint{}, err
	}
	return s.agent.SetBreakpoint(ctx, s.id, loc)
}

func (s *session) ClearBreakpoint(ctx context.Context, id domain.BreakpointID) error {
	if err := s.live(); err != nil {
		return err
	}
	return s.agent.ClearBreakpoint(ctx, s.id, id)
}

func (s *session) Stopped() <-chan domain.StopEvent { return s.stream.Events() }

func (s *session) Stack(ctx context.Context, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	if err := s.live(); err != nil {
		return nil, nil, err
	}
	return s.agent.Stack(ctx, s.id, g, depth)
}

func (s *session) LoadValue(ctx context.Context, ref domain.ValueRef) (domain.Value, error) {
	if err := s.live(); err != nil {
		return domain.Value{}, err
	}
	return s.agent.LoadValue(ctx, s.id, ref)
}

func (s *session) Continue(ctx context.Context) error {
	if err := s.live(); err != nil {
		return err
	}
	return s.agent.Continue(ctx, s.id)
}

// Detach は port.DebugSession を満たす。
func (s *session) Detach(ctx context.Context) error { return s.stream.Detach(ctx) }
