package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 記録を自動で終える時間のデフォルト値。決めた理由は次のとおり。
//
//   - DefaultQuietPeriod: Deployment を1つ送ったときの処理（API サーバーの保存、コントローラーの同期、
//     ReplicaSet と Pod の作成、スケジューラーの割り当て）は、手元の実験では数秒で終わる。コントローラーが
//     再試行する間隔（workqueue の最初の待ち時間は数ミリ秒から伸びる）を取りこぼさないよう、余裕を持たせて 10 秒にする。
//   - DefaultMaxDuration: リース（leader election）の更新のように、送信と関係なく一定間隔で届くステップがあると、
//     静かな時間が来ずに記録が終わらない。それでもトレースが際限なく大きくならないよう 2 分で打ち切る。
//     kubectl で送るときは、記録を始めてから手で送るまでの時間もここに含まれる。
//   - DefaultRestartGrace: リーダーを失って終わったコンポーネントは、終わったのを見分けて（ログはふつう終わる前に届く）、
//     準備ができるまで起動するので、新しいプロセスに取り付け直す（Restarted）までに十数秒かかることがある。
//     そのあいだ記録を終えないよう 30 秒待つ。
const (
	DefaultQuietPeriod  = 10 * time.Second
	DefaultMaxDuration  = 2 * time.Minute
	DefaultRestartGrace = 30 * time.Second
)

// StopReason は記録が終わった理由。
type StopReason string

const (
	// StopRequested は Tracing.Stop で終えたこと。
	StopRequested StopReason = "requested"
	// StopQuiet は、最初のステップのあと、新しいステップが静かな時間のあいだ届かなかったこと。
	StopQuiet StopReason = "quiet"
	// StopMaxDuration は、記録が上限の時間に達したこと。
	StopMaxDuration StopReason = "max-duration"
	// StopTargetsEnded は、どの取り付けのイベントも終わり（プロセスが終わったなど）、起動し直したプロセスへの
	// 取り付け（Tracing.Restarted）を待つ時間のうちに来なかったこと。
	StopTargetsEnded StopReason = "targets-ended"
)

// StopResult は、終わった記録の結果。Tracing の OnStop に渡す。
type StopResult struct {
	ID     domain.TraceID
	Reason StopReason
	// Trace は完了したトレース。Err が nil でなければ、完了していないことがある。
	Trace domain.Trace
	Err   error
}

// TargetSource は記録の対象を返す。*Cluster が満たす。
type TargetSource interface {
	Targets() []Target
}

// TargetWatcher は、記録の対象（TargetSource.Targets）が変わりうることを知らせる。*Cluster が満たす。
// 起動し直したプロセスに、ブレークポイントや追跡を取り付け直すのに使う（#342、#124）。
type TargetWatcher interface {
	// WatchTargets は、記録の対象が変わりうるたびに知らせるチャネルを返す。知らせを受けたときには、Targets は
	// もう新しい値を返す。受け取っていない知らせは1つにまとめる。ctx が終わると閉じる。
	WatchTargets(ctx context.Context) <-chan struct{}
}

// TracingConfig は Tracing を組み立てる入力。
type TracingConfig struct {
	Recorder *Recorder
	Targets  TargetSource
	// QuietPeriod は、最初のステップのあと、新しいステップがこの時間届かなければ記録を終える時間。0 なら DefaultQuietPeriod。
	QuietPeriod time.Duration
	// MaxDuration は、記録を始めてから終えるまでの上限の時間。0 なら DefaultMaxDuration。
	MaxDuration time.Duration
	// RestartGrace は、どの取り付けのイベントも終わったあと、起動し直したプロセスへの取り付け（Restarted）を
	// 待つ時間。待つあいだは静かな時間を測らない。0 なら DefaultRestartGrace。
	RestartGrace time.Duration
	// OnStop は、記録が終わるたびに（理由によらず）呼ぶ。nil なら呼ばない。記録を終える goroutine から呼ぶので、
	// 長く止めない。
	OnStop func(StopResult)
	// Now はトレースの StartedAt を決める時刻を返す。nil なら time.Now。
	Now func() time.Time
}

