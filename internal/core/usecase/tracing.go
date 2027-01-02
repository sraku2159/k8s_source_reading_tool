package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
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
//     準備ができるまで起動するので、新しいプロセスにアタッチし直す（Restarted）までに十数秒かかることがある。
//     そのあいだ記録を終えないよう 30 秒待つ。
const (
	DefaultQuietPeriod  = 10 * time.Second
	DefaultMaxDuration  = 2 * time.Minute
	DefaultRestartGrace = 30 * time.Second
)

// unfinishedRetryInterval は、完了できていないトレースを RetryUnfinished がもう一度試すまでの間隔。ディスクの空きができるのを待つ
// ためのもので、画面に「途中で終了」の理由を出しているあいだに終わればよいので、細かく試さない。
const unfinishedRetryInterval = 30 * time.Second

// StopReason は記録が終わった理由。
type StopReason string

const (
	// StopRequested は Tracing.Stop で終えたこと。
	StopRequested StopReason = "requested"
	// StopByStarter は、記録を始めた呼び出し側が、続けなくてよいと決めて Tracing.StopTrace で終えたこと（送信に失敗した、成否の分からない送信のあとで次を送ったなど）。
	StopByStarter StopReason = "by-starter"
	// StopStartDone は、Tracing.RecordStart で記録していた起動の操作が、成功か失敗で終わったこと。
	StopStartDone StopReason = "start-done"
	// StopQuiet は、最初のステップのあと、新しいステップが静かな時間のあいだ届かなかったこと。
	StopQuiet StopReason = "quiet"
	// StopMaxDuration は、記録が上限の時間に達したこと。
	StopMaxDuration StopReason = "max-duration"
	// StopTargetsEnded は、どのアタッチのイベントも終わり（プロセスが終わったなど）、起動し直したプロセスへの
	// アタッチ（Tracing.Restarted）を待つ時間のうちに来なかったこと。
	StopTargetsEnded StopReason = "targets-ended"
)

// StopResult は、終わった記録の結果。Tracing の OnStop に渡す。
type StopResult struct {
	ID     domain.TraceID
	Reason StopReason
	// Trace は完了したトレース。Err が nil でなければ、空のことがある（保存に失敗して、途中で終わったものとして完了したか、完了できなかったとき）。
	Trace domain.Trace
	Err   error
}

// EndedRecording は、終わった記録の、トレースの ID、理由、時刻。
type EndedRecording struct {
	ID     domain.TraceID
	Reason StopReason
	At     time.Time
	// Err は、記録を終えるときのエラー。nil でなければ、トレースがそろっていないことがある。
	Err error
}

// CurrentRecording は、記録の途中のトレースの ID と、何を記録しているか。
type CurrentRecording struct {
	ID domain.TraceID
	// Object は送信したオブジェクト。送信を待たずに始めた記録と、起動の記録では空。
	Object domain.SubmittedObject
	// Startup は、起動の記録（RecordStart）で起動するコンポーネント。それ以外では空。
	Startup []domain.ComponentName
	// Exited は、記録を始めたときにプロセスが終わっていたので、飛ばして記録を始めたコンポーネント（domain.TraceHeader.Exited）。
	Exited []domain.ComponentName
}

// TargetSource は記録の対象を返す。*Cluster が満たす。
type TargetSource interface {
	Targets() []Target
}

// TargetWatcher は、記録の対象（TargetSource.Targets）が変わりうることを知らせる。*Cluster が満たす。
// 起動し直したプロセスに、ブレークポイントや追跡をアタッチし直すのに使う（#342、#124）。
type TargetWatcher interface {
	// WatchTargets は、記録の対象が変わりうるたびに知らせるチャネルを返す。通知を受けたときには、Targets は
	// もう新しい値を返す。受け取っていない通知は1つにまとめる。ctx が終わると閉じる。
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
	// Limits は、QuietPeriod と MaxDuration を、記録を始めるたびに返す。nil なら、上の2つの値を使い続ける。
	Limits func() (quiet, longest time.Duration)
	// RestartGrace は、どのアタッチのイベントも終わったあと、起動し直したプロセスへのアタッチ（Restarted）を
	// 待つ時間。待つあいだは静かな時間を測らない。0 なら DefaultRestartGrace。
	RestartGrace time.Duration
	// Pauses は、コンポーネントがブレークポイントで止まっていた時間。止まっていた時間は、上の3つの時間に数えない。nil なら、
	// 止まることはないとみなす。
	Pauses PauseSource
	// OnStop は、記録が終わるたびに（理由によらず）呼ぶ。nil なら呼ばない。記録を終える goroutine から呼ぶので、
	// 長く止めない。
	OnStop func(StopResult)
	// Now は、トレースの StartedAt と EndedRecording の At を決める時刻を返す。nil なら time.Now。
	Now func() time.Time
}

