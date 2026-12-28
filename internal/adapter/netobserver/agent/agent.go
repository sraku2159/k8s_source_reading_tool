// Package agent は、コンポーネントを置いた Box のエージェントに接続の観測をアタッチさせる port.NetObserver の実装
// （バックエンドの側）。コンポーネントの名前で Box を選ぶ（docs/decisions/0030-service-access-events.md）。
package agent

import (
	"context"
	"fmt"
	"time"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// bufferSize は、エージェントから受け取って、まだ読まれていない観測を溜める数（boxagent.Attachment）。
const bufferSize = 64

// Observer は port.NetObserver を満たす。
type Observer struct {
	byName map[domain.ComponentName]boxagent.NetAPI
}

var _ port.NetObserver = (*Observer)(nil)

// New は、コンポーネントの名前から、それを置いた Box のエージェントを引く Observer を返す。
func New[A boxagent.NetAPI](agents map[domain.ComponentName]A) *Observer {
	byName := make(map[domain.ComponentName]boxagent.NetAPI, len(agents))
	for c, a := range agents {
		byName[c] = a
	}
	return &Observer{byName: byName}
}

// Attach は port.NetObserver を満たす。エラーは、どのコンポーネントで起きたかが分かるよう domain.ComponentError で包む。
func (o *Observer) Attach(ctx context.Context, component domain.ComponentName) (port.NetSession, error) {
	a, ok := o.byName[component]
	if !ok {
		return nil, boxagent.InComponent(component, fmt.Errorf("agent net observer: no box has component %q: %w", component, domain.ErrNotFound))
	}
	id, err := a.AttachNet(ctx, component)
	if err != nil {
		return nil, boxagent.InComponent(component, err)
	}
	stream, err := boxagent.OpenStream(ctx, boxagent.Attachment[domain.NetEvent]{
		Open:   func(ctx context.Context) (boxagent.Feed[domain.NetEvent], error) { return a.NetEvents(ctx, id) },
		Detach: func(ctx context.Context) error { return a.DetachNet(ctx, id) },
		Buffer: bufferSize,
		Lost: func() domain.NetEvent {
			lost := domain.LostUncounted(component, time.Now())
			return domain.NetEvent{Lost: &lost}
		},
	})
	if err != nil {
		return nil, boxagent.InComponent(component, err)
	}
	return &session{component: component, stream: stream}, nil
}

type session struct {
	component domain.ComponentName
	stream    *boxagent.Stream[domain.NetEvent]
}

func (s *session) Events() <-chan domain.NetEvent { return s.stream.Events() }

// Detach は port.NetSession を満たす。
func (s *session) Detach(ctx context.Context) error {
	return boxagent.InComponent(s.component, s.stream.Detach(ctx))
}
