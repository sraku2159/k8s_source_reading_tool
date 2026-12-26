// Package fake は port.Capturer と port.CaptureStore のフェイク実装。テストが Hit で「関数の入口に当たった」ことを起こし、
// 計画と上限に合えばスナップショットを作る。スナップショットの中身は、テストが用意した goroutine と、当たった goroutine の入口のフレーム。
package fake

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Goroutine は、フェイクのプロセスの中の goroutine と、そのスタックと値。
type Goroutine struct {
	domain.Goroutine
	Stack  []domain.Frame
	Values []domain.FrameValues
	// Refs は LoadValue で開ける値。
	Refs map[domain.ValueRef]domain.Value
}

// Process は、フェイクのプロセスと、その中にある関数と、スナップショットを取ったときに入る goroutine。
type Process struct {
	domain.Process
	// Functions は、プロセスにある関数。SetPlan はこれにない関数を domain.ErrNotFound で断る。
	Functions []string
	// Goroutines は、スナップショットに入る goroutine。当たった goroutine がここになければ、入口のフレームだけを持つ
	// goroutine として入る。
	Goroutines []Goroutine
}

// eventBuffer は Events の容量。溢れたら取らずに捨てる（本物が受信側を待たないのと同じく、Hit を止めない）。
const eventBuffer = 256

// Capturer は port.Captures（port.Capturer と port.CaptureStore）のフェイク実装。
type Capturer struct {
	// DiskUsage は、1つのスナップショットの domain.Capture.DiskUsage。CapturePlan.MaxBytes を試すときに変える。
	DiskUsage int64

	mu        sync.Mutex
	processes map[int]Process
	sessions  map[int]*session
	captures  map[domain.CaptureID]stored
	seq       int
	last      time.Time
}

var _ port.Captures = (*Capturer)(nil)

type stored struct {
	capture    domain.Capture
	goroutines map[domain.GoroutineID]Goroutine
}

// New は processes にアタッチできる Capturer を返す。1つのスナップショットの DiskUsage は 1 MiB。
func New(processes ...Process) *Capturer {
	c := &Capturer{DiskUsage: 1 << 20, processes: map[int]Process{}, sessions: map[int]*session{}, captures: map[domain.CaptureID]stored{}}
	for _, p := range processes {
		c.processes[p.PID] = p
	}
	return c
}

// Capture は port.Capturer.Capture。
func (c *Capturer) Capture(_ context.Context, p domain.Process) (port.CaptureSession, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	q, ok := c.processes[p.PID]
	if !ok || q.Component != p.Component {
		return nil, fmt.Errorf("fake capturer: %s (PID %d): %w", p.Component, p.PID, domain.ErrNotFound)
	}
	if _, ok := c.sessions[p.PID]; ok {
		return nil, fmt.Errorf("fake capturer: %s (PID %d) is already attached: %w", p.Component, p.PID, domain.ErrAlreadyExists)
	}
	s := &session{c: c, process: q, events: make(chan domain.CaptureEvent, eventBuffer), counts: map[string]int{}}
	c.sessions[p.PID] = s
	return s, nil
}

// Hit は、p の goroutine g が function の入口に当たったことにする。アタッチしていて、計画にあり、上限に達して
// いなければスナップショットを取る。アタッチしていなければ何もしない。
func (c *Capturer) Hit(p domain.Process, function string, g domain.GoroutineID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.sessions[p.PID]; ok {
		s.hitLocked(function, g)
	}
}

// Pause と Resume は、スナップショットを取るのを止めた・再開したこと（Delve を付けるあいだ）を知らせる。止めているあいだの Hit は取らない。
func (c *Capturer) Pause(p domain.Process)  { c.setPaused(p, true) }
func (c *Capturer) Resume(p domain.Process) { c.setPaused(p, false) }

