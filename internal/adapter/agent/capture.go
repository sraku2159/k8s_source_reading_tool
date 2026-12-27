package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// CaptureSessionID は、エージェントの中のスナップショットを取る仕組みのアタッチ（port.CaptureSession）を指す。
type CaptureSessionID string

// CaptureAPI は、詳しく記録する関数のスナップショット（docs/decisions/0019-detailed-functions.md の案G、port.Captures）を
// Box の中で取り、開く操作。スナップショットは Box のデータディレクトリに置き、開くのも Box の中で行う（スナップショットの 0011 と同じ形）。
//
// アタッチは、AttachTrace と同じく、エージェントが起動してまだ止めていないプロセスにだけできる。スナップショットの ID は、
// 実装がファイルの名前に使いうるので、1つのパスの要素（区切り、. と .. を含まない）でなければ
// domain.ErrInvalidArgument を返す。知らない ID には domain.ErrNotFound を返す。
type CaptureAPI interface {
	// AttachCapture は p にスナップショットを取る仕組みをアタッチし、その ID を返す。Config.Captures が nil なら domain.ErrNotReady、
	// 同じプロセスにアタッチしていれば domain.ErrAlreadyExists を返す。
	AttachCapture(ctx context.Context, p domain.Process) (CaptureSessionID, error)
	// SetCapturePlan は port.CaptureSession.SetPlan。
	SetCapturePlan(ctx context.Context, id CaptureSessionID, plan domain.CapturePlan) error
	// CaptureEvents は port.CaptureSession.Events のチャネルを返す。チャネルは DetachCapture で閉じる。
	CaptureEvents(ctx context.Context, id CaptureSessionID) (Feed[domain.CaptureEvent], error)
	// DetachCapture は port.CaptureSession.Close をして、ID を忘れる。取ったスナップショットは消さない。
	DetachCapture(ctx context.Context, id CaptureSessionID) error

	// ListCaptures は port.CaptureStore.List。
	ListCaptures(ctx context.Context) ([]domain.Capture, error)
	// OpenCapture は、スナップショット id を開き、開いたダンプの ID を返す。読むのと閉じるのは SnapshotViewAPI の
	// SnapshotGoroutines、SnapshotStack、SnapshotLoadValue、CloseSnapshot で行う。
	OpenCapture(ctx context.Context, id domain.CaptureID) (SnapshotViewID, error)
	// DeleteCapture は port.CaptureStore.Delete。
	DeleteCapture(ctx context.Context, id domain.CaptureID) error
}

var _ CaptureAPI = (*Agent)(nil)

// PausableCaptures は、アタッチしたまま、スナップショットを取るのを止めたり再開したりできる port.Captures。
//
// ptrace は1つのプロセスに1つしか付けられない。fork でスナップショットを取る実装（forkcapture）はプロセスに ptrace を
// 付けるので、デバッガ（Delve）を同じプロセスに付けるあいだは、その実装の ptrace を外しておく必要がある。エージェントは、
// Captures がこの interface を満たすとき、AttachDebug の前と、スナップショットのために止める（FreezeForSnapshot、
// gcore も ptrace を付ける）前に、同じプロセスのアタッチを止め（Pause）、デバッガを外し、プロセスを動かして、
// ほかに ptrace を付けるものがなくなったら再開する（Resume）。デバッガを付けているか止めているプロセスに
// AttachCapture したときは、止めた状態でアタッチする（CapturePaused）。満たさない実装では、何もしない
// （ptrace は実装どうしの取り合いになる）。
type PausableCaptures interface {
	port.Captures
	// CapturePaused は、Capture と同じくアタッチするが、止めた状態で始める（Resume するまでスナップショットを取らない）。
	// 返すアタッチは PausableCaptureSession を満たす。
	CapturePaused(ctx context.Context, p domain.Process) (port.CaptureSession, error)
}

// PausableCaptureSession は、止めたり再開したりできる port.CaptureSession。止めているあいだの SetPlan は、
// 再開したときに使う計画として覚える。
type PausableCaptureSession interface {
	port.CaptureSession
	// Pause は、プロセスに付けた ptrace を外し、スナップショットを取るのを止める。止めていれば何もしない。
	Pause(ctx context.Context) error
	// Resume は、ptrace を付け直し、スナップショットを取るのを再開する。止めていなければ何もしない。失敗したら止めたまま。
	Resume(ctx context.Context) error
}