// Tracing は、記録を一度に1つだけ持ち、始めて終えるユースケース（要件の「データの追跡とソースコードリーディング」）。
// 送信を待たずに始められるので、kubectl など UI 以外から送ったデータも記録できる。記録は Stop で終えるほか、
// 最初のステップのあと静かな時間が続いたとき、上限の時間に達したとき、どのアタッチのイベントも終わって
// RestartGrace のうちにアタッチし直されなかったときに自動で終える。静かな時間は最初のステップから測る（送信の前に始めた記録を、
// 送るまでに終えないため）。コンポーネントがブレークポイントで止まっているあいだは、自動では終えない
// （docs/decisions/0038-recording-while-paused.md）。
type Tracing struct {
	recorder *Recorder
	targets  TargetSource
	// readLimits は、静かな時間と上限の時間を、記録を始めるたびに返す。
	readLimits func() (quiet, longest time.Duration)
	grace      time.Duration
	pauses     PauseSource
	onStop     func(StopResult)
	now        func() time.Time

	// mu は cur と last と unfinished を守る。Start はアタッチのあいだも持つ（記録を2つ始めないため）。
	mu  sync.Mutex
	cur *activeRecording
	// last は、最後に終わった記録。まだなければ nil。
	last *EndedRecording
	// startup は、RecordStart で、起動の操作を最初から記録しているときの様子。していなければ nil。mu で守る。
	startup *startupRecording
	// unfinished は、記録を終えたのに完了できていないトレース。完了できたら除く。mu で守る。
	unfinished []unfinishedTrace
}

// startupRecording は、RecordStart の1回分。
type startupRecording struct {
	// plan は RecordStart の plan。
	plan func() (domain.TraceHeader, []Target)
	// launched は、コンポーネントを1つでも動かそうとしたか。begun は、記録を始めようとしたか（失敗したときも true）。
	launched, begun bool
	// rec は、最初のコンポーネントを動かす前に始めた記録。まだ始めていないか、始められなければ nil。
	rec *activeRecording
}

// stopRule は、記録を自動で終えない条件。ゼロ値なら、静かな時間、上限の時間、どのアタッチのイベントも終わったときに終える。
type stopRule struct {
	// held なら、静かな時間と上限の時間では終えない（StartHeld）。
	held bool
	// startup なら、起動の操作の記録（RecordStart）。どのアタッチのイベントも終わっても、操作が終わるまで終えない。
	startup bool
}

// activeRecording は記録の途中のもの。終えるのは watch だけ。
type activeRecording struct {
	rec *Recording
	// object と startup は、記録を始めたときの見出しのコピー（domain.TraceHeader の Object と Startup）。始めたあとは変えない。
	object  domain.SubmittedObject
	startup []domain.ComponentName
	// stop は、終える求めの理由。容量1で、最初の求めだけが入る。
	stop chan StopReason
	// limits は、記録を始めたときに決めた、自動で終えるまでの時間。
	limits stopLimits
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
	limits := cfg.Limits
	if limits == nil {
		quiet, longest := cmp.Or(cfg.QuietPeriod, DefaultQuietPeriod), cmp.Or(cfg.MaxDuration, DefaultMaxDuration)
		limits = func() (time.Duration, time.Duration) { return quiet, longest }
	}
	t := &Tracing{
		recorder:   cfg.Recorder,
		targets:    cfg.Targets,
		readLimits: limits,
		grace:      cmp.Or(cfg.RestartGrace, DefaultRestartGrace),
		pauses:     cfg.Pauses,
		onStop:     cfg.OnStop,
		now:        cfg.Now,
	}
	if t.now == nil {
		t.now = time.Now
	}
	if t.pauses == nil {
		t.pauses = neverPaused{}
	}
	return t, nil
}