func (c *Capturer) setPaused(p domain.Process, paused bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.sessions[p.PID]
	if !ok || s.paused == paused {
		return
	}
	s.paused = paused
	kind := domain.CaptureResumed
	if paused {
		kind = domain.CapturePaused
	}
	s.sendLocked(domain.CaptureEvent{Kind: kind, At: c.nowLocked()})
}

// Exit は、p が終わったことにする（デタッチし、Events を閉じる）。
func (c *Capturer) Exit(p domain.Process) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.sessions[p.PID]; ok {
		s.closeLocked()
	}
	delete(c.processes, p.PID)
}

// LoseBinary は、スナップショット id を取ったときのバイナリが残っていないことにする。一覧で domain.Capture.Missing になり、
// 開けなくなる。知らない ID なら何もしない。
func (c *Capturer) LoseBinary(id domain.CaptureID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.captures[id]; ok {
		s.capture.Missing = true
		c.captures[id] = s
	}
}

// nowLocked は、前より後の時刻を返す（List の順を決めるため）。
func (c *Capturer) nowLocked() time.Time {
	t := time.Now().UTC()
	if !t.After(c.last) {
		t = c.last.Add(time.Nanosecond)
	}
	c.last = t
	return t
}

// List は port.CaptureStore.List。
func (c *Capturer) List(context.Context) ([]domain.Capture, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]domain.Capture, 0, len(c.captures))
	for _, s := range c.captures {
		out = append(out, s.capture)
	}
	slices.SortFunc(out, func(a, b domain.Capture) int { return a.At.Compare(b.At) })
	return out, nil
}

// Open は port.CaptureStore.Open。
func (c *Capturer) Open(_ context.Context, id domain.CaptureID) (port.SnapshotView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.captures[id]
	if !ok {
		return nil, fmt.Errorf("fake capturer: capture %s: %w", id, domain.ErrNotFound)
	}
	if s.capture.Missing {
		return nil, fmt.Errorf("fake capturer: the binary of capture %s is gone: %w", id, domain.ErrNotFound)
	}
	return &view{goroutines: s.goroutines}, nil
}

// Delete は port.CaptureStore.Delete。
func (c *Capturer) Delete(_ context.Context, id domain.CaptureID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.captures[id]; !ok {
		return fmt.Errorf("fake capturer: capture %s: %w", id, domain.ErrNotFound)
	}
	delete(c.captures, id)
	return nil
}

type session struct {
	c       *Capturer
	process Process
	events  chan domain.CaptureEvent

	// 下のフィールドは c.mu で守る。
	plan   domain.CapturePlan
	counts map[string]int
	used   int64
	paused bool
	closed bool
}

func (s *session) SetPlan(_ context.Context, plan domain.CapturePlan) error {
	if err := plan.Validate(); err != nil {
		return fmt.Errorf("fake capturer: %w", err)
	}
	for _, t := range plan.Targets {
		if !slices.Contains(s.process.Functions, t.Function) {
			return fmt.Errorf("fake capturer: function %s is not in %s: %w", t.Function, s.process.Component, domain.ErrNotFound)
		}
	}
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	if s.closed {
		return fmt.Errorf("fake capturer: the session is closed: %w", domain.ErrNotReady)
	}
	s.plan = domain.CapturePlan{Targets: slices.Clone(plan.Targets), MaxBytes: plan.MaxBytes}
	return nil
}

func (s *session) Events() <-chan domain.CaptureEvent { return s.events }

func (s *session) Close(context.Context) error {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	s.closeLocked()
	return nil
}

func (s *session) closeLocked() {
	if s.closed {
		return
	}
	s.closed = true
	close(s.events)
	if s.c.sessions[s.process.PID] == s {
		delete(s.c.sessions, s.process.PID)
	}
}