// Tracing は、記録を一度に1つだけ持ち、始めて終えるユースケース（要件の「データの追跡とソースコードリーディング」）。
// 送信を待たずに始められるので、kubectl など UI 以外から送ったデータも記録できる。記録は Stop で終えるほか、
// 最初のステップのあと静かな時間が続いたとき、上限の時間に達したとき、どの取り付けのイベントも終わって
// RestartGrace のうちに取り付け直されなかったときに自動で終える。
type Tracing struct {
	recorder *Recorder
	targets  TargetSource
	quiet    time.Duration
	max      time.Duration
	grace    time.Duration
	onStop   func(StopResult)
	now      func() time.Time

	// mu は cur を守る。Start は取り付けのあいだも持つ（記録を2つ始めないため）。
	mu  sync.Mutex
	cur *activeRecording
}

// activeRecording は記録の途中のもの。終えるのは watch だけ。
type activeRecording struct {
	rec *Recording
	// stop は Stop の求め。容量1で、最初の求めだけが入る。
	stop chan struct{}
	// held なら、静かな時間と上限の時間では終えない（StartHeld）。
	held bool
	// finished は watch が記録を終えたら閉じる。閉じたあとは result を誰でも読める。
	finished chan struct{}
	result   StopResult
}

// NewTracing は Tracing を返す。入力に欠けがあれば error を返す。
func NewTracing(cfg TracingConfig) (*Tracing, error) {
	switch {
	case cfg.Recorder == nil:
		return nil, errors.New("tracing: missing Recorder")
	case cfg.Targets == nil:
		return nil, errors.New("tracing: missing Targets")
	case cfg.QuietPeriod < 0 || cfg.MaxDuration < 0 || cfg.RestartGrace < 0:
		return nil, fmt.Errorf("tracing: negative duration (quiet %s, max %s, restart grace %s)", cfg.QuietPeriod, cfg.MaxDuration, cfg.RestartGrace)
	}
	t := &Tracing{
		recorder: cfg.Recorder,
		targets:  cfg.Targets,
		quiet:    cmp.Or(cfg.QuietPeriod, DefaultQuietPeriod),
		max:      cmp.Or(cfg.MaxDuration, DefaultMaxDuration),
		grace:    cmp.Or(cfg.RestartGrace, DefaultRestartGrace),
		onStop:   cfg.OnStop,
		now:      cfg.Now,
	}
	if t.now == nil {
		t.now = time.Now
	}
	return t, nil
}

// Start は、今の記録の対象（TargetSource.Targets）に追跡を取り付けて、header でトレースを作り、記録を始める。
// header.StartedAt が空なら今の時刻にする。送信を待たずに始めるときは header.Object を空にしてよい。
//
// すでに記録の途中なら domain.ErrAlreadyExists、記録の対象がなければ（クラスタを起動していないなど）
// domain.ErrNotReady を返し、どちらもトレースを作らない。それ以外のエラーは Recorder.Start のもの。
// ctx は準備のあいだだけ使う。
func (t *Tracing) Start(ctx context.Context, header domain.TraceHeader) (domain.TraceID, error) {
	return t.start(ctx, header, false)
}

// StartHeld は Start と同じく記録を始めるが、静かな時間（QuietPeriod）と上限の時間（MaxDuration）では終えず、
// Stop を呼ぶまで続ける。どの取り付けのイベントも終わったとき（RestartGrace のうちに取り付け直されなかったとき）は
// Start と同じく終える。呼ぶ側が送信を何度も繰り返し、そのあいだの記録を自分で終える追跡の重さの測定
// （OverheadMeter、#396）のためのもの。デフォルトの15組は上限の時間より長くかかる。
func (t *Tracing) StartHeld(ctx context.Context, header domain.TraceHeader) (domain.TraceID, error) {
	return t.start(ctx, header, true)
}

