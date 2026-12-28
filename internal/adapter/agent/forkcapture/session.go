package forkcapture

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/internal/queue"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// session は、1つのプロセスへのアタッチ。Delve を付けるあいだは Pause でヘルパーを外し（ptrace は1つのプロセスに
// 1つだけ）、Resume で付け直す。止めているあいだに当たっても、スナップショットは取らない。
//
// 終わるのは、Close したときと、付けているヘルパーが自分で終わったとき（プロセスが終わったか、ヘルパーが思いがけず終わった）。
// 終わったあとは ptrace を付けていないので、Pause と Resume は何もしない。
type session struct {
	c       *Captures
	process domain.Process
	events  *queue.Queue[domain.CaptureEvent]
	// work は、コアダンプを待つ当たり。容量が Config.Pending。
	work chan forksnap.Hit
	done sync.WaitGroup
	// next は、Resume で付け直したヘルパー。stop は Close で閉じる。drained は、receive が1つのヘルパーの当たりを
	// 読み終えるたびに知らせる（Pause は、読み終えてから返す）。
	next    chan ForkSession
	stop    chan struct{}
	drained chan struct{}

	// switching は、ヘルパーを付け替える操作（SetPlan、Pause、Resume、Close）を1つずつにする。
	switching sync.Mutex

	mu   sync.Mutex
	fs   ForkSession // 止めているあいだは nil
	plan domain.CapturePlan
	used int64
	// forked は、関数ごとに作らせたスナップショットの数（アタッチのあいだの合計）。base は、いまのヘルパーを
	// 付けたときの forked（ヘルパーは付けてからの数を数えるので、上限からこの分を引いて渡す）。
	forked map[string]int
	base   map[string]int
	paused bool
	// closed は、終わったこと（Close したか、ヘルパーが自分で終わった）。
	closed bool
}

// newSession はアタッチを返す。fs が nil なら、止めた状態で始める（Delve が付いているプロセス）。
func newSession(c *Captures, p domain.Process, fs ForkSession) *session {
	s := &session{
		c: c, process: p, events: queue.New[domain.CaptureEvent](), work: make(chan forksnap.Hit, c.cfg.Pending),
		next: make(chan ForkSession, 1), stop: make(chan struct{}), drained: make(chan struct{}, 1),
		fs: fs, forked: map[string]int{}, base: map[string]int{}, paused: fs == nil,
	}
	s.done.Add(2)
	go s.receive(fs)
	go s.dumpAll()
	go func() {
		s.done.Wait()
		c.detach(s)
		s.events.Close()
	}()
	if fs == nil {
		s.send(domain.CaptureEvent{Kind: domain.CapturePaused, At: c.cfg.Now()})
	}
	return s
}

// receive は、ヘルパーごとに当たりを読む。
func (s *session) receive(fs ForkSession) {
	defer s.done.Done()
	defer close(s.work)
	for ok := true; ok; fs, ok = s.nextFork(fs) {
		if fs == nil {
			continue
		}
		s.receiveFrom(fs)
		select {
		case s.drained <- struct{}{}:
		default:
		}
	}
}

// nextFork は、cur の当たりを読み終えたあとに読むヘルパーを返す。止めているか、Resume で別のヘルパーを付けた
// なら（付けたのが receive の始まりより先でも）、それを待つ。Close したあとでも、付け直したヘルパーが残って
// いれば返す（その当たりも置き切る）。そうでなければ（cur が自分で終わった、Close した）、アタッチを終えて false を返す。
func (s *session) nextFork(cur ForkSession) (ForkSession, bool) {
	s.mu.Lock()
	closed := s.closed
	if !closed && !s.paused && s.fs == cur {
		// Pause と Resume が、もういないヘルパーを付け外ししたり、読まれない当たりを作らせたりしないよう、ここで終わりを決める。
		s.closed, s.fs = true, nil
		left := forkTargets(s.plan, s.forked)
		s.mu.Unlock()
		s.lost(left, cur.Err())
		return nil, false
	}
	s.mu.Unlock()
	if !closed {
		select {
		case fs := <-s.next:
			return fs, true
		case <-s.stop:
		}
	}
	select {
	case fs := <-s.next:
		return fs, true
	default:
		return nil, false
	}
}

// lost は、ヘルパーが思いがけず終わったとき、取るはずだった関数 left ごとに、取れないことを知らせる（何も知らせないと、入口に
// 当たらなかったように見える）。プロセスが終わったとき（forksnap.ErrClosed）は、取るものがないので知らせない。
func (s *session) lost(left []forksnap.Target, err error) {
	if err == nil || errors.Is(err, forksnap.ErrClosed) {
		return
	}
	for _, t := range left {
		s.skip(forksnap.Hit{Function: t.Function}, domain.CaptureFailed, err)
	}
}