func (s *session) hitLocked(function string, g domain.GoroutineID) {
	if s.closed || s.paused {
		return
	}
	i := slices.IndexFunc(s.plan.Targets, func(t domain.CaptureTarget) bool { return t.Function == function })
	if i < 0 || s.counts[function] >= s.plan.Targets[i].Limit {
		return
	}
	now := s.c.nowLocked()
	if s.plan.MaxBytes > 0 && s.used >= s.plan.MaxBytes {
		s.sendLocked(domain.CaptureEvent{Kind: domain.CaptureSkipped, At: now, Function: function, Goroutine: g, Reason: domain.CaptureOverBudget})
		return
	}
	if len(s.events) == cap(s.events) {
		return // 受信側の処理が追いつかない。知らせる場所もないので捨てる。
	}
	s.counts[function]++
	s.used += s.c.DiskUsage
	s.c.seq++
	c := domain.Capture{
		ID: domain.CaptureID(fmt.Sprintf("fake-capture-%d", s.c.seq)), Component: s.process.Component, PID: s.process.PID,
		Function: function, Goroutine: g, At: now, Paused: time.Millisecond, DiskUsage: s.c.DiskUsage,
	}
	s.c.captures[c.ID] = stored{capture: c, goroutines: s.goroutinesAt(function, g)}
	s.sendLocked(domain.CaptureEvent{Kind: domain.CaptureTaken, At: now, Capture: c})
}

// goroutinesAt は、スナップショットに入る goroutine を返す。当たった goroutine のスタックの先頭には入口のフレームを足す。
func (s *session) goroutinesAt(function string, g domain.GoroutineID) map[domain.GoroutineID]Goroutine {
	out := map[domain.GoroutineID]Goroutine{}
	for _, x := range s.process.Goroutines {
		out[x.ID] = Goroutine{Goroutine: x.Goroutine, Stack: slices.Clone(x.Stack), Values: slices.Clone(x.Values), Refs: maps.Clone(x.Refs)}
	}
	entry := domain.Frame{Function: function}
	hit, ok := out[g]
	if !ok {
		hit = Goroutine{Goroutine: domain.Goroutine{ID: g, Current: entry}}
	}
	hit.Current = entry
	hit.Stack = append([]domain.Frame{entry}, hit.Stack...)
	hit.Values = append([]domain.FrameValues{{}}, hit.Values...)
	out[g] = hit
	return out
}

// sendLocked は、溢れていなければ送る。
func (s *session) sendLocked(e domain.CaptureEvent) {
	if s.closed {
		return
	}
	select {
	case s.events <- e:
	default:
	}
}

type view struct {
	mu         sync.Mutex
	goroutines map[domain.GoroutineID]Goroutine
	closed     bool
}

func (v *view) check() error {
	if v.closed {
		return fmt.Errorf("fake capturer: the capture is closed: %w", domain.ErrNotReady)
	}
	return nil
}

func (v *view) Goroutines(context.Context) ([]domain.Goroutine, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.check(); err != nil {
		return nil, err
	}
	out := make([]domain.Goroutine, 0, len(v.goroutines))
	for _, g := range v.goroutines {
		out = append(out, g.Goroutine)
	}
	slices.SortFunc(out, func(a, b domain.Goroutine) int { return int(a.ID - b.ID) })
	return out, nil
}

func (v *view) Stack(_ context.Context, id domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.check(); err != nil {
		return nil, nil, err
	}
	g, ok := v.goroutines[id]
	if !ok {
		return nil, nil, fmt.Errorf("fake capturer: goroutine %d: %w", id, domain.ErrNotFound)
	}
	frames, values := slices.Clone(g.Stack), slices.Clone(g.Values)
	if depth > 0 && depth < len(frames) {
		frames = frames[:depth]
		values = values[:min(depth, len(values))]
	}
	return frames, values, nil
}

func (v *view) LoadValue(_ context.Context, ref domain.ValueRef) (domain.Value, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.check(); err != nil {
		return domain.Value{}, err
	}
	for _, g := range v.goroutines {
		if val, ok := g.Refs[ref]; ok {
			return val, nil
		}
	}
	return domain.Value{}, fmt.Errorf("fake capturer: value %q: %w", ref, domain.ErrNotFound)
}

func (v *view) Close(context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.closed = true
	return nil
}