func (t *Tracing) start(ctx context.Context, header domain.TraceHeader, held bool) (domain.TraceID, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cur != nil {
		return "", fmt.Errorf("start recording: trace %s is being recorded: %w", t.cur.rec.ID(), domain.ErrAlreadyExists)
	}
	targets := t.targets.Targets()
	if len(targets) == 0 {
		return "", fmt.Errorf("start recording: no running components: %w", domain.ErrNotReady)
	}
	if header.StartedAt.IsZero() {
		header.StartedAt = t.now()
	}
	rec, err := t.recorder.Start(ctx, header, targets)
	if err != nil {
		return "", err
	}
	a := &activeRecording{rec: rec, stop: make(chan struct{}, 1), held: held, finished: make(chan struct{})}
	t.cur = a
	go t.watch(context.WithoutCancel(ctx), a)
	return rec.ID(), nil
}

// Current は、記録の途中のトレースの ID を返す。記録していなければ false を返す。
func (t *Tracing) Current() (domain.TraceID, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cur == nil {
		return "", false
	}
	return t.cur.rec.ID(), true
}

// Restarted は、コンポーネントを起動し直したことを記録の途中のトレースに伝える（#124）。マークを足し、
// 新しいプロセス（target）に追跡を取り付け直して、その後のイベントも同じトレースに足す。記録していなければ
// 何もしない。伝えている途中に記録が終わったら、残りは何もせずに nil を返す。マークと取り付けは、片方に失敗しても
// もう片方を試し、両方の誤りを返す。
func (t *Tracing) Restarted(ctx context.Context, target Target, mark domain.RestartMark) error {
	t.mu.Lock()
	a := t.cur
	t.mu.Unlock()
	if a == nil {
		return nil
	}
	ignoreFinished := func(err error) error {
		if errors.Is(err, domain.ErrTraceFinished) {
			return nil
		}
		return err
	}
	return errors.Join(
		ignoreFinished(a.rec.MarkRestart(ctx, mark)),
		ignoreFinished(a.rec.Attach(ctx, target)),
	)
}

// Starting は、起動するコンポーネントが動き出す前に、記録の途中なら追跡を取り付ける（ClusterConfig.BeforeRun から
// 呼ぶ）。取り付けるのは、同じビルドと設定値で起動し直すとき（Launch.Again）だけ。ビルドし直したプロセスを足すと、
// トレースの見出しの参照先、設定値、書き換えが、ステップと合わなくなる。記録していなければ何もしない。取り付けている途中に
// 記録が終わったら nil を返す。あとで Restarted が同じプロセスを伝えても、二重には取り付けない（Recording.Attach）。
func (t *Tracing) Starting(ctx context.Context, l Launch) error {
	t.mu.Lock()
	a := t.cur
	t.mu.Unlock()
	if a == nil || !l.Again {
		return nil
	}
	if err := a.rec.Attach(ctx, l.Target); err != nil && !errors.Is(err, domain.ErrTraceFinished) {
		return err
	}
	return nil
}

// ReloadProbes は、観測する箇所の定義が変わったことを記録の途中のトレースに伝え、今の記録の対象
// （TargetSource.Targets）に定義を反映する（Recording.Reload、#399）。記録していなければ何もしない（次に Start する
// ときに Recorder が定義を引く）。反映している途中に記録が終わったら nil を返す。
func (t *Tracing) ReloadProbes(ctx context.Context) error {
	t.mu.Lock()
	a := t.cur
	t.mu.Unlock()
	if a == nil {
		return nil
	}
	if err := a.rec.Reload(ctx, t.targets.Targets()); err != nil && !errors.Is(err, domain.ErrTraceFinished) {
		return err
	}
	return nil
}

// SetOverhead は、記録の途中のトレース id が完了するときに入れる追跡の負荷の計測値を決める（#396）。
// id を記録していなければ（自動で終えたあとも）domain.ErrNotFound、終えている途中なら domain.ErrTraceFinished を返す。
func (t *Tracing) SetOverhead(id domain.TraceID, o domain.Overhead) error {
	t.mu.Lock()
	a := t.cur
	t.mu.Unlock()
	if a == nil || a.rec.ID() != id {
		return fmt.Errorf("set overhead: trace %s is not being recorded: %w", id, domain.ErrNotFound)
	}
	return a.rec.SetOverhead(o)
}

