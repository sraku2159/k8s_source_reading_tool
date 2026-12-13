// Package agent は、プロセスを置いた Box のエージェントにスナップショットを取らせる port.Captures の実装（バックエンドの側）。スナップショットは Box の
// データ置き場に置かれ、開くのも Box の中（docs/decisions/0019-detailed-functions.md の案G、0011 と同じ置き方）。
// domain.Process のコンポーネントで Box を選ぶ（docs/decisions/0006-runtime-topology.md の「決めたこと」の3と6）。
//
// スナップショットの目録の正は Box にある。この実装は、一覧で見たスナップショットの ID からどの Box にあるかだけを覚え、知らない ID は Box に一覧を
// 問い直して探す（取った直後のスナップショットも、バックエンドを起動し直したあとのスナップショットも、同じ道で開ける）。
package agent

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// bufferSize は、エージェントから受け取って、まだ読まれていない通知を溜める数。溢れたら捨てずにエージェントから
// 読むのを待つ（受け手が遅いときに取らないのは Box の中の実装で、domain.CaptureBusy で知らせる）。
const bufferSize = 64

// Captures は port.Captures を満たす。
type Captures struct {
	byName map[domain.ComponentName]boxagent.API

	mu sync.Mutex
	// owner は、スナップショットの ID から、そのスナップショットを置いた Box のエージェント。
	owner map[domain.CaptureID]boxagent.API
}

var _ port.Captures = (*Captures)(nil)

// New は、コンポーネントの名前から、それを置いた Box のエージェントを引く Captures を返す。
func New(agents map[domain.ComponentName]boxagent.API) *Captures {
	return &Captures{byName: maps.Clone(agents), owner: map[domain.CaptureID]boxagent.API{}}
}

// inComponent は、err を、コンポーネント c で起きた誤りとして包む。nil は nil のまま。
func inComponent(c domain.ComponentName, err error) error {
	if err == nil {
		return nil
	}
	return domain.ComponentError{Component: c, Err: err}
}

func (c *Captures) remember(id domain.CaptureID, a boxagent.API) {
	c.mu.Lock()
	c.owner[id] = a
	c.mu.Unlock()
}

// Capture は port.Capturer を満たす。
func (c *Captures) Capture(ctx context.Context, p domain.Process) (port.CaptureSession, error) {
	a, ok := c.byName[p.Component]
	if !ok {
		return nil, inComponent(p.Component, fmt.Errorf("agent captures: no box has component %q: %w", p.Component, domain.ErrNotFound))
	}
	id, err := a.AttachCapture(ctx, p)
	if err != nil {
		return nil, inComponent(p.Component, err)
	}
	// 流れは取り付けのあいだ読み続ける。Capture の ctx が終わっても止めない。
	streamCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	in, err := a.CaptureEvents(streamCtx, id)
	if err != nil {
		cancel()
		_ = a.DetachCapture(ctx, id)
		return nil, inComponent(p.Component, err)
	}
	s := &session{agent: a, component: p.Component, id: id, cancel: cancel, events: make(chan domain.CaptureEvent, bufferSize)}
	go func() {
		defer cancel()
		boxagent.Follow(streamCtx, in, s.events, func(ctx context.Context) (<-chan domain.CaptureEvent, error) {
			return a.CaptureEvents(ctx, id)
		}, s.isClosed)
	}()
	return s, nil
}

// List は port.CaptureStore を満たす。すべての Box のスナップショットを合わせ、入口に当たった時刻の古いものから順に返す。
func (c *Captures) List(ctx context.Context) ([]domain.Capture, error) {
	var out []domain.Capture
	for _, b := range c.boxes() {
		cs, err := b.agent.ListCaptures(ctx)
		if err != nil {
			return nil, inComponent(b.component, err)
		}
		for _, x := range cs {
			c.remember(x.ID, b.agent)
		}
		out = append(out, cs...)
	}
	slices.SortStableFunc(out, func(a, b domain.Capture) int { return a.At.Compare(b.At) })
	return out, nil
}

// box は、1つの Box のエージェントと、誤りを包むときに使うそのコンポーネント（名前の順で最初のもの）。
type box struct {
	agent     boxagent.API
	component domain.ComponentName
}

// boxes は、Box ごとに1つ、コンポーネントの名前の順で返す。同じエージェントに置いたコンポーネントは同じ Box。
func (c *Captures) boxes() []box {
	var out []box
	for _, name := range slices.Sorted(maps.Keys(c.byName)) {
		a := c.byName[name]
		if !slices.ContainsFunc(out, func(b box) bool { return b.agent == a }) {
			out = append(out, box{agent: a, component: name})
		}
	}
	return out
}

// find は、スナップショット id を置いた Box のエージェントを返す。覚えていなければ、Box に一覧を問い直す。
func (c *Captures) find(ctx context.Context, id domain.CaptureID) (boxagent.API, error) {
	c.mu.Lock()
	a, ok := c.owner[id]
	c.mu.Unlock()
	if ok {
		return a, nil
	}
	if _, err := c.List(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	a, ok = c.owner[id]
	c.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("agent captures: capture %q: %w", id, domain.ErrNotFound)
	}
	return a, nil
}

// Open は port.CaptureStore を満たす。
func (c *Captures) Open(ctx context.Context, id domain.CaptureID) (port.SnapshotView, error) {
	a, err := c.find(ctx, id)
	if err != nil {
		return nil, err
	}
	vid, err := a.OpenCapture(ctx, id)
	if err != nil {
		return nil, err
	}
	return boxagent.RemoteView(a, vid), nil
}

// Delete は port.CaptureStore を満たす。
func (c *Captures) Delete(ctx context.Context, id domain.CaptureID) error {
	a, err := c.find(ctx, id)
	if err != nil {
		return err
	}
	if err := a.DeleteCapture(ctx, id); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.owner, id)
	c.mu.Unlock()
	return nil
}

type session struct {
	agent     boxagent.API
	component domain.ComponentName
	id        boxagent.CaptureSessionID
	cancel    context.CancelFunc
	events    chan domain.CaptureEvent

	mu     sync.Mutex
	closed bool
}

func (s *session) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *session) SetPlan(ctx context.Context, plan domain.CapturePlan) error {
	if s.isClosed() {
		return fmt.Errorf("agent captures: session is closed: %w", domain.ErrNotReady)
	}
	return inComponent(s.component, s.agent.SetCapturePlan(ctx, s.id, plan))
}

func (s *session) Events() <-chan domain.CaptureEvent { return s.events }

// Close はエージェントに取り付けを外させる。外したあとに残った通知は、読み手が読み切るまで流し、それから Events を
// 閉じる。2回目以降は何もしない。
func (s *session) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	err := s.agent.DetachCapture(ctx, s.id)
	if err != nil {
		// 流れが閉じないことがあるので、待たずに閉じる。
		s.cancel()
	}
	return inComponent(s.component, err)
}
