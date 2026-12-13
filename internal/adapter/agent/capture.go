package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// CaptureSessionID は、エージェントの中のスナップショットを取る仕組みの取り付け（port.CaptureSession）を指す。
type CaptureSessionID string

// CaptureAPI は、詳しく記録する関数のスナップショット（docs/decisions/0019-detailed-functions.md の案G、port.Captures）を
// 箱の中で取り、開く操作。スナップショットは箱のデータ置き場に置き、開くのも箱の中で行う（スナップショットの 0011 と同じ形）。
//
// 取り付けは、AttachTrace と同じく、エージェントが起動してまだ止めていないプロセスにだけできる。スナップショットの ID は、
// 実装がファイルの名前に使いうるので、1つのパスの要素（区切り、. と .. を含まない）でなければ
// domain.ErrInvalidArgument を返す。知らない ID には domain.ErrNotFound を返す。
type CaptureAPI interface {
	// AttachCapture は p にスナップショットを取る仕組みを取り付け、その ID を返す。Config.Captures が nil なら domain.ErrNotReady、
	// 同じプロセスに取り付けていれば domain.ErrAlreadyExists を返す。
	AttachCapture(ctx context.Context, p domain.Process) (CaptureSessionID, error)
	// SetCapturePlan は port.CaptureSession.SetPlan。
	SetCapturePlan(ctx context.Context, id CaptureSessionID, plan domain.CapturePlan) error
	// CaptureEvents は port.CaptureSession.Events のチャネルを返す。チャネルは DetachCapture で閉じる。
	CaptureEvents(ctx context.Context, id CaptureSessionID) (<-chan domain.CaptureEvent, error)
	// DetachCapture は port.CaptureSession.Close をして、ID を忘れる。取ったスナップショットは消さない。
	DetachCapture(ctx context.Context, id CaptureSessionID) error

	// ListCaptures は port.CaptureStore.List。
	ListCaptures(ctx context.Context) ([]domain.Capture, error)
	// OpenCapture は、スナップショット id を開き、開いたダンプの ID を返す。読むのと閉じるのは SnapshotAPI の
	// SnapshotGoroutines、SnapshotStack、SnapshotLoadValue、CloseSnapshot で行う。
	OpenCapture(ctx context.Context, id domain.CaptureID) (SnapshotViewID, error)
	// DeleteCapture は port.CaptureStore.Delete。
	DeleteCapture(ctx context.Context, id domain.CaptureID) error
}

var _ CaptureAPI = (*Agent)(nil)

// captures は、箱の中のスナップショットを取る仕組みの取り付け。Agent.mu とは別の鍵で守る。
type captures struct {
	impl port.Captures

	mu       sync.Mutex
	sessions map[CaptureSessionID]port.CaptureSession
}

func newCaptures(impl port.Captures) *captures {
	return &captures{impl: impl, sessions: map[CaptureSessionID]port.CaptureSession{}}
}

func (c *captures) ready() error {
	if c.impl == nil {
		return fmt.Errorf("agent: no captures in this box: %w", domain.ErrNotReady)
	}
	return nil
}

func (c *captures) session(id CaptureSessionID) (port.CaptureSession, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.sessions[id]
	if !ok {
		return nil, fmt.Errorf("agent: capture session %q: %w", id, domain.ErrNotFound)
	}
	return s, nil
}

func (c *captures) close(ctx context.Context) error {
	c.mu.Lock()
	sessions := c.sessions
	c.sessions = map[CaptureSessionID]port.CaptureSession{}
	c.mu.Unlock()
	var errs []error
	for _, s := range sessions {
		errs = append(errs, s.Close(ctx))
	}
	return errors.Join(errs...)
}

// AttachCapture は CaptureAPI を満たす。
func (a *Agent) AttachCapture(ctx context.Context, p domain.Process) (CaptureSessionID, error) {
	c := a.caps
	if err := c.ready(); err != nil {
		return "", err
	}
	p, err := a.attachable(ctx, p)
	if err != nil {
		return "", err
	}
	s, err := c.impl.Capture(ctx, p)
	if err != nil {
		return "", err
	}
	id := CaptureSessionID(newID())
	c.mu.Lock()
	c.sessions[id] = s
	c.mu.Unlock()
	return id, nil
}

// SetCapturePlan は CaptureAPI を満たす。
func (a *Agent) SetCapturePlan(ctx context.Context, id CaptureSessionID, plan domain.CapturePlan) error {
	s, err := a.caps.session(id)
	if err != nil {
		return err
	}
	return s.SetPlan(ctx, plan)
}

// CaptureEvents は CaptureAPI を満たす。
func (a *Agent) CaptureEvents(_ context.Context, id CaptureSessionID) (<-chan domain.CaptureEvent, error) {
	s, err := a.caps.session(id)
	if err != nil {
		return nil, err
	}
	return s.Events(), nil
}

// DetachCapture は CaptureAPI を満たす。
func (a *Agent) DetachCapture(ctx context.Context, id CaptureSessionID) error {
	c := a.caps
	c.mu.Lock()
	s, ok := c.sessions[id]
	delete(c.sessions, id)
	c.mu.Unlock()
	if !ok {
		return fmt.Errorf("agent: capture session %q: %w", id, domain.ErrNotFound)
	}
	return s.Close(ctx)
}

// ListCaptures は CaptureAPI を満たす。
func (a *Agent) ListCaptures(ctx context.Context) ([]domain.Capture, error) {
	if err := a.caps.ready(); err != nil {
		return nil, err
	}
	return a.caps.impl.List(ctx)
}

// OpenCapture は CaptureAPI を満たす。開いたものはスナップショットの開いたダンプと同じ表に置く。
func (a *Agent) OpenCapture(ctx context.Context, id domain.CaptureID) (SnapshotViewID, error) {
	if err := a.caps.ready(); err != nil {
		return "", err
	}
	if err := pathElement("capture ID", string(id)); err != nil {
		return "", err
	}
	v, err := a.caps.impl.Open(ctx, id)
	if err != nil {
		return "", err
	}
	return a.snap.addView(v), nil
}

// DeleteCapture は CaptureAPI を満たす。
func (a *Agent) DeleteCapture(ctx context.Context, id domain.CaptureID) error {
	if err := a.caps.ready(); err != nil {
		return err
	}
	if err := pathElement("capture ID", string(id)); err != nil {
		return err
	}
	return a.caps.impl.Delete(ctx, id)
}