// Stop は記録の途中のトレースを終え、完了したトレースを返す（エラーは Recording.Stop のもの）。
// 記録していなければ domain.ErrNotFound を返す（自動で終えたあとも）。ctx は終わるのを待つあいだだけ使い、
// ctx が先に終わっても記録は終える（結果は OnStop に渡す）。
func (t *Tracing) Stop(ctx context.Context) (domain.Trace, error) {
	t.mu.Lock()
	a := t.cur
	t.mu.Unlock()
	if a == nil {
		return domain.Trace{}, fmt.Errorf("stop recording: nothing is being recorded: %w", domain.ErrNotFound)
	}
	select {
	case a.stop <- struct{}{}:
	default:
	}
	select {
	case <-a.finished:
		return a.result.Trace, a.result.Err
	case <-ctx.Done():
		return domain.Trace{}, fmt.Errorf("stop recording %s: %w", a.rec.ID(), ctx.Err())
	}
}

// watch は、記録を終える時機を待って終える。静かな時間は最初のステップから測る（送信の前に始めた記録を、
// 送るまでに終えないため）。
func (t *Tracing) watch(ctx context.Context, a *activeRecording) {
	quiet := time.NewTimer(t.quiet)
	quiet.Stop()
	limit := time.NewTimer(t.max)
	if a.held {
		limit.Stop()
	}
	defer quiet.Stop()
	defer limit.Stop()

	period := t.quiet
	if a.held {
		period = 0 // 静かな時間を測らない。
	}
	reason := waitStop(a, quiet, limit, period, t.grace)
	trace, err := a.rec.Stop(ctx)
	a.result = StopResult{ID: a.rec.ID(), Reason: reason, Trace: trace, Err: err}

	t.mu.Lock()
	if t.cur == a {
		t.cur = nil
	}
	t.mu.Unlock()
	close(a.finished)
	if t.onStop != nil {
		t.onStop(a.result)
	}
}

// waitStop は、記録を終える理由が来るまで待つ。どの取り付けのイベントも終わったら（Recording.Idle）、静かな時間を
// 測るのをやめて grace だけ待ち、そのあいだに取り付け直されたら（Recording.attached）静かな時間を測り直す。
// period が 0 なら静かな時間を測らない（StartHeld）。
func waitStop(a *activeRecording, quiet, limit *time.Timer, period, grace time.Duration) StopReason {
	var (
		stepped bool // 最初のステップが届いたか。静かな時間はそこから測る。
		waiting *time.Timer
		waitC   <-chan time.Time
		idle    <-chan struct{}
	)
	defer func() {
		if waiting != nil {
			waiting.Stop()
		}
	}()
	for {
		idle = nil
		if waiting == nil {
			idle = a.rec.Idle()
		}
		select {
		case <-a.rec.stepped:
			stepped = true
			if waiting == nil {
				resetQuiet(quiet, period)
			}
		case <-quiet.C:
			return StopQuiet
		case <-limit.C:
			return StopMaxDuration
		case <-a.stop:
			return StopRequested
		case <-idle:
			quiet.Stop()
			waiting = time.NewTimer(grace)
			waitC = waiting.C
		case <-a.rec.attached:
			if waiting != nil && !isClosed(a.rec.Idle()) {
				waiting.Stop()
				waiting, waitC = nil, nil
				if stepped {
					resetQuiet(quiet, period)
				}
			}
		case <-waitC:
			if !isClosed(a.rec.Idle()) { // 取り付け直したばかりで、attached をまだ受けていない。
				waiting, waitC = nil, nil
				if stepped {
					resetQuiet(quiet, period)
				}
				continue
			}
			return StopTargetsEnded
		}
	}
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// resetQuiet は、静かな時間を測り直す。period が 0 なら測らない。
func resetQuiet(quiet *time.Timer, period time.Duration) {
	if period > 0 {
		quiet.Reset(period)
	}
}
