// Package agent は、プロセスを置いた箱のエージェントに追跡を取り付けさせる port.Tracer の実装（バックエンドの側）。
// domain.Process のコンポーネントで箱を選ぶ（docs/decisions/0006-runtime-topology.md の「決めたこと」の3と6）。
package agent

import (
	"context"
	"fmt"
	"sync"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// bufferSize は、エージェントから受け取って、まだ読まれていないイベントを溜める数。溢れたら捨てずに
// エージェントから読むのを待つ。捨てるのは箱の中の Tracer で、その数を Lost で知らせる
// （docs/decisions/0010-agent-api.md の「イベントの流し方」）。
const bufferSize = 64

// Tracer は port.Tracer を満たす。
type Tracer struct {
	byName map[domain.ComponentName]boxagent.API
}

var _ port.Tracer = (*Tracer)(nil)

// New は、コンポーネントの名前から、それを置いた箱のエージェントを引く Tracer を返す。
func New(agents map[domain.ComponentName]boxagent.API) *Tracer {
	byName := make(map[domain.ComponentName]boxagent.API, len(agents))
	for c, a := range agents {
		byName[c] = a
	}
	return &Tracer{byName: byName}
}

// Attach は port.Tracer を満たす。誤りは、どのコンポーネントで起きたかが分かるよう domain.ComponentError で包む
// （docs/decisions/0020-submit-when-recording-fails.md）。
func (t *Tracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	a, ok := t.byName[p.Component]
	if !ok {
		return nil, inComponent(p.Component, fmt.Errorf("agent tracer: no box has component %q: %w", p.Component, domain.ErrNotFound))
	}
	id, err := a.AttachTrace(ctx, p)
	if err != nil {
		return nil, inComponent(p.Component, err)
	}
	// 流れはセッションのあいだ読み続ける。Attach の ctx が終わっても止めない。
	streamCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	in, err := a.TraceEvents(streamCtx, id)
	if err != nil {
		cancel()
		_ = a.DetachTrace(ctx, id)
		return nil, inComponent(p.Component, err)
	}
	s := &session{agent: a, component: p.Component, id: id, cancel: cancel, events: make(chan domain.TracerEvent, bufferSize)}
	go func() {
		defer cancel()
		boxagent.Follow(streamCtx, in, s.events, func(ctx context.Context) (<-chan domain.TracerEvent, error) {
			return a.TraceEvents(ctx, id)
		}, s.isDetached)
	}()
	return s, nil
}

// inComponent は、err を、コンポーネント c で起きた誤りとして包む。nil は nil のまま。
func inComponent(c domain.ComponentName, err error) error {
	if err == nil {
		return nil
	}
	return domain.ComponentError{Component: c, Err: err}
}

type session struct {
	agent     boxagent.API
	component domain.ComponentName
	id        boxagent.TraceID
	cancel    context.CancelFunc
	events    chan domain.TracerEvent

	mu       sync.Mutex
	detached bool
}

func (s *session) isDetached() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.detached
}

func (s *session) SetProbes(ctx context.Context, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	if s.isDetached() {
		return nil, fmt.Errorf("agent tracer: session is detached: %w", domain.ErrNotReady)
	}
	rejected, err := s.agent.SetProbes(ctx, s.id, probes)
	return rejected, inComponent(s.component, err)
}

func (s *session) Events() <-chan domain.TracerEvent { return s.events }

// Detach はエージェントに取り付けを外させる。外したあとに残ったイベントと Lost は、読み手が読み切るまで流し、
// それから Events を閉じる。
func (s *session) Detach(ctx context.Context) error {
	s.mu.Lock()
	if s.detached {
		s.mu.Unlock()
		return nil
	}
	s.detached = true
	s.mu.Unlock()
	err := s.agent.DetachTrace(ctx, s.id)
	if err != nil {
		// 流れが閉じないことがあるので、待たずに閉じる。
		s.cancel()
	}
	return err
}
