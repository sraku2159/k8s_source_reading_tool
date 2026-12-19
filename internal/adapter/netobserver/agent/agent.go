// Package agent は、コンポーネントを置いた箱のエージェントに接続の観測を取り付けさせる port.NetObserver の実装
// （バックエンドの側）。コンポーネントの名前で箱を選ぶ（docs/decisions/0030-service-access-events.md）。
package agent

import (
	"context"
	"fmt"
	"sync"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// bufferSize は、エージェントから受け取って、まだ読まれていない観測を溜める数。溢れたら捨てずにエージェントから
// 読むのを待つ。捨てるのは箱の中の NetObserver で、その数を Lost で知らせる（tracer/agent と同じ）。
const bufferSize = 64

// Observer は port.NetObserver を満たす。
type Observer struct {
	byName map[domain.ComponentName]boxagent.NetAPI
}

var _ port.NetObserver = (*Observer)(nil)

// New は、コンポーネントの名前から、それを置いた箱のエージェントを引く Observer を返す。
func New[A boxagent.NetAPI](agents map[domain.ComponentName]A) *Observer {
	byName := make(map[domain.ComponentName]boxagent.NetAPI, len(agents))
	for c, a := range agents {
		byName[c] = a
	}
	return &Observer{byName: byName}
}

// Attach は port.NetObserver を満たす。誤りは、どのコンポーネントで起きたかが分かるよう domain.ComponentError で包む。
func (o *Observer) Attach(ctx context.Context, component domain.ComponentName) (port.NetSession, error) {
	a, ok := o.byName[component]
	if !ok {
		return nil, inComponent(component, fmt.Errorf("agent net observer: no box has component %q: %w", component, domain.ErrNotFound))
	}
	id, err := a.AttachNet(ctx, component)
	if err != nil {
		return nil, inComponent(component, err)
	}
	// 流れはセッションのあいだ読み続ける。Attach の ctx が終わっても止めない。
	streamCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	in, err := a.NetEvents(streamCtx, id)
	if err != nil {
		cancel()
		_ = a.DetachNet(ctx, id)
		return nil, inComponent(component, err)
	}
	s := &session{agent: a, component: component, id: id, cancel: cancel, events: make(chan domain.NetEvent, bufferSize)}
	go func() {
		defer cancel()
		boxagent.Follow(streamCtx, in, s.events, func(ctx context.Context) (<-chan domain.NetEvent, error) {
			return a.NetEvents(ctx, id)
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
	agent     boxagent.NetAPI
	component domain.ComponentName
	id        boxagent.NetID
	cancel    context.CancelFunc
	events    chan domain.NetEvent

	mu       sync.Mutex
	detached bool
}

func (s *session) isDetached() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.detached
}

func (s *session) Events() <-chan domain.NetEvent { return s.events }

// Detach はエージェントに取り付けを外させる。外したあとに残った観測と Lost は、読み手が読み切るまで流し、
// それから Events を閉じる。
func (s *session) Detach(ctx context.Context) error {
	s.mu.Lock()
	if s.detached {
		s.mu.Unlock()
		return nil
	}
	s.detached = true
	s.mu.Unlock()
	err := s.agent.DetachNet(ctx, s.id)
	if err != nil {
		// 流れが閉じないことがあるので、待たずに閉じる。
		s.cancel()
	}
	return inComponent(s.component, err)
}
