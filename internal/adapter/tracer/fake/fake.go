// Package fake は port.Tracer の偽の実装。プロセスに取り付けず、テストが Run で関数の実行を起こす。
package fake

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// bufferSize は1つの取り付けで溜められるイベントの数。溢れた分は捨て、その数を Lost のイベントで知らせる
// （port.TraceSession.Events の決まり）。
const bufferSize = 4096

// Call は、偽のプロセスの中での関数の1回の実行。
type Call struct {
	Function  string
	Goroutine domain.GoroutineID
	// Stack は観測した関数のフレームから順に並べる。空なら Function だけのフレームを1つ作る。
	Stack  []domain.Frame
	Values []domain.FrameValues
	// Extracted は Probe.Extract の名前から値。Extract にない名前は無視する。
	Extracted map[string]string
}

// Tracer は port.Tracer の偽の実装。
type Tracer struct {
	mu        sync.Mutex
	processes map[int]domain.Process
	sessions  []*session
	now       func() time.Time
}

var _ port.Tracer = (*Tracer)(nil)

// New は、processes に取り付けられる Tracer を返す。
func New(processes ...domain.Process) *Tracer {
	t := &Tracer{processes: map[int]domain.Process{}, now: time.Now}
	for _, p := range processes {
		t.processes[p.PID] = p
	}
	return t
}

// Attach は port.Tracer を満たす。
func (t *Tracer) Attach(_ context.Context, p domain.Process) (port.TraceSession, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	known, ok := t.processes[p.PID]
	if !ok || known.Component != p.Component {
		return nil, fmt.Errorf("fake tracer: process %d (%s): %w", p.PID, p.Component, domain.ErrNotFound)
	}
	s := &session{process: known, events: make(chan domain.Event, bufferSize)}
	t.sessions = append(t.sessions, s)
	return s, nil
}

// Run は、プロセス p で call の関数が実行されたことにし、合う観測する箇所ごとにイベントを出す。
func (t *Tracer) Run(p domain.Process, call Call) {
	t.mu.Lock()
	sessions := append([]*session(nil), t.sessions...)
	now := t.now()
	t.mu.Unlock()
	for _, s := range sessions {
		s.observe(p, call, now)
	}
}

type session struct {
	process domain.Process
	mu      sync.Mutex
	probes  []domain.Probe
	events  chan domain.Event
	closed  bool
	// lost は、溢れて捨て、まだ Lost のイベントで知らせていない数。
	lost int
}

func (s *session) SetProbes(_ context.Context, probes []domain.Probe) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("fake tracer: session is detached: %w", domain.ErrNotReady)
	}
	s.probes = append([]domain.Probe(nil), probes...)
	return nil
}

func (s *session) Events() <-chan domain.Event { return s.events }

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

// flushLost は、捨てた数を Lost のイベントで流す。force なら、チャネルが満杯でも
// 古いイベントを1つずつ取り出して捨て、その分も数えて必ず流す。s.mu を持って呼ぶ。
func (s *session) flushLost(force bool) bool {
	for s.lost > 0 {
		select {
		case s.events <- domain.Event{Component: s.process.Component, Time: time.Now(), Lost: s.lost}:
			s.lost = 0
			return true
		default:
			if !force {
				return false
			}
			select {
			case old := <-s.events:
				// 先に送った Lost のイベントを取り出したなら、その数ごと数え直す。
				s.lost += max(old.Lost, 1)
			default:
			}
		}
	}
	return true
}

func (s *session) observe(p domain.Process, call Call, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || p.PID != s.process.PID {
		return
	}
	for _, probe := range s.probes {
		if probe.Component != s.process.Component || probe.Function != call.Function {
			continue
		}
		stack := call.Stack
		if len(stack) == 0 {
			stack = []domain.Frame{{Function: call.Function}}
		}
		extracted := map[string]string{}
		for _, x := range probe.Extract {
			extracted[x.Name] = call.Extracted[x.Name]
		}
		e := domain.Event{
			Probe:     probe.ID,
			Component: s.process.Component,
			Function:  call.Function,
			Goroutine: call.Goroutine,
			Time:      now,
			Stack:     stack,
			Values:    call.Values,
			Extracted: extracted,
		}
		if !s.flushLost(false) {
			s.lost++
			continue
		}
		select {
		case s.events <- e:
		default:
			s.lost++
		}
	}
}
