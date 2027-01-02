package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// デフォルトの値。
const (
	// DefaultRestartLimit と DefaultRestartWindow は、1つのコンポーネントを起動し直す回数の上限。
	// DefaultRestartWindow のあいだに DefaultRestartLimit 回起動し直したら、それ以上は起動し直さない
	// （起動してすぐリーダーを失うことを繰り返すのを止める）。
	DefaultRestartLimit  = 3
	DefaultRestartWindow = time.Minute
	// DefaultRestartRetryWait は、起動し直しに失敗したあと、もう一度試すまでの間隔。待ち受けるポートがまだ空いていないなど、少し待てば
	// 直る失敗のためのもの。
	DefaultRestartRetryWait = 5 * time.Second
)

// ErrRestartLimit は、起動し直す回数の上限に達したので、リーダーを失ったコンポーネントを起動し直さなかったこと。
var ErrRestartLimit = errors.New("the restart limit after losing leadership is reached")

// ComponentRestarter は、自分で終わったままの1つのコンポーネントを、ビルドし直さずに起動し直すもの。*Cluster が満たす。
type ComponentRestarter interface {
	// RestartFailed は、name が自分で終わったまま（domain.StateFailed）なら起動し直し、restarted に true を返す。
	// ほかの操作（クラスタの起動など）がもう起動しているか、止めていれば、何もせずに false を返す。
	RestartFailed(ctx context.Context, name domain.ComponentName) (p domain.Process, restarted bool, err error)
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
	// OnRetry は、起動し直しに失敗して、at にもう一度試すときに呼ぶ。nil なら呼ばない。待つあいだに画面で知らせるためのもので、
	// OnError と同じく、長く止めない。
	OnRetry func(ctx context.Context, name domain.ComponentName, at time.Time)
	// OnError は、起動し直すのに失敗したときや、上限（ErrRestartLimit）で起動し直さなかったときに呼ぶ。
	// nil なら呼ばない。Watch が始めた goroutine から呼ぶので、長く止めない。
	OnError func(error)
	// Now は今の時刻を返す。nil なら time.Now。
	Now func() time.Time
	// RestartLimit と RestartWindow は DefaultRestartLimit と DefaultRestartWindow の代わり。0 ならデフォルト。
	RestartLimit  int
	RestartWindow time.Duration
	// ReadRestartLimit は、RestartLimit を、リーダーを失うたびに返す。0 なら起動し直さない。nil なら、RestartLimit の値を使い続ける。
	ReadRestartLimit func() int
	// RestartRetryWait は DefaultRestartRetryWait の代わり。0 ならデフォルト。
	RestartRetryWait time.Duration
}

// LeaderLoss は、leader election に加わるコンポーネント（domain.ComponentDefinition.LeaderElection）が、
// Delve で止めているあいだにリーダーを失って自分で終わったのを見つけ、起動し直して、記録の途中のトレースに
// マークを残すユースケース（docs/experiments/0005-breakpoint-lease.md の「実機で試したあとに選んだ案」の案C、#124）。
//
// リーダーを失って終わったとみなすのは、LeaderElection.LostExitCodes のどれかで終わり（domain.StateChange.Exit）、そのプロセスを起動して
// から（initializing の変化の時刻より後に）、動いているあいだのログに LeaderElection.LostLogs のどれかを含む行が出たとき。
// 状態の変化とログは別々に届き、エージェントとのストリームを求め直すあいだはログが何秒も遅れることがあるので、
// ログの行が終わった知らせより遅れて届いても、次に起動するか止めるまでは待つ（期限を設けない）。起動し直すと、
// Cluster が追跡の対象を新しいプロセスに替える（ブレークポイントは Breakpoints.Follow が置き直す）。
// 起動し直すまでのあいだに、ほかの操作（クラスタの起動など）がもう起動しているか、止めていれば、起動し直さない。
// 起動し直しに失敗したら、DefaultRestartRetryWait ずつ空けて、合わせて DefaultRestartLimit 回まで試す。どれも失敗したら、次に起動するまで
// 何もしない（コンポーネントの状態は失敗のままで、画面に理由が出る）。
type LeaderLoss struct {
	catalog   port.ComponentCatalog
	processes port.ProcessSupervisor
	logs      port.LogSource
	restarter ComponentRestarter
	targets   TargetSource
	tracing   RestartListener
	onRetry   func(context.Context, domain.ComponentName, time.Time)
	onError   func(error)
	now       func() time.Time
	limit     func() int
	window    time.Duration
	retryWait time.Duration
}

