// Package fake は port.Debugger のフェイク実装。テストが Hit で処理の通過を起こし、ブレークポイントに合えば止まる。
package fake

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const bufferSize = 1024

// Call は、フェイクのプロセスの中で処理が通る位置と、そのときのスタックと値。
type Call struct {
	Goroutine domain.GoroutineID
	// Stack は通る関数のフレームから順に並べる。先頭のフレームの関数、ファイル、行でブレークポイントと照らし合わせる。
	Stack  []domain.Frame
	Values []domain.FrameValues
	// Refs は LoadValue で開ける値。
	Refs map[domain.ValueRef]domain.Value
}

// Debugger は port.Debugger のフェイク実装。
type Debugger struct {
	mu        sync.Mutex
	processes map[int]domain.Process
	sessions  []*session
}

var _ port.Debugger = (*Debugger)(nil)

// New は、processes にアタッチできる Debugger を返す。
func New(processes ...domain.Process) *Debugger {
	d := &Debugger{processes: map[int]domain.Process{}}
	for _, p := range processes {
		d.processes[p.PID] = p
	}
	return d
}

// Attach は port.Debugger を満たす。
func (d *Debugger) Attach(_ context.Context, p domain.Process) (port.DebugSession, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	known, ok := d.processes[p.PID]
	if !ok || known.Component != p.Component {
		return nil, fmt.Errorf("fake debugger: process %d (%s): %w", p.PID, p.Component, domain.ErrNotFound)
	}
	s := &session{process: known, breakpoints: map[domain.BreakpointID]domain.Location{}, stopped: make(chan domain.StopEvent, bufferSize)}
	d.sessions = append(d.sessions, s)
	return s, nil
}

// Hit は、プロセス p で処理が call の位置を通ったことにする。ブレークポイントに合えば止まり、
// 返すチャネルは Continue か Detach で閉じる。止まらなければ閉じたチャネルを返す。
// すでに止まっているアタッチでは止まらずに通り過ぎる。
func (d *Debugger) Hit(p domain.Process, call Call) <-chan struct{} {
	d.mu.Lock()
	sessions := append([]*session(nil), d.sessions...)
	d.mu.Unlock()
	for _, s := range sessions {
		if resumed, ok := s.hit(p, call); ok {
			return resumed
		}
	}
	done := make(chan struct{})
	close(done)
	return done
}

type stop struct {
	goroutine domain.GoroutineID
	call      Call
	resumed   chan struct{}
}

type session struct {
	process     domain.Process
	mu          sync.Mutex
	nextID      int
	breakpoints map[domain.BreakpointID]domain.Location
	stopped     chan domain.StopEvent
	current     *stop
	closed      bool
}

func (s *session) SetBreakpoint(_ context.Context, loc domain.Location) (domain.Breakpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return domain.Breakpoint{}, fmt.Errorf("fake debugger: session is detached: %w", domain.ErrNotReady)
	}
	s.nextID++
	id := domain.BreakpointID(fmt.Sprintf("bp-%d", s.nextID))
	s.breakpoints[id] = loc
	return domain.Breakpoint{ID: id, Location: loc}, nil
}

func (s *session) ClearBreakpoint(_ context.Context, id domain.BreakpointID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.breakpoints[id]; !ok {
		return fmt.Errorf("fake debugger: breakpoint %s: %w", id, domain.ErrNotFound)
	}
	delete(s.breakpoints, id)
	return nil
}

func (s *session) Stopped() <-chan domain.StopEvent { return s.stopped }

func (s *session) Stack(_ context.Context, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return nil, nil, fmt.Errorf("fake debugger: not stopped: %w", domain.ErrNotReady)
	}
	if g != s.current.goroutine {
		return nil, nil, fmt.Errorf("fake debugger: goroutine %d: %w", g, domain.ErrNotFound)
	}
	frames, values := s.current.call.Stack, s.current.call.Values
	if depth > 0 && depth < len(frames) {
		frames = frames[:depth]
	}
	if len(values) > len(frames) {
		values = values[:len(frames)]
	}
	return frames, values, nil
}

func (s *session) LoadValue(_ context.Context, ref domain.ValueRef) (domain.Value, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != nil {
		if v, ok := s.current.call.Refs[ref]; ok {
			return v, nil
		}
	}
	return domain.Value{}, fmt.Errorf("fake debugger: value %s: %w", ref, domain.ErrNotFound)
}

func (s *session) Continue(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return fmt.Errorf("fake debugger: not stopped: %w", domain.ErrNotReady)
	}
	close(s.current.resumed)
	s.current = nil
	return nil
}

func (s *session) Detach(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	clear(s.breakpoints)
	if s.current != nil {
		close(s.current.resumed)
		s.current = nil
	}
	close(s.stopped)
	return nil
}

func (s *session) hit(p domain.Process, call Call) (<-chan struct{}, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.current != nil || p.PID != s.process.PID || len(call.Stack) == 0 {
		return nil, false
	}
	top := call.Stack[0]
	for id, loc := range s.breakpoints {
		if !matches(loc, top) {
			continue
		}
		st := &stop{goroutine: call.Goroutine, call: call, resumed: make(chan struct{})}
		s.current = st
		select {
		case s.stopped <- domain.StopEvent{Breakpoint: id, Goroutine: call.Goroutine, Time: time.Now()}:
		default:
			panic("fake debugger: stop buffer is full; read Stopped() in the test")
		}
		return st.resumed, true
	}
	return nil, false
}

func matches(loc domain.Location, f domain.Frame) bool {
	if loc.Function != "" {
		return loc.Function == f.Function
	}
	return loc.File == f.File && loc.Line == f.Line
}