// captures は、Box の中のスナップショットを取る仕組みの実装と、そのアタッチ。
type captures struct {
	impl     port.Captures
	sessions *registry[CaptureSessionID, captureEntry]
}

// captureEntry は、アタッチと、アタッチしたプロセスの PID。
type captureEntry struct {
	session port.CaptureSession
	pid     int
}

func newCaptures(impl port.Captures) *captures {
	return &captures{impl: impl, sessions: newRegistry[CaptureSessionID, captureEntry]("capture session")}
}

func (c *captures) ready() error {
	if c.impl == nil {
		return fmt.Errorf("agent: no captures in this box: %w", domain.ErrNotReady)
	}
	return nil
}

func (c *captures) session(id CaptureSessionID) (port.CaptureSession, error) {
	e, err := c.sessions.get(id)
	return e.session, err
}

// pausable は、プロセス pid のアタッチのうち、止めたり再開したりできるものを返す。
func (c *captures) pausable(pid int) []PausableCaptureSession {
	var out []PausableCaptureSession
	for _, e := range c.sessions.filter(func(e captureEntry) bool { return e.pid == pid }) {
		if s, ok := e.session.(PausableCaptureSession); ok {
			out = append(out, s)
		}
	}
	return out
}

// pause は、プロセス pid のアタッチを止める。1つでも止められなければ、止めたものを再開してエラーを返す。
func (c *captures) pause(ctx context.Context, pid int) error {
	sessions := c.pausable(pid)
	for i, s := range sessions {
		if err := s.Pause(ctx); err != nil {
			return errors.Join(fmt.Errorf("agent: pause captures in process %d: %w", pid, err), resumeAll(ctx, sessions[:i]))
		}
	}
	return nil
}

// resume は、プロセス pid のアタッチを再開する。
func (c *captures) resume(ctx context.Context, pid int) error {
	if err := resumeAll(ctx, c.pausable(pid)); err != nil {
		return fmt.Errorf("agent: resume captures in process %d: %w", pid, err)
	}
	return nil
}

func resumeAll(ctx context.Context, sessions []PausableCaptureSession) error {
	var errs []error
	for _, s := range sessions {
		errs = append(errs, s.Resume(ctx))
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
	// デバッガのアタッチと順番に行う（デバッガを付けたかどうかを見てからアタッチするまでのあいだに、付け外しされないように）。
	a.ptrace.Lock()
	defer a.ptrace.Unlock()
	capture := c.impl.Capture
	if pc, ok := c.impl.(PausableCaptures); ok && a.ptraceInUse(p.PID) {
		capture = pc.CapturePaused
	}
	s, err := capture(ctx, p)
	if err != nil {
		return "", err
	}
	return keep(ctx, c.sessions.add(captureEntry{session: s, pid: p.PID}), func(ctx context.Context, id CaptureSessionID) error {
		discardEvents(s)
		return a.DetachCapture(ctx, id)
	})
}

// discardEvents は、読み手がもういない s の残りの通知を、s が閉じるまで読んで捨てる。通知は、対象を待たせないように上限なしで溜まり
// （forkcapture）、読まれるまで残るため。外す直前に呼ぶ。追跡と接続の観測、デバッガは、溜める数に上限があり、読まれなくても終わる。
func discardEvents(s port.CaptureSession) {
	go func() {
		for range s.Events() {
		}
	}()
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
func (a *Agent) CaptureEvents(_ context.Context, id CaptureSessionID) (Feed[domain.CaptureEvent], error) {
	s, err := a.caps.session(id)
	if err != nil {
		return Feed[domain.CaptureEvent]{}, err
	}
	return Feed[domain.CaptureEvent]{C: s.Events()}, nil
}

// DetachCapture は CaptureAPI を満たす。
func (a *Agent) DetachCapture(ctx context.Context, id CaptureSessionID) error {
	e, err := a.caps.sessions.take(id)
	if err != nil {
		return err
	}
	return e.session.Close(ctx)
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
	return a.snap.views.add(v), nil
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
