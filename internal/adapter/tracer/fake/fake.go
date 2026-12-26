// Package fake は port.Tracer のフェイク実装。プロセスにアタッチせず、テストが Run で関数の実行を起こす。
package fake

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/lossy"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// bufferSize は1つのアタッチで溜められるイベントの数。溢れた分は捨て、その数を Lost で知らせる
// （port.TraceSession.Events の決まり）。
const bufferSize = 4096

// Call は、フェイクのプロセスの中での関数の1回の実行。
type Call struct {
	Function  string
	Goroutine domain.GoroutineID
	// Stack は観測した関数のフレームから順に並べる。空なら Function だけのフレームを1つ作る。
	Stack []domain.Frame
	// Values はフレームの値。追跡のイベントの値は開けないので（port.TraceSession.Events）、Ref は外して流す。
	Values []domain.FrameValues
	// Extracted は Probe.Extract の名前から値。Extract にない名前は無視する。入口、行、戻りで同じ値を使う。
	Extracted map[string]string
	// Lines は、この実行で通った関数の中の行を通った順に並べる。行を観測する Probe は、File と Line が合う行を
	// 通るたびに発火する。
	Lines []Line
}

// Line は関数の中の行。File はリポジトリからの相対パス。
type Line struct {
	File string
	Line int
}

// Tracer は port.Tracer のフェイク実装。
type Tracer struct {
	mu        sync.Mutex
	processes map[int]domain.Process
	sessions  []*session
	now       func() time.Time
	rejects   map[domain.ProbeID]error
}

var _ port.Tracer = (*Tracer)(nil)

// New は、processes にアタッチできる Tracer を返す。
func New(processes ...domain.Process) *Tracer {
	t := &Tracer{processes: map[int]domain.Process{}, now: time.Now}
	for _, p := range processes {
		t.processes[p.PID] = p
	}
	return t
}

// Reject は、これからアタッチするセッションの SetProbes に、定義 id を理由 reason で外させる（本物の追跡の方式が、バイナリと
// 合わない式を断るのと同じ）。
func (t *Tracer) Reject(id domain.ProbeID, reason string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.rejects == nil {
		t.rejects = map[domain.ProbeID]error{}
	}
	t.rejects[id] = errors.New(reason)
}

// Attach は port.Tracer を満たす。
func (t *Tracer) Attach(_ context.Context, p domain.Process) (port.TraceSession, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	known, ok := t.processes[p.PID]
	if !ok || known.Component != p.Component {
		return nil, fmt.Errorf("fake tracer: process %d (%s): %w", p.PID, p.Component, domain.ErrNotFound)
	}
	events := make(chan domain.TracerEvent, bufferSize)
	s := &session{process: known, rejects: maps.Clone(t.rejects), events: events, out: lossy.ForTracer(events, known.Component, time.Now)}
	t.sessions = append(t.sessions, s)
	return s, nil
}

// Run は、プロセス p で call の関数が1回実行されたことにし、合う観測する箇所ごとにイベントを出す。
// 入口、call.Lines の行を通った順、戻りの順に出し、イベントごとに時刻を読む（戻りの時刻は戻りを観測した時刻）。
func (t *Tracer) Run(p domain.Process, call Call) {
	t.mu.Lock()
	sessions := append([]*session(nil), t.sessions...)
	now := t.now
	t.mu.Unlock()
	for _, s := range sessions {
		s.observe(p, call, now)
	}
}

type session struct {
	process domain.Process
	rejects map[domain.ProbeID]error
	mu      sync.Mutex
	probes  []domain.Probe
	events  chan domain.TracerEvent
	closed  bool
	// out は、溢れた分を捨てて数え、Lost で知らせる送信側。s.mu を持って使う。
	out *lossy.Sender[domain.TracerEvent]
}

func (s *session) SetProbes(_ context.Context, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fmt.Errorf("fake tracer: session is detached: %w", domain.ErrNotReady)
	}
	var rejected []domain.RejectedProbe
	for _, p := range probes {
		if err := s.reject(p); err != nil {
			rejected = append(rejected, domain.NewRejectedProbe(p.ID, err))
		}
	}
	s.probes, _ = domain.SplitRejected(probes, rejected)
	return rejected, nil
}

// reject は、定義 p を外す理由を返す。外さなければ nil。
func (s *session) reject(p domain.Probe) error {
	if err := p.ValidatePoint(); err != nil {
		return fmt.Errorf("fake tracer: %w", err)
	}
	if err := p.ValidateExprs(); err != nil {
		return domain.WithRejectCause(fmt.Errorf("fake tracer: %w", err), domain.RejectBadExpression)
	}
	return s.rejects[p.ID]
}

func (s *session) Events() <-chan domain.TracerEvent { return s.events }

func (s *session) Detach(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		s.out.Flush()
		close(s.events)
	}
	return nil
}

func (s *session) observe(p domain.Process, call Call, now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || p.PID != s.process.PID {
		return
	}
	stack := call.Stack
	if len(stack) == 0 {
		stack = []domain.Frame{{Function: call.Function}}
	}
	fire := func(match func(domain.Probe) bool, stack []domain.Frame) {
		for _, probe := range s.probes {
			if probe.Component != s.process.Component || probe.Function != call.Function || !match(probe) {
				continue
			}
			s.out.Send(domain.TracedEvent(s.event(probe, call, stack, now())))
		}
	}
	fire(func(pr domain.Probe) bool { return pr.Point() == domain.ProbeEntry }, stack)
	for _, l := range call.Lines {
		// 行のイベントは、先頭のフレームの位置をその行にする。
		at := append([]domain.Frame{{Function: stack[0].Function, File: l.File, Line: l.Line}}, stack[1:]...)
		fire(func(pr domain.Probe) bool {
			return pr.Point() == domain.ProbeLine && pr.File == l.File && pr.Line == l.Line
		}, at)
	}
	fire(func(pr domain.Probe) bool { return pr.Point() == domain.ProbeReturn }, stack)
}

func (s *session) event(probe domain.Probe, call Call, stack []domain.Frame, at time.Time) domain.Event {
	extracted := map[string]string{}
	for _, x := range probe.Extract {
		extracted[x.Name] = call.Extracted[x.Name]
	}
	return domain.Event{
		Probe:     probe.ID,
		Component: s.process.Component,
		Function:  call.Function,
		Goroutine: call.Goroutine,
		Time:      at,
		Stack:     stack,
		Values:    unopenable(call.Values),
		Extracted: extracted,
	}
}

// unopenable は、Ref を Children の中まで外したコピーを返す。元の値は変えない。
func unopenable(frames []domain.FrameValues) []domain.FrameValues {
	if frames == nil {
		return nil
	}
	out := make([]domain.FrameValues, len(frames))
	for i, f := range frames {
		out[i] = domain.FrameValues{Args: unopenableValues(f.Args), Locals: unopenableValues(f.Locals), Point: f.Point}
	}
	return out
}

func unopenableValues(vs []domain.Value) []domain.Value {
	if vs == nil {
		return nil
	}
	out := make([]domain.Value, len(vs))
	for i, v := range vs {
		v.Ref = ""
		v.Children = unopenableValues(v.Children)
		out[i] = v
	}
	return out
}