// Start は、今の記録の対象（TargetSource.Targets）に追跡をアタッチして、header でトレースを作り、記録を始める。
// header.StartedAt が空なら今の時刻にする。送信を待たずに始めるときは header.Object を空にしてよい。
//
// すでに記録の途中なら domain.ErrAlreadyExists、記録の対象がなければ（クラスタを起動していないなど）
// domain.ErrNotReady を返し、どちらもトレースを作らない。それ以外のエラーは Recorder.Start のもの。
// ctx は準備のあいだだけ使う。
func (t *Tracing) Start(ctx context.Context, header domain.TraceHeader) (domain.TraceID, error) {
	return t.start(ctx, header, false)
}

// StartHeld は Start と同じく記録を始めるが、静かな時間（QuietPeriod）と上限の時間（MaxDuration）では終えず、
// Stop を呼ぶまで続ける。どのアタッチのイベントも終わったとき（RestartGrace のうちにアタッチし直されなかったとき）は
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
	if t.startup != nil && !t.startup.begun {
		return "", fmt.Errorf("start recording: the start of the cluster is about to be recorded: %w", domain.ErrAlreadyExists)
	}
	targets := t.targets.Targets()
	if len(targets) == 0 {
		return "", fmt.Errorf("start recording: no running components: %w", domain.ErrNotReady)
	}
	a, err := t.begin(ctx, header, targets, targets, stopRule{held: held})
	if err != nil {
		return "", err
	}
	return a.rec.ID(), nil
}

// begin は、targets に追跡をアタッチして記録を始める（all は Recorder.start の all）。t.mu を持って、
// 記録していないときに呼ぶ。
func (t *Tracing) begin(ctx context.Context, header domain.TraceHeader, targets, all []Target, rule stopRule) (*activeRecording, error) {
	if header.StartedAt.IsZero() {
		header.StartedAt = t.now()
	}
	if err := t.finishLeftLocked(ctx); err != nil {
		t.recorder.onError(err) // 前の記録を完了できなくても、次の記録は始める。
	}
	rec, err := t.recorder.start(ctx, header, targets, all)
	if err != nil {
		return nil, err
	}
	a := &activeRecording{
		rec: rec, object: header.Object, startup: slices.Clone(header.Startup),
		stop: make(chan StopReason, 1), limits: t.limits(rule), finished: make(chan struct{}),
	}
	t.cur = a
	go t.watch(context.WithoutCancel(ctx), a)
	return a, nil
}

// FinishInterrupted は、前のバックエンドが途中のまま残したトレースを完了する（Recorder.FinishInterrupted）。完了できなかったものは
// 覚えて、RetryUnfinished でもう一度試す。バックエンドを起動したときに、記録を始める前に呼ぶ。記録の途中なら domain.ErrAlreadyExists。
func (t *Tracing) FinishInterrupted(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cur != nil {
		return fmt.Errorf("finish the interrupted traces: trace %s is being recorded: %w", t.cur.rec.ID(), domain.ErrAlreadyExists)
	}
	left, err := t.recorder.FinishInterrupted(ctx)
	for _, id := range left {
		t.unfinished = append(t.unfinished, unfinishedTrace{id: id})
	}
	return err
}

// RetryUnfinished は、記録を終えたのに完了できていないトレース（ディスクの空きがないなど）を、記録していないあいだ、
// unfinishedRetryInterval ごとにもう一度完了しようとする。なければ何もせずに待つ。ctx が終わるまで戻らない。まだ完了できない
// ことは、記録を終えたときに知らせてあるので、試すたびには知らせない。
func (t *Tracing) RetryUnfinished(ctx context.Context) {
	tick := time.NewTicker(unfinishedRetryInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			t.mu.Lock()
			if t.cur == nil {
				_ = t.finishLeftLocked(ctx)
			}
			t.mu.Unlock()
		}
	}
}

// finishLeftLocked は、完了できていないトレースを完了し、まだできないものだけを残して、そのエラーを返す。t.mu を持って呼ぶ。
func (t *Tracing) finishLeftLocked(ctx context.Context) error {
	var left []unfinishedTrace
	var errs []error
	for _, u := range t.unfinished {
		if err := t.recorder.finishInterrupted(ctx, u); err != nil {
			left = append(left, u)
			errs = append(errs, err)
		}
	}
	t.unfinished = left
	return errors.Join(errs...)
}