// NewLeaderLoss は LeaderLoss を組み立てる。Catalog、Processes、Logs、Restarter、Targets のどれかがなければ
// エラーを返す。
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
		onRetry:   cfg.OnRetry,
		onError:   cfg.OnError,
		now:       cfg.Now,
		limit:     cfg.ReadRestartLimit,
		window:    cfg.RestartWindow,
		retryWait: cfg.RestartRetryWait,
	}
	if l.onRetry == nil {
		l.onRetry = func(context.Context, domain.ComponentName, time.Time) {}
	}
	if l.onError == nil {
		l.onError = func(error) {}
	}
	if l.now == nil {
		l.now = time.Now
	}
	if l.limit == nil {
		limit := cmp.Or(cfg.RestartLimit, DefaultRestartLimit)
		l.limit = func() int { return limit }
	}
	if l.window == 0 {
		l.window = DefaultRestartWindow
	}
	if l.retryWait == 0 {
		l.retryWait = DefaultRestartRetryWait
	}
	return l, nil
}

// lossSigns は、コンポーネントがリーダーを失って終わったことの見分け方。leader election に加わらなければ空で、何も見分けない。
type lossSigns struct {
	// logs は、終わるときのログの文（domain.LeaderElection.LostLogs）を小文字にしたもの。
	logs []string
	// exitCodes は、終わるときの終了コード（domain.LeaderElection.LostExitCodes）。
	exitCodes []int
}

// leaderRun は、1つのコンポーネントについて、リーダーを失ったかを見分けるのに覚えておくこと。
type leaderRun struct {
	// signs は、リーダーを失って終わったことの見分け方。
	signs lossSigns
	// started は、最後に起動を始めた時刻（initializing の変化の時刻）。
	started time.Time
	// lost は、最後に signs.logs のどれかを含むログの行が出た時刻。
	lost time.Time
	// exited は、signs.exitCodes のどれかで終わり、まだリーダーを失ったと見分けていないか。次に起動するか止めるまで覚えておく。
	exited bool
	// restarting は、起動し直している途中か（失敗して、試し直すのを待っているあいだも）。途中に終わったら、起動し直し終えてから見分ける。
	restarting bool
	// restarts は、起動し直しを始めた時刻（Now）。上限を数えるのに使う。失敗して試し直した分は、始めの1回にまとめる。
	restarts []time.Time
}

// lostLeadership は、終わったのが、そのプロセスがリーダーを失ったからかを返す。
func (r leaderRun) lostLeadership() bool {
	return r.exited && !r.lost.IsZero() && !r.lost.Before(r.started)
}

// withState は、状態の変化 c を受けたあとの r を返す。
func (r leaderRun) withState(c domain.StateChange) leaderRun {
	switch {
	case c.State == domain.StateInitializing:
		r.started, r.exited = c.Time, false
	case c.State == domain.StateFailed && c.Exit != nil && slices.Contains(r.signs.exitCodes, c.Exit.Code):
		r.exited = true
	case c.State == domain.StateRunning, c.State == domain.StateStopped:
		r.exited = false
	}
	return r
}

