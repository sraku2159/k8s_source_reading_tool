package forkcapture

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

type session struct {
	c       *Captures
	process domain.Process
	fs      ForkSession
	events  chan domain.CaptureEvent
	// work は、コアダンプを待つ当たり。容量が Config.Pending。
	work chan forksnap.Hit
	done sync.WaitGroup

	mu     sync.Mutex
	plan   domain.CapturePlan
	used   int64
	closed bool
}

func newSession(c *Captures, p domain.Process, fs ForkSession) *session {
	s := &session{c: c, process: p, fs: fs, events: make(chan domain.CaptureEvent, eventBuffer), work: make(chan forksnap.Hit, c.cfg.Pending)}
	s.done.Add(2)
	go s.receive()
	go s.dumpAll()
	go func() {
		s.done.Wait()
		c.detach(s)
		close(s.events)
	}()
	return s
}

// receive は当たりを受け取ってすぐ振り分ける（ヘルパーの列を詰まらせない）。コアダンプを待つ当たりが溢れたら、
// スナップショットを捨てて domain.CaptureBusy で知らせる。
func (s *session) receive() {
	defer s.done.Done()
	defer close(s.work)
	for h := range s.fs.Hits() {
		if h.Child == 0 {
			s.skip(h, domain.CaptureFailed, h.Err)
			continue
		}
		select {
		case s.work <- h:
		default:
			s.discard(h)
			s.skip(h, domain.CaptureBusy, nil)
		}
	}
}

// dumpAll は待たせた当たりを1つずつスナップショットにする。
func (s *session) dumpAll() {
	defer s.done.Done()
	for h := range s.work {
		s.dumpOne(h)
	}
}

func (s *session) dumpOne(h forksnap.Hit) {
	s.mu.Lock()
	planned := slices.ContainsFunc(s.plan.Targets, func(t domain.CaptureTarget) bool { return t.Function == h.Function })
	over := s.plan.MaxBytes > 0 && s.used >= s.plan.MaxBytes
	s.mu.Unlock()
	switch {
	case !planned:
		// 計画から外したあと、ヘルパーが int3 を戻す前に当たった分。知らせずに捨てる。
		s.discard(h)
		return
	case over:
		s.discard(h)
		s.skip(h, domain.CaptureOverBudget, nil)
		return
	}
	c := domain.Capture{
		ID: s.c.newID(s.process.Component, h.At), Component: s.process.Component, PID: s.process.PID,
		Function: h.Function, Goroutine: domain.GoroutineID(h.Goroutine), At: h.At.UTC().Round(0), Paused: h.Paused,
	}
	// 取り付けを外す途中でも、受け取ったスナップショットは置き切る。
	c, err := s.c.store(context.Background(), c, s.process.BinaryPath, h.Child)
	if err != nil {
		s.skip(h, domain.CaptureFailed, err)
		return
	}
	s.mu.Lock()
	s.used += c.DiskUsage
	s.mu.Unlock()
	s.send(domain.CaptureEvent{Kind: domain.CaptureTaken, At: s.c.cfg.Now(), Capture: c})
}

func (s *session) discard(h forksnap.Hit) {
	if h.Child != 0 {
		_ = s.c.cfg.Discard(h.Child)
	}
}

func (s *session) skip(h forksnap.Hit, reason domain.CaptureSkipReason, err error) {
	e := domain.CaptureEvent{Kind: domain.CaptureSkipped, At: s.c.cfg.Now(), Function: h.Function, Goroutine: domain.GoroutineID(h.Goroutine), Reason: reason}
	if err != nil {
		e.Err = err.Error()
	}
	s.send(e)
}

// send は、溢れていなければ送る。
func (s *session) send(e domain.CaptureEvent) {
	select {
	case s.events <- e:
	default:
	}
}

func (s *session) SetPlan(ctx context.Context, plan domain.CapturePlan) error {
	if err := plan.Validate(); err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("forkcapture: the session is closed: %w", domain.ErrNotReady)
	}
	targets := make([]forksnap.Target, len(plan.Targets))
	for i, t := range plan.Targets {
		targets[i] = forksnap.Target{Function: t.Function, Limit: t.Limit}
	}
	if err := s.fs.SetFunctions(ctx, targets); err != nil {
		return err
	}
	s.plan = domain.CapturePlan{Targets: slices.Clone(plan.Targets), MaxBytes: plan.MaxBytes}
	return nil
}

func (s *session) Events() <-chan domain.CaptureEvent { return s.events }

// Close は int3 を戻して外し、受け取っていたスナップショットを置き切ってから返す。2回目以降は何もしない。
func (s *session) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	err := s.fs.Close(ctx)
	s.done.Wait()
	s.c.detach(s)
	return err
}