// RecordStart は、コンポーネントを起動する操作 run（Cluster.Start など）を最初から記録する
// （docs/decisions/0037-hold-at-start.md）。run が最初のコンポーネントを動かす前（Starting）に記録を始め、続くコンポーネントにも
// 動かす前にアタッチして、run が終わったら、成功でも失敗でも記録を終える。起動してすぐ終わるコンポーネントの、終わるまでの
// ステップも残る。記録のあいだは、静かな時間と上限の時間では終えない（StartHeld と同じ）。すぐ終わったコンポーネントを run が
// 待っているあいだに記録が終わると、失敗の理由を残せないので、どのアタッチのイベントも終わっても、run が終わるまで続ける。
//
// トレースの見出しには、run が起動するコンポーネント（domain.TraceHeader.Startup）を書く。送信したデータはないので、関係する処理に
// 絞らない。run が失敗したら、その理由を domain.TraceResult.StartError に残す。
//
// plan は、トレースの見出し（StartedAt が空なら記録を始めた時刻にする）と、run が起動するすべてのコンポーネントを返す
// （プロセスはまだないので Process.Component だけでよい）。接続の観測を最初からすべてにアタッチし、置けなかった定義を見出しに
// 書くのに使う。見出しの参照先は run がソースを用意したあとで決まるので、記録を始めるときに呼ぶ。
//
// run のエラーをそのまま返す。記録できなかったことは起動の失敗ではないので、手順（StepRecord）の失敗として UI に知らせる。
// すでに記録の途中なら、run を呼ばずに domain.ErrAlreadyExists を返す。run がまだ何も動かしていないあいだ（ソースの取得と
// ビルド）は、ほかの記録を始めさせない。詳しく記録する関数のスナップショットは、最初に動かすコンポーネントと、起動し直した
// プロセス（Launch.Again、Restarted）だけで取り、続くコンポーネントの最初の起動では取らない。送信の前と違って、起動の画面では
// 置き場所の空きを見せず、アタッチを待つあいだコンポーネントは動き出さないため（docs/decisions/0037-hold-at-start.md の6）。
func (t *Tracing) RecordStart(ctx context.Context, plan func() (domain.TraceHeader, []Target), run func(context.Context) error) error {
	s := &startupRecording{plan: plan}
	t.mu.Lock()
	if t.cur != nil || t.startup != nil {
		t.mu.Unlock()
		return fmt.Errorf("record the start: another recording is in progress: %w", domain.ErrAlreadyExists)
	}
	t.startup = s
	t.mu.Unlock()

	err := run(ctx)

	t.mu.Lock()
	t.startup = nil
	a, nothing := s.rec, s.launched && !s.begun
	t.mu.Unlock()
	if nothing {
		t.recordFailed(ctx, "", errors.New("no component has probes"))
	}
	if a != nil {
		if err != nil {
			a.rec.setStartError(err)
		}
		a.requestStop(StopStartDone)
		<-a.finished // 結果は OnStop に渡る
	}
	return err
}

// Current は、記録の途中のトレースの ID を返す。記録していなければ false を返す。
func (t *Tracing) Current() (domain.TraceID, bool) {
	cur, ok := t.CurrentRecording()
	return cur.ID, ok
}

// CurrentRecording は、記録の途中のトレースの ID と、何を記録しているかを返す。記録していなければ false を返す。
func (t *Tracing) CurrentRecording() (CurrentRecording, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cur == nil {
		return CurrentRecording{}, false
	}
	return CurrentRecording{ID: t.cur.rec.ID(), Object: t.cur.object, Startup: slices.Clone(t.cur.startup), Exited: t.cur.rec.Exited()}, true
}

// LastEnded は、最後に終わった記録を返す。この Tracing でまだ終わった記録がなければ false を返す（保存しないので、バックエンドを
// 起動し直すと忘れる）。Current が、ある記録が終わったと答えたあとに呼べば、その記録か、それより後の記録を返す。
func (t *Tracing) LastEnded() (EndedRecording, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last == nil {
		return EndedRecording{}, false
	}
	return *t.last, true
}