// withLog は、動いているあいだのログの行 line を受けたあとの r を返す。
func (r leaderRun) withLog(line domain.LogLine) leaderRun {
	text := strings.ToLower(line.Text)
	saysLost := slices.ContainsFunc(r.signs.logs, func(lost string) bool { return strings.Contains(text, lost) })
	if saysLost && line.Time.After(r.lost) {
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
	// at は、起動し直しを始めた時刻（leaderRun.restarts に足したもの）。
	at time.Time
	// skipped は、ほかの操作がもう起動していたので、起動し直さなかったか。
	skipped bool
	err     error
}

// withRestartDone は、起動し直した結果 d を受けたあとの r を返す。起動し直さなかったときは、上限に数えない。
func (r leaderRun) withRestartDone(d restartDone) leaderRun {
	r.restarting = false
	if d.skipped {
		r.restarts = slices.DeleteFunc(slices.Clone(r.restarts), func(at time.Time) bool { return at.Equal(d.at) })
	}
	return r
}

// Watch は、leader election に加わるコンポーネントを見張り始める。定義を読み、状態の変化と動いているあいだの
// ログを購読してから戻るので、戻ったあとに終わったコンポーネントは取りこぼさない。見張りを始められなければ
// （定義、状態、ログを読めなければ）エラーを返す。ctx が終わるまで見張りを続け、起動し直している途中のものと、
// 試し直すのを待っているものが止まるのを待ってから、返すチャネルを閉じる（どれも ctx に従って止まる。途中のものは、待たせたままの
// プロセスを止める後始末をしてから戻る）。起動し直しの失敗と上限（ErrRestartLimit）は OnError に
// 渡して見張りを続ける。見張るコンポーネントは始めたときの定義で決め、ログの文と終了コードは起動のたびに読む。leader election に加わるコンポーネントがなければ、何も購読せずに ctx が終わるのを待つ。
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
		runs[d.Name] = leaderRun{signs: signsOf(d.LeaderElection), started: start}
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

// watch は、ctx が終わるまで、状態の変化とログの行から、リーダーを失ったコンポーネントを見分けて起動し直す。始めた起動し直しを
// 取り消して、終わるのを待ってから戻る。
func (l *LeaderLoss) watch(ctx context.Context, runs map[domain.ComponentName]leaderRun, states <-chan domain.StateChange, logs <-chan componentLog) {
	done := make(chan restartDone)
	var restarts sync.WaitGroup
	defer restarts.Wait()
	ctx, cancel := context.WithCancel(ctx) // states が閉じて戻るときも、起動し直しを取り消してから待つ。
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case c, ok := <-states:
			if !ok {
				return
			}
			if r, watched := runs[c.Component]; watched {
				if c.State == domain.StateInitializing {
					r.signs = l.currentSigns(ctx, c.Component, r.signs)
				}
				runs[c.Component] = r.withState(c)
			}
		case cl := <-logs:
			runs[cl.name] = runs[cl.name].withLog(cl.line)
		case d := <-done:
			runs[d.name] = runs[d.name].withRestartDone(d)
			if d.err != nil {
				l.onError(d.err)
			}
		}
		for name, r := range runs {
			if r.restarting || !r.lostLeadership() {
				continue
			}
			r.exited = false
			now := l.now()
			limit := l.limit()
			r, ok := r.allowRestart(now, limit, l.window)
			if !ok {
				runs[name] = r
				l.onError(notRestarted(name, limit, l.window))
				continue
			}
			r.restarting = true
			r.restarts = append(r.restarts, now)
			runs[name] = r
			restarts.Go(func() {
				skipped, err := l.restart(ctx, name, now)
				select {
				case done <- restartDone{name: name, at: now, skipped: skipped, err: err}:
				case <-ctx.Done():
				}
			})
		}
	}
}

// notRestarted は、window のあいだに起動し直す回数の上限が limit なので、name を起動し直さなかったことを表すエラーを返す。
func notRestarted(name domain.ComponentName, limit int, window time.Duration) error {
	if limit == 0 {
		return fmt.Errorf("%s lost leadership; it is not restarted because the restart limit is 0: %w", name, ErrRestartLimit)
	}
	return fmt.Errorf("%s lost leadership again; restarted %d times within %s: %w", name, limit, window, ErrRestartLimit)
}

