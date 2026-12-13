package usecase

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// デフォルトの値。
const (
	// DefaultLostLogGrace は、終了コード1で終わったあと、リーダーを失ったログの行が届くのを待つ時間。
	// 状態の変化とログは別々に届くので、ログが少し遅れても見分けられるようにする。
	DefaultLostLogGrace = 2 * time.Second
	// DefaultRestartLimit と DefaultRestartWindow は、1つのコンポーネントを起動し直す回数の上限。
	// DefaultRestartWindow のあいだに DefaultRestartLimit 回起動し直したら、それ以上は起動し直さない
	// （起動してすぐリーダーを失うことを繰り返すのを止める）。
	DefaultRestartLimit  = 3
	DefaultRestartWindow = time.Minute
)

// ErrRestartLimit は、起動し直す回数の上限に達したので、リーダーを失ったコンポーネントを起動し直さなかったこと。
var ErrRestartLimit = errors.New("too many restarts after losing leadership")

// ComponentRestarter は、1つのコンポーネントを、ビルドし直さずに起動し直すもの。*Cluster が満たす。
type ComponentRestarter interface {
	RestartComponent(ctx context.Context, name domain.ComponentName) (domain.Process, error)
}

// RestartListener は、記録の途中に起動し直したことを受け取るもの。*Tracing が満たす。
type RestartListener interface {
	Restarted(ctx context.Context, target Target, mark domain.RestartMark) error
}

// LeaderLossConfig は LeaderLoss を組み立てる入力。
type LeaderLossConfig struct {
	Catalog   port.ComponentCatalog
	Processes port.ProcessSupervisor
	Logs      port.LogSource
	Restarter ComponentRestarter
	// Targets は、起動し直したあとの追跡の対象（新しいプロセス）を引くもの。*Cluster が満たす。
	Targets TargetSource
	// Tracing は、起動し直したことを記録の途中のトレースに伝える先。nil なら伝えない。
	Tracing RestartListener
	// OnError は、起動し直すのに失敗したときや、上限（ErrRestartLimit）で起動し直さなかったときに呼ぶ。
	// nil なら呼ばない。Watch が始めた goroutine から呼ぶので、長く止めない。
	OnError func(error)
	// Now は今の時刻を返す。nil なら time.Now。
	Now func() time.Time
	// LostLogGrace は DefaultLostLogGrace の代わり。0 ならデフォルト。
	LostLogGrace time.Duration
	// RestartLimit と RestartWindow は DefaultRestartLimit と DefaultRestartWindow の代わり。0 ならデフォルト。
	RestartLimit  int
	RestartWindow time.Duration
}

// LeaderLoss は、leader election に加わるコンポーネント（domain.ComponentDefinition.LeaderElection）が、
// Delve で止めているあいだにリーダーを失って自分で終わったのを見つけ、起動し直して、記録の途中のトレースに
// マークを残すユースケース（docs/experiments/0005-breakpoint-lease.md の「実機で試したあとに選んだ案」の案C、#124）。
//
// リーダーを失って終わったとみなすのは、終了コード1で終わり（domain.StateChange.Exit）、そのプロセスを起動して
// から（initializing の変化の時刻より後に）、動いているあいだのログに LeaderElection.LostLog を含む行が出たとき。
// ログの行が終わった知らせより遅れて届くときは、LostLogGrace まで待つ。起動し直すと、Cluster が追跡の対象を
// 新しいプロセスに替える（ブレークポイントは Breakpoints.Follow が置き直す）。
type LeaderLoss struct {
	catalog   port.ComponentCatalog
	processes port.ProcessSupervisor
	logs      port.LogSource
	restarter ComponentRestarter
	targets   TargetSource
	tracing   RestartListener
	onError   func(error)
	now       func() time.Time
	grace     time.Duration
	limit     int
	window    time.Duration
}