// Restarted は、コンポーネントを起動し直したことを記録の途中のトレースに伝える（#124）。マークを足し、
// 新しいプロセス（target）に追跡とスナップショットをアタッチし直して、その後のイベントも同じトレースに足す。記録していなければ
// 何もしない。伝えている途中に記録が終わったら、残りは何もせずに nil を返す。マークとアタッチは、片方に失敗しても
// もう片方を試し、両方のエラーを返す。記録の途中にビルドし直したコンポーネントには、何もしない（Starting）。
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
	if a.rec.isExcluded(target.Process.Component) {
		return nil // このコンポーネントが記録に入らなくなったことは、もうトレースにある。
	}
	return errors.Join(
		ignoreFinished(a.rec.MarkRestart(ctx, mark)),
		ignoreFinished(a.rec.Attach(ctx, target)),
	)
}

// Starting は、起動するコンポーネントが動き出す前に、記録の途中なら追跡をアタッチする（ClusterConfig.BeforeRun から
// 呼ぶ）。起動の操作を記録するとき（RecordStart）は、最初のコンポーネントで記録を始め、続くコンポーネントにもアタッチする。
// アタッチできなければ、手順（StepRecord）の失敗として UI にも知らせる。ほかの記録の途中なら、アタッチするのは、同じビルドと
// 設定値で起動し直すとき（Launch.Again）だけ。ビルドし直したプロセスを足すと、トレースの見出しの参照先、設定値、書き換えが、
// ステップと合わなくなる。そのときは、ここから先のプロセスが入らないことをトレースに残し（Recording.exclude）、そのあとの
// 起動し直しや定義の変更でも、そのコンポーネントにはアタッチしない。記録していなければ何もしない。アタッチしている途中に記録が終わったら nil を返す。あとで Restarted が
// 同じプロセスを伝えても、二重にはアタッチしない（Recording.Attach）。
func (t *Tracing) Starting(ctx context.Context, l Launch) error {
	a, recordingStart, err := t.recordingFor(ctx, l)
	if err == nil && a != nil {
		attach := a.rec.attachTracing
		switch {
		case l.Again:
			attach = a.rec.Attach
		case !recordingStart:
			attach = func(ctx context.Context, target Target) error {
				return a.rec.exclude(ctx, target.Process, t.now())
			}
		}
		if err = attach(ctx, l.Target); errors.Is(err, domain.ErrTraceFinished) {
			err = nil
		}
	}
	if err != nil && recordingStart {
		t.recordFailed(ctx, l.Target.Process.Component, err)
	}
	return err
}

// recordFailed は、起動の記録に component（空なら全体）を記録できなかったことを、手順の失敗として UI に配信する。
func (t *Tracing) recordFailed(ctx context.Context, component domain.ComponentName, err error) {
	if t.recorder.events == nil {
		return
	}
	// 配信できなくても起動は続ける。エラーは Starting の呼び出し側もログに残す。
	_ = publish(ctx, t.recorder.events, domain.UIEventClusterProgress,
		FailedProgress(StepRecord, string(component), err))
}

// recordingFor は、l のプロセスの起動を伝える記録を返す。記録していなければ nil を返す。recordingStart は、起動の操作の
// 記録（RecordStart）のためか。false で、起動し直し（Launch.Again）でもなければ、プロセスは記録に入れない（Starting）。その記録をまだ始めていなければ、l のプロセスにアタッチして始める。
func (t *Tracing) recordingFor(ctx context.Context, l Launch) (a *activeRecording, recordingStart bool, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.startup
	// 起動し直し（Again）は RecordStart の操作の起動ではないので、それでは始めない。操作が起動し直しの終わりを待っているときに来る。
	if s == nil || s.begun || l.Again {
		// 起動の記録を途中で終えたら（Stop）、続くコンポーネントで始め直さない。
		return t.cur, s != nil && s.rec != nil && s.rec == t.cur, nil
	}
	s.launched = true
	fitted, err := t.recorder.probesFor(ctx, l.Target, nil) // 定義があるかだけを見る。
	if err == nil && len(fitted.Probes) == 0 {
		return nil, true, nil // 観測する箇所の定義がない。次のコンポーネントで始める。
	}
	// 始められなくても、途中のコンポーネントからは始めない（最初から記録したトレースに見えるため）。
	s.begun = true
	if err == nil {
		header, all := s.plan()
		header.Startup = componentsOf(append(slices.Clone(all), l.Target))
		s.rec, err = t.begin(ctx, header, []Target{l.Target}, all, stopRule{held: true, startup: true})
	}
	if err != nil {
		return nil, true, fmt.Errorf("record the start: %w", err)
	}
	return s.rec, true, nil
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
	return a.end(ctx, StopRequested)
}