// receiveFrom は当たりを受け取ってすぐ振り分ける（ヘルパーの列を詰まらせない）。コアダンプを待つ当たりが溢れたら、
// スナップショットを捨てて domain.CaptureBusy で知らせる。エラーのある当たりは、子プロセスがあっても中身を読めないので、捨てて
// domain.CaptureFailed で知らせる。
func (s *session) receiveFrom(fs ForkSession) {
	for h := range fs.Hits() {
		if h.Child != 0 {
			s.mu.Lock()
			s.forked[h.Function]++
			s.mu.Unlock()
		}
		if h.Child == 0 || h.Err != nil {
			s.discard(h)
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
	// デタッチする途中でも、受け取ったスナップショットは置き切る。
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

// send は、受信側を待たずに知らせる（待つと、コアダンプが止まる）。終わったあとは何もしない。
func (s *session) send(e domain.CaptureEvent) { s.events.Push(e) }

func (s *session) SetPlan(ctx context.Context, plan domain.CapturePlan) error {
	if err := plan.Validate(); err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	s.switching.Lock()
	defer s.switching.Unlock()
	s.mu.Lock()
	closed, fs, base := s.closed, s.fs, s.base
	s.mu.Unlock()
	if closed {
		return fmt.Errorf("forkcapture: the session is closed: %w", domain.ErrNotReady)
	}
	if fs != nil {
		if err := fs.SetFunctions(ctx, forkTargets(plan, base)); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.plan = domain.CapturePlan{Targets: slices.Clone(plan.Targets), MaxBytes: plan.MaxBytes}
	s.mu.Unlock()
	return nil
}

// forkTargets は、計画をヘルパーに渡す関数と上限にする。上限から base（ヘルパーを付ける前に作らせた数）を引き、
// 残りのない関数は渡さない。
func forkTargets(plan domain.CapturePlan, base map[string]int) []forksnap.Target {
	out := make([]forksnap.Target, 0, len(plan.Targets))
	for _, t := range plan.Targets {
		if left := t.Limit - base[t.Function]; left > 0 {
			out = append(out, forksnap.Target{Function: t.Function, Limit: left})
		}
	}
	return out
}

// Pause は、ヘルパーを外して（int3 を戻して ptrace を外す）スナップショットを取るのを止め、domain.CapturePaused で
// 知らせる。外したヘルパーの当たりを読み終えてから返す。止めているか、もう終わっていれば何もしない。ヘルパーが思いがけず終わって
// いても、ptrace は外れているので、エラーにしない（エラーにすると、呼ぶ側がデバッガを付けられない）。
func (s *session) Pause(ctx context.Context) error {
	s.switching.Lock()
	defer s.switching.Unlock()
	s.mu.Lock()
	if s.closed || s.paused {
		s.mu.Unlock()
		return nil
	}
	fs := s.fs
	s.fs, s.paused = nil, true
	s.mu.Unlock()
	if err := fs.Close(ctx); err != nil && !errors.Is(err, forksnap.ErrClosed) {
		s.c.report(fmt.Errorf("forkcapture: pause captures of %s (PID %d): %w", s.process.Component, s.process.PID, err))
	}
	s.send(domain.CaptureEvent{Kind: domain.CapturePaused, At: s.c.cfg.Now()})
	select {
	case <-s.drained:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Resume は、ヘルパーを付け直して、いまの計画の残りの数だけスナップショットを取るのを再開し、domain.CaptureResumed
// で知らせる。付け直せなければ、止めたままエラーを返す（プロセスが終わっていれば domain.ErrNotFound）。止めて
// いないか、もう終わっていれば何もしない。
func (s *session) Resume(ctx context.Context) error {
	s.switching.Lock()
	defer s.switching.Unlock()
	s.mu.Lock()
	if s.closed || !s.paused {
		s.mu.Unlock()
		return nil
	}
	plan, base := s.plan, maps.Clone(s.forked)
	s.mu.Unlock()
	fs, err := s.c.cfg.Forker.Fork(ctx, s.process)
	if err != nil {
		return err
	}
	if err := fs.SetFunctions(ctx, forkTargets(plan, base)); err != nil {
		// 使わないヘルパーの当たりは receive に渡らないので、ここで捨てる（子プロセスを残さない）。
		err = errors.Join(err, fs.Close(ctx))
		for h := range fs.Hits() {
			s.discard(h)
		}
		return err
	}
	s.mu.Lock()
	s.fs, s.base, s.paused = fs, base, false
	s.mu.Unlock()
	s.next <- fs
	s.send(domain.CaptureEvent{Kind: domain.CaptureResumed, At: s.c.cfg.Now()})
	return nil
}

func (s *session) Events() <-chan domain.CaptureEvent { return s.events.Out() }

// Close は int3 を戻して外し、受け取っていたスナップショットを置き切ってから返す。もう終わっていれば、置き切るのを待つだけ。
func (s *session) Close(ctx context.Context) error {
	s.switching.Lock()
	defer s.switching.Unlock()
	s.mu.Lock()
	ended, fs := s.closed, s.fs
	s.closed, s.fs = true, nil
	s.mu.Unlock()
	if !ended {
		close(s.stop)
	}
	var err error
	if fs != nil {
		err = fs.Close(ctx)
	}
	s.done.Wait()
	s.c.detach(s)
	return err
}