// NewLeaderLoss は LeaderLoss を組み立てる。Catalog、Processes、Logs、Restarter、Targets のどれかがなければ
// 誤りを返す。
func NewLeaderLoss(cfg LeaderLossConfig) (*LeaderLoss, error) {
	var missing []string
	for _, p := range []struct {
		name string
		set  bool
	}{
		{"Catalog", cfg.Catalog != nil},
		{"Processes", cfg.Processes != nil},
		{"Logs", cfg.Logs != nil},
		{"Restarter", cfg.Restarter != nil},
		{"Targets", cfg.Targets != nil},
	} {
		if !p.set {
			missing = append(missing, p.name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("leader loss: missing %s", strings.Join(missing, ", "))
	}
	l := &LeaderLoss{
		catalog:   cfg.Catalog,
		processes: cfg.Processes,
		logs:      cfg.Logs,
		restarter: cfg.Restarter,
		targets:   cfg.Targets,
		tracing:   cfg.Tracing,
		onError:   cfg.OnError,
		now:       cfg.Now,
		grace:     cfg.LostLogGrace,
		limit:     cfg.RestartLimit,
		window:    cfg.RestartWindow,
	}
	if l.onError == nil {
		l.onError = func(error) {}
	}
	if l.now == nil {
		l.now = time.Now
	}
	if l.grace == 0 {
		l.grace = DefaultLostLogGrace
	}
	if l.limit == 0 {
		l.limit = DefaultRestartLimit
	}
	if l.window == 0 {
		l.window = DefaultRestartWindow
	}
	return l, nil
}

// leaderRun は、1つのコンポーネントについて、リーダーを失ったかを見分けるのに覚えておくこと。
type leaderRun struct {
	lostLog string
	// started は、最後に起動を始めた時刻（initializing の変化の時刻）。
	started time.Time
	// lost は、最後に LostLog を含むログの行が出た時刻。
	lost time.Time
	// exited は、終了コード1で終わり、まだリーダーを失ったと見分けていなければ、終わった知らせを受けた時刻
	// （Now）。それ以外はゼロ値。
	exited time.Time
	// restarting は、起動し直している途中か。途中に終わったら、起動し直し終えてから見分ける。
	restarting bool
	// restarts は、起動し直した時刻（Now）。上限を数えるのに使う。
	restarts []time.Time
}

// lostLeadership は、終了コード1で終わったのが、そのプロセスがリーダーを失ったからかを返す。
func (r leaderRun) lostLeadership() bool {
	return !r.exited.IsZero() && !r.lost.IsZero() && !r.lost.Before(r.started)
}

// withState は、状態の変化 c を受けたあとの r を返す。
func (r leaderRun) withState(c domain.StateChange, now time.Time) leaderRun {
	switch {
	case c.State == domain.StateInitializing:
		r.started, r.exited = c.Time, time.Time{}
	case c.State == domain.StateFailed && c.Exit != nil && c.Exit.Code == 1:
		r.exited = now
	case c.State == domain.StateRunning, c.State == domain.StateStopped:
		r.exited = time.Time{}
	}
	return r
}

// withLog は、動いているあいだのログの行 line を受けたあとの r を返す。
func (r leaderRun) withLog(line domain.LogLine) leaderRun {
	if strings.Contains(strings.ToLower(line.Text), strings.ToLower(r.lostLog)) && line.Time.After(r.lost) {
		r.lost = line.Time
	}
	return r
}

// allowRestart は、now に起動し直してよいか（上限に達していないか）と、窓の外の記録を捨てた r を返す。
func (r leaderRun) allowRestart(now time.Time, limit int, window time.Duration) (leaderRun, bool) {
	kept := r.restarts[:0:0]
	for _, at := range r.restarts {
		if now.Sub(at) < window {
			kept = append(kept, at)
		}
	}
	r.restarts = kept
	return r, len(kept) < limit
}

// componentLog は、どのコンポーネントのログの行か。
type componentLog struct {
	name domain.ComponentName
	line domain.LogLine
}

// restartDone は、起動し直した結果。
type restartDone struct {
	name domain.ComponentName
	err  error
}

// Watch は、leader election に加わるコンポーネントを見張り始める。定義を読み、状態の変化と動いているあいだの
// ログを購読してから戻るので、戻ったあとに終わったコンポーネントは取りこぼさない。見張りを始められなければ
// （定義、状態、ログを読めなければ）誤りを返す。ctx が終わるまで見張りを続け、終わったら返すチャネルを閉じる
// （起動し直している途中のものは ctx に従って止まる）。起動し直しの失敗と上限（ErrRestartLimit）は OnError に
// 渡して見張りを続ける。leader election に加わるコンポーネントがなければ、何も購読せずに ctx が終わるのを待つ。
func (l *LeaderLoss) Watch(ctx context.Context) (<-chan struct{}, error) {
	defs, err := l.catalog.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("leader loss: list components: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	fail := func(err error) (<-chan struct{}, error) {
		cancel()
		return nil, err
	}
	start := l.now()
	runs := map[domain.ComponentName]leaderRun{}
	logs := make(chan componentLog)
	for _, d := range defs {
		if d.LeaderElection == nil {
			continue
		}
		runs[d.Name] = leaderRun{lostLog: d.LeaderElection.LostLog, started: start}
		ch, err := l.logs.Logs(ctx, d.Name, domain.LogRun)
		if err != nil {
			return fail(fmt.Errorf("leader loss: logs of %s: %w", d.Name, err))
		}
		go forwardLogs(ctx, d.Name, ch, logs)
	}
	var states <-chan domain.StateChange
	if len(runs) > 0 {
		if states, err = l.processes.States(ctx); err != nil {
			return fail(fmt.Errorf("leader loss: states: %w", err))
		}
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer cancel()
		l.watch(ctx, runs, states, logs)
	}()
	return finished, nil
}

// watch は、ctx が終わるまで、状態の変化とログの行から、リーダーを失ったコンポーネントを見分けて起動し直す。
func (l *LeaderLoss) watch(ctx context.Context, runs map[domain.ComponentName]leaderRun, states <-chan domain.StateChange, logs <-chan componentLog) {
	done := make(chan restartDone)
	for {
		var expire <-chan time.Time
		if d, ok := nextDeadline(runs, l.grace); ok {
			// 止めずに捨てたタイマーも回収される（Go 1.23 から）。
			expire = time.After(max(d.Sub(l.now()), 0))
		}
		select {
		case <-ctx.Done():
			return
		case c, ok := <-states:
			if !ok {
				return
			}
			if r, watched := runs[c.Component]; watched {
				runs[c.Component] = r.withState(c, l.now())
			}
		case cl := <-logs:
			runs[cl.name] = runs[cl.name].withLog(cl.line)
		case <-expire:
			now := l.now()
			for name, r := range runs {
				if !r.exited.IsZero() && !now.Before(r.exited.Add(l.grace)) {
					r.exited = time.Time{}
					runs[name] = r
				}
			}
		case d := <-done:
			r := runs[d.name]
			r.restarting = false
			runs[d.name] = r
			if d.err != nil {
				l.onError(d.err)
			}
		}
		for name, r := range runs {
			if r.restarting || !r.lostLeadership() {
				continue
			}
			r.exited = time.Time{}
			now := l.now()
			r, ok := r.allowRestart(now, l.limit, l.window)
			if !ok {
				runs[name] = r
				l.onError(fmt.Errorf("%s lost leadership again; restarted %d times within %s: %w", name, l.limit, l.window, ErrRestartLimit))
				continue
			}
			r.restarting = true
			r.restarts = append(r.restarts, now)
			runs[name] = r
			go func() {
				err := l.restart(ctx, name, now)
				select {
				case done <- restartDone{name: name, err: err}:
				case <-ctx.Done():
				}
			}()
		}
	}
}

// restart は name を起動し直し、記録の途中のトレースにマークを残して新しいプロセスに追跡を取り付け直す。
// 起動し直しは、状態の変化を読み続けながら行う（watch のループとは別の goroutine で呼ぶ）。
func (l *LeaderLoss) restart(ctx context.Context, name domain.ComponentName, at time.Time) error {
	if _, err := l.restarter.RestartComponent(ctx, name); err != nil {
		return fmt.Errorf("restart %s after losing leadership: %w", name, err)
	}
	if l.tracing == nil {
		return nil
	}
	for _, t := range l.targets.Targets() {
		if t.Process.Component == name {
			mark := domain.RestartMark{Component: name, At: at, Reason: domain.RestartLeaderLost}
			if err := l.tracing.Restarted(ctx, t, mark); err != nil {
				return fmt.Errorf("follow restarted %s: %w", name, err)
			}
			return nil
		}
	}
	return nil
}

// nextDeadline は、ログの行を待っているコンポーネントのうち、いちばん早く待ちを終える時刻を返す。
func nextDeadline(runs map[domain.ComponentName]leaderRun, grace time.Duration) (time.Time, bool) {
	var first time.Time
	for _, r := range runs {
		if r.exited.IsZero() {
			continue
		}
		if d := r.exited.Add(grace); first.IsZero() || d.Before(first) {
			first = d
		}
	}
	return first, !first.IsZero()
}

// forwardLogs は、name のログの行を out に送る。ctx が終わるか、in が閉じたら戻る。
func forwardLogs(ctx context.Context, name domain.ComponentName, in <-chan domain.LogLine, out chan<- componentLog) {
	for line := range in {
		select {
		case out <- componentLog{name: name, line: line}:
		case <-ctx.Done():
			return
		}
	}
}