// signsOf は、e の見分け方を返す。e が nil（leader election に加わらない）なら空を返す。純粋な関数。
func signsOf(e *domain.LeaderElection) lossSigns {
	if e == nil {
		return lossSigns{}
	}
	logs := e.LostLogs()
	for i, s := range logs {
		logs[i] = strings.ToLower(s)
	}
	return lossSigns{logs: logs, exitCodes: slices.Clone(e.LostExitCodes)}
}

// currentSigns は、name のいまの定義の見分け方を返す。leader election に加わらない定義になっていれば空を、定義を読めなければ
// old を返す。定義は起動のたびに変わりうるので、起動を始めたときに読む。
func (l *LeaderLoss) currentSigns(ctx context.Context, name domain.ComponentName, old lossSigns) lossSigns {
	def, err := l.catalog.Get(ctx, name)
	if err != nil {
		l.onError(fmt.Errorf("leader loss: definition of %s: %w", name, err))
		return old
	}
	return signsOf(def.LeaderElection)
}

// restart は name を起動し直し、記録の途中のトレースにマークを残して新しいプロセスに追跡をアタッチし直す。
// ほかの操作がもう起動していて起動し直さなかったときは、skipped に true を返す（マークも残さない）。
// 起動し直しは、状態の変化を読み続けながら行う（watch のループとは別の goroutine で呼ぶ）。
func (l *LeaderLoss) restart(ctx context.Context, name domain.ComponentName, at time.Time) (skipped bool, err error) {
	restarted, err := l.restartFailed(ctx, name)
	if err != nil {
		return false, fmt.Errorf("restart %s after losing leadership: %w", name, err)
	}
	if !restarted {
		return true, nil
	}
	if l.tracing == nil {
		return false, nil
	}
	for _, t := range l.targets.Targets() {
		if t.Process.Component == name {
			mark := domain.RestartMark{Component: name, At: at, Reason: domain.RestartLeaderLost}
			if err := l.tracing.Restarted(ctx, t, mark); err != nil {
				return false, fmt.Errorf("follow restarted %s: %w", name, err)
			}
			return false, nil
		}
	}
	return false, nil
}

// restartFailed は、name を起動し直す（ComponentRestarter.RestartFailed）。失敗したら、retryWait ずつ空けて、合わせて limit 回まで試す。
// 途中の失敗は OnError に渡し、最後の失敗を返す。待っているあいだに利用者が止めるか起動し直していれば、restarted は false。
func (l *LeaderLoss) restartFailed(ctx context.Context, name domain.ComponentName) (restarted bool, err error) {
	limit := l.limit()
	for attempt := 1; ; attempt++ {
		_, restarted, err = l.restarter.RestartFailed(ctx, name)
		if err == nil || attempt >= limit || !worthRetrying(err) {
			return restarted, err
		}
		l.onError(fmt.Errorf("restart %s after losing leadership (attempt %d of %d, retry in %s): %w", name, attempt, limit, l.retryWait, err))
		wait := time.After(l.retryWait)
		l.onRetry(ctx, name, l.now().Add(l.retryWait))
		select {
		case <-wait:
		case <-ctx.Done():
			return false, err
		}
	}
}

// worthRetrying は、起動し直しの失敗 err が、少し待って試し直すと直りうるかを返す。クラスタを起動し直すまで直らないもの（ビルドが
// ない、最後のビルドが違うソースのもの、定義がない）と、取り消された操作は false。
func worthRetrying(err error) bool {
	for _, permanent := range []error{domain.ErrNotReady, domain.ErrConflict, domain.ErrNotFound, domain.ErrInvalidArgument, context.Canceled} {
		if errors.Is(err, permanent) {
			return false
		}
	}
	return true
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
