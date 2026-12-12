// Package agent は、プロセスを置いた箱のエージェントにデバッガを取り付けさせる port.Debugger の実装（バックエンドの
// 側）。domain.Process のコンポーネントで箱を選ぶ（docs/decisions/0006-runtime-topology.md の「決めたこと」の3と6）。
package agent

import (
	"context"
	"fmt"
	"sync"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Debugger は port.Debugger を満たす。
type Debugger struct {
	byName map[domain.ComponentName]boxagent.API
}

var _ port.Debugger = (*Debugger)(nil)

// New は、コンポーネントの名前から、それを置いた箱のエージェントを引く Debugger を返す。
func New(agents map[domain.ComponentName]boxagent.API) *Debugger {
	byName := make(map[domain.ComponentName]boxagent.API, len(agents))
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
	// 止まった通知はセッションのあいだ読み続ける。Attach の ctx が終わっても止めない。
	streamCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	in, err := a.Stopped(streamCtx, id)
	if err != nil {
		cancel()
		_ = a.DetachDebug(ctx, id)
		return nil, err
	}
	// 1回の停止に通知は1つで、Continue するまで次は来ないので、溜めるのは1つで足りる。
	s := &session{agent: a, id: id, cancel: cancel, stopped: make(chan domain.StopEvent, 1)}
	go func() {
		defer cancel()
		boxagent.Follow(streamCtx, in, s.stopped, func(ctx context.Context) (<-chan domain.StopEvent, error) {
			return a.Stopped(ctx, id)
		}, s.isDetached)
	}()
	return s, nil
}

type session struct {
	agent   boxagent.API
	id      boxagent.DebugID
	cancel  context.CancelFunc
	stopped chan domain.StopEvent

	mu       sync.Mutex
	detached bool
}

func (s *session) isDetached() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.detached
}

func (s *session) live() error {
	if s.isDetached() {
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

func (s *session) Stopped() <-chan domain.StopEvent { return s.stopped }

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

// Detach はエージェントにデバッガを外させる。Stopped は、エージェントが流れを閉じてから閉じる。
func (s *session) Detach(ctx context.Context) error {
	s.mu.Lock()
	if s.detached {
		s.mu.Unlock()
		return nil
	}
	s.detached = true
	s.mu.Unlock()
	err := s.agent.DetachDebug(ctx, s.id)
	if err != nil {
		// 流れが閉じないことがあるので、待たずに閉じる。
		s.cancel()
	}
	return err
}
