// Package agent は、プロセスを置いた Box のエージェントにスナップショットを取らせる port.Captures の実装（バックエンドの側）。スナップショットは Box の
// データディレクトリに置かれ、開くのも Box の中（docs/decisions/0019-detailed-functions.md の案G、0011 と同じ置き方）。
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
	"time"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// bufferSize は、エージェントから受け取って、まだ読まれていない通知を溜める数（boxagent.Attachment）。受信側が遅いときに
// 取らないのは Box の中の実装で、domain.CaptureBusy で知らせる。
const bufferSize = 64

// detachTimeout は、エージェントがアタッチを外すのを待つ上限。外すときは、もう取ったスナップショット（多くて forkcapture.DefaultPending
// と1つ）の保存を待つ。1つは1秒もかからない（docs/decisions/0019-detailed-functions.md）。
const detachTimeout = 2 * time.Minute

// Agent は、Captures が使うエージェントの操作。取ったスナップショットは CaptureAPI で開き、SnapshotViewAPI で読む。
type Agent interface {
	boxagent.CaptureAPI
	boxagent.SnapshotViewAPI
}

// Captures は port.Captures を満たす。
type Captures struct {
	byName map[domain.ComponentName]Agent

	mu sync.Mutex
	// owner は、スナップショットの ID から、そのスナップショットを置いた Box のエージェント。
	owner map[domain.CaptureID]Agent
}

var _ port.Captures = (*Captures)(nil)

// New は、コンポーネントの名前から、それを置いた Box のエージェントを引く Captures を返す。
func New[A Agent](agents map[domain.ComponentName]A) *Captures {
	byName := make(map[domain.ComponentName]Agent, len(agents))
	for c, a := range agents {
		byName[c] = a
	}
	return &Captures{byName: byName, owner: map[domain.CaptureID]Agent{}}
}

func (c *Captures) remember(id domain.CaptureID, a Agent) {
	c.mu.Lock()
	c.owner[id] = a
	c.mu.Unlock()
}

// Capture は port.Capturer を満たす。
func (c *Captures) Capture(ctx context.Context, p domain.Process) (port.CaptureSession, error) {
	a, ok := c.byName[p.Component]
	if !ok {
		return nil, boxagent.InComponent(p.Component, fmt.Errorf("agent captures: no box has component %q: %w", p.Component, domain.ErrNotFound))
	}
	id, err := a.AttachCapture(ctx, p)
	if err != nil {
		return nil, boxagent.InComponent(p.Component, err)
	}
	stream, err := boxagent.OpenStream(ctx, boxagent.Attachment[domain.CaptureEvent]{
		Open:          func(ctx context.Context) (boxagent.Feed[domain.CaptureEvent], error) { return a.CaptureEvents(ctx, id) },
		Detach:        func(ctx context.Context) error { return a.DetachCapture(ctx, id) },
		Buffer:        bufferSize,
		DetachTimeout: detachTimeout,
	})
	if err != nil {
		return nil, boxagent.InComponent(p.Component, err)
	}
	return &session{agent: a, component: p.Component, id: id, stream: stream}, nil
}

// List は port.CaptureStore を満たす。すべての Box のスナップショットを合わせ、入口に当たった時刻の古いものから順に返す。
// 目録を読めないものは、どのコンポーネントのコンテナにあるかを理由に付けて、まとめて返す。
func (c *Captures) List(ctx context.Context) ([]domain.Capture, error) {
	var out []domain.Capture
	var unreadable []domain.Unreadable
	for _, b := range c.boxes() {
		cs, broken, err := domain.SplitUnreadable(b.agent.ListCaptures(ctx))
		if err != nil {
			return nil, boxagent.InComponent(b.component, err)
		}
		for _, x := range cs {
			c.remember(x.ID, b.agent)
		}
		for _, u := range broken {
			c.remember(domain.CaptureID(u.ID), b.agent)
			u.Err = boxagent.InComponent(b.component, u.Err)
			unreadable = append(unreadable, u)
		}
		out = append(out, cs...)
	}
	slices.SortStableFunc(out, func(a, b domain.Capture) int { return a.At.Compare(b.At) })
	return out, domain.NewUnreadableError(unreadable)
}

// box は、1つの Box のエージェントと、エラーを包むときに使うそのコンポーネント（名前の順で最初のもの）。
type box struct {
	agent     Agent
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
func (c *Captures) find(ctx context.Context, id domain.CaptureID) (Agent, error) {
	c.mu.Lock()
	a, ok := c.owner[id]
	c.mu.Unlock()
	if ok {
		return a, nil
	}
	if _, _, err := domain.SplitUnreadable(c.List(ctx)); err != nil {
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
	agent     Agent
	component domain.ComponentName
	id        boxagent.CaptureSessionID
	stream    *boxagent.Stream[domain.CaptureEvent]
}

func (s *session) SetPlan(ctx context.Context, plan domain.CapturePlan) error {
	if s.stream.Detached() {
		return fmt.Errorf("agent captures: session is closed: %w", domain.ErrNotReady)
	}
	return boxagent.InComponent(s.component, s.agent.SetCapturePlan(ctx, s.id, plan))
}

func (s *session) Events() <-chan domain.CaptureEvent { return s.stream.Events() }

// Close は port.CaptureSession を満たす。
func (s *session) Close(ctx context.Context) error {
	return boxagent.InComponent(s.component, s.stream.Detach(ctx))
}
