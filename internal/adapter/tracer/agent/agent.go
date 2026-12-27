// Package agent は、プロセスを置いた Box のエージェントに追跡をアタッチさせる port.Tracer の実装（バックエンドの側）。
// domain.Process のコンポーネントで Box を選ぶ（docs/decisions/0006-runtime-topology.md の「決めたこと」の3と6）。
package agent

import (
	"context"
	"fmt"
	"time"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// bufferSize は、エージェントから受け取って、まだ読まれていないイベントを溜める数（boxagent.Attachment）。
const bufferSize = 64

// Tracer は port.Tracer を満たす。
type Tracer struct {
	byName map[domain.ComponentName]boxagent.TraceAPI
}

var _ port.Tracer = (*Tracer)(nil)

// New は、コンポーネントの名前から、それを置いた Box のエージェントを引く Tracer を返す。
func New[A boxagent.TraceAPI](agents map[domain.ComponentName]A) *Tracer {
	byName := make(map[domain.ComponentName]boxagent.TraceAPI, len(agents))
	for c, a := range agents {
		byName[c] = a
	}
	return &Tracer{byName: byName}
}

// Attach は port.Tracer を満たす。エラーは、どのコンポーネントで起きたかが分かるよう domain.ComponentError で包む
// （docs/decisions/0020-submit-when-recording-fails.md）。
func (t *Tracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	a, ok := t.byName[p.Component]
	if !ok {
		return nil, boxagent.InComponent(p.Component, fmt.Errorf("agent tracer: no box has component %q: %w", p.Component, domain.ErrNotFound))
	}
	id, err := a.AttachTrace(ctx, p)
	if err != nil {
		return nil, boxagent.InComponent(p.Component, err)
	}
	stream, err := boxagent.OpenStream(ctx, boxagent.Attachment[domain.TracerEvent]{
		Open:   func(ctx context.Context) (boxagent.Feed[domain.TracerEvent], error) { return a.TraceEvents(ctx, id) },
		Detach: func(ctx context.Context) error { return a.DetachTrace(ctx, id) },
		Buffer: bufferSize,
		Lost:   func() domain.TracerEvent { return domain.TracerLost(domain.LostUncounted(p.Component, time.Now())) },
	})
	if err != nil {
		return nil, boxagent.InComponent(p.Component, err)
	}
	return &session{agent: a, component: p.Component, id: id, stream: stream}, nil
}

type session struct {
	agent     boxagent.TraceAPI
	component domain.ComponentName
	id        boxagent.TraceID
	stream    *boxagent.Stream[domain.TracerEvent]
}

func (s *session) SetProbes(ctx context.Context, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	if s.stream.Detached() {
		return nil, fmt.Errorf("agent tracer: session is detached: %w", domain.ErrNotReady)
	}
	rejected, err := s.agent.SetProbes(ctx, s.id, probes)
	return rejected, boxagent.InComponent(s.component, err)
}

func (s *session) Events() <-chan domain.TracerEvent { return s.stream.Events() }

// Detach は port.TraceSession を満たす。エラーには、ほかの操作と違い、コンポーネントの名前を付けない。
func (s *session) Detach(ctx context.Context) error { return s.stream.Detach(ctx) }
