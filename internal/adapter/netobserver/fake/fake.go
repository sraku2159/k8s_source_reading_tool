// Package fake は port.NetObserver のフェイク実装。network namespace にアタッチせず、テストが Connect で接続を起こす。
package fake

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// BufferSize は1つのアタッチで溜められる数。溢れた分は捨て、その数を Lost で知らせる（port.NetSession.Events の決まり）。
const BufferSize = 1024

// Observer は port.NetObserver のフェイク実装。
type Observer struct {
	mu         sync.Mutex
	components []domain.ComponentName
	sessions   []*session
	now        func() time.Time
}

var _ port.NetObserver = (*Observer)(nil)

// New は、components にアタッチできる Observer を返す。
func New(components ...domain.ComponentName) *Observer {
	return &Observer{components: slices.Clone(components), now: time.Now}
}

// Attach は port.NetObserver を満たす。
func (o *Observer) Attach(_ context.Context, component domain.ComponentName) (port.NetSession, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !slices.Contains(o.components, component) {
		return nil, fmt.Errorf("fake net observer: component %q: %w", component, domain.ErrNotFound)
	}
	s := &session{component: component, events: make(chan domain.NetEvent, BufferSize), now: o.now}
	o.sessions = append(o.sessions, s)
	return s, nil
}

// Connect は、component の network namespace で flow の接続が1つ起きたことにし、アタッチした観測に Access を流す。
func (o *Observer) Connect(component domain.ComponentName, flow domain.FlowFacts) {
	o.mu.Lock()
	sessions := slices.Clone(o.sessions)
	o.mu.Unlock()
	for _, s := range sessions {
		s.observe(component, flow)
	}
}

type session struct {
	component domain.ComponentName
	now       func() time.Time
	mu        sync.Mutex
	events    chan domain.NetEvent
	closed    bool
	// lost は、溢れて捨て、まだ Lost で知らせていない数。
	lost int
	// last は最後に流した時刻。時刻を前のものより前にしない（port.NetSession.Events の決まり）。
	last time.Time
}

func (s *session) Events() <-chan domain.NetEvent { return s.events }

func (s *session) Detach(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		s.flushLost(true)
		close(s.events)
	}
	return nil
}

func (s *session) observe(component domain.ComponentName, flow domain.FlowFacts) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || component != s.component {
		return
	}
	if !s.flushLost(false) {
		s.lost++
		return
	}
	select {
	case s.events <- domain.NetEvent{Access: &domain.Access{Component: s.component, Time: s.stamp(), Flow: flow}}:
	default:
		s.lost++
	}
}

// stamp は今の時刻を、最後に流した時刻より前にならないようにして返す。s.mu を持って呼ぶ。
func (s *session) stamp() time.Time {
	s.last = later(s.last, s.now())
	return s.last
}

func later(a, b time.Time) time.Time {
	if b.Before(a) {
		return a
	}
	return b
}

// flushLost は、捨てた数を Lost で流す。force なら、チャネルが満杯でも古いものを1つずつ取り出して捨て、
// その分も数えて必ず流す。s.mu を持って呼ぶ。
func (s *session) flushLost(force bool) bool {
	for s.lost > 0 {
		select {
		case s.events <- domain.NetEvent{Lost: &domain.LostEvents{Component: s.component, Time: s.stamp(), Count: s.lost}}:
			s.lost = 0
			return true
		default:
			if !force {
				return false
			}
			select {
			case old := <-s.events:
				// 先に送った Lost を取り出したなら、その数ごと数え直す。
				if old.Lost != nil {
					s.lost += old.Lost.Count
				} else {
					s.lost++
				}
			default:
			}
		}
	}
	return true
}