// StopTrace は、記録の途中のトレースが id のときだけ、Stop と同じく終える。ほかのトレースを記録しているか、記録して
// いなければ domain.ErrNotFound を返す。自分で始めた記録だけを終えたい呼び出し側が、そのあいだに始まった別の記録を
// 終えないために使う。
func (t *Tracing) StopTrace(ctx context.Context, id domain.TraceID) (domain.Trace, error) {
	t.mu.Lock()
	a := t.cur
	t.mu.Unlock()
	if a == nil || a.rec.ID() != id {
		return domain.Trace{}, fmt.Errorf("stop recording: trace %s is not being recorded: %w", id, domain.ErrNotFound)
	}
	return a.end(ctx, StopByStarter)
}

// SubmissionFailed は、トレース id の記録を始めた送信が失敗したことを、記録を終えるときにトレースに残す
// （domain.TraceResult.SubmitFailure）。id を記録していなければ何もしない。
func (t *Tracing) SubmissionFailed(id domain.TraceID, f domain.SubmitFailure) {
	t.mu.Lock()
	a := t.cur
	t.mu.Unlock()
	if a != nil && a.rec.ID() == id {
		a.rec.setSubmitFailure(f)
	}
}

// requestStop は、記録を reason で終えるよう watch に求める。すでに求めがあれば何もしない。
func (a *activeRecording) requestStop(reason StopReason) {
	select {
	case a.stop <- reason:
	default:
	}
}

// end は、記録を reason で終えるよう watch に求めて、終わるのを ctx が終わるまで待つ。
func (a *activeRecording) end(ctx context.Context, reason StopReason) (domain.Trace, error) {
	a.requestStop(reason)
	select {
	case <-a.finished:
		return a.result.Trace, a.result.Err
	case <-ctx.Done():
		return domain.Trace{}, fmt.Errorf("stop recording %s: %w", a.rec.ID(), ctx.Err())
	}
}

// watch は、記録を終える時機を待って終える。
func (t *Tracing) watch(ctx context.Context, a *activeRecording) {
	reason := t.waitStop(ctx, a)
	trace, err := a.rec.Stop(ctx)
	a.result = StopResult{ID: a.rec.ID(), Reason: reason, Trace: trace, Err: err}

	t.mu.Lock()
	t.last = &EndedRecording{ID: a.result.ID, Reason: a.result.Reason, At: t.now(), Err: a.result.Err}
	if a.rec.unfinished != nil {
		t.unfinished = append(t.unfinished, *a.rec.unfinished)
	}
	if t.cur == a {
		t.cur = nil
	}
	t.mu.Unlock()
	close(a.finished)
	if t.onStop != nil {
		t.onStop(a.result)
	}
}

// waitStop は、記録を終える理由が来るまで待つ。いつ終えるかは nextStop が決め、何かが起きるたびに決め直す。
func (t *Tracing) waitStop(ctx context.Context, a *activeRecording) StopReason {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	changed := t.pauses.WatchPauses(ctx)
	progress := recordingProgress{started: t.pauses.Pauses().moment(time.Now())}
	for {
		pauses, now := t.pauses.Pauses(), time.Now()
		progress = progress.follow(a.rec.sessionCounts(), pauses.moment(now))
		reason, after, ok := nextStop(a.limits, progress, pauses, now)
		if ok && after == 0 {
			return reason
		}
		var due <-chan time.Time
		if ok {
			due = time.After(after)
		}
		select {
		case reason := <-a.stop:
			return reason
		case <-a.rec.stepped:
			progress = progress.stepped(t.pauses.Pauses().moment(time.Now()))
		case <-a.rec.sessionsChanged:
		case <-changed:
		case <-due:
		}
	}
}

// limits は、rule の記録を自動で終えるまでの時間を返す。
func (t *Tracing) limits(rule stopRule) stopLimits {
	quiet, longest := t.readLimits()
	l := stopLimits{quiet: quiet, max: longest, grace: t.grace}
	if rule.held {
		l.quiet, l.max = 0, 0
	}
	if rule.startup {
		l.grace = 0
	}
	return l
}
