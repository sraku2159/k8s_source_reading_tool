package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Step は、実行環境の用意とクラスタの操作の手順の1つ。
type Step string

const (
	// Mac の側の用意（Provisioner）の手順。対象は、Box の提供者の名前と Box の名前。
	StepCreateBoxes  Step = "create-boxes"
	StepDestroyBoxes Step = "destroy-boxes"

	// マシンの中のクラスタの操作（Cluster）の手順。
	StepResolveSource Step = "resolve-source"
	// StepReadDependency は、依存に従うソースの参照先を、依存元の依存の情報から読むこと。
	StepReadDependency Step = "read-dependency"
	StepFetchSource    Step = "fetch-source"
	StepGoVersion      Step = "go-version"
	StepBuild          Step = "build"
	// StepReuseBuild は、前に成功したビルドと同じ計画なので、ビルドを省いて前の結果を使うこと。
	StepReuseBuild Step = "reuse-build"
	StepStop       Step = "stop"
	StepResetData  Step = "reset-data"
	StepStart      Step = "start"
	// StepRemoveLease は、leader election に加わるコンポーネントを起動する前に、前のプロセスのロック（Lease、v1.19 以前は Endpoints も）を消すこと。
	// 失敗しても起動は続ける（失敗の配信だけをする）。
	StepRemoveLease Step = "remove-lease"
	// StepPrepareNodes は、すべて起動したあとに、kubelet の代わりに模擬する Node をそろえること。
	StepPrepareNodes Step = "prepare-nodes"
	// StepRememberStart は、最後の起動の内容を残すこと（ClusterConfig.SaveLastStarted）。残せなかったとき（StatusFailed）だけ
	// 出す。起動は続ける。
	StepRememberStart Step = "remember-start"
	// StepRecord は、起動の記録（Tracing.RecordStart）。記録できなかったとき（StatusFailed）だけ出す。起動は続ける。
	StepRecord Step = "record"
)

// Status は手順の進み具合。
type Status string

const (
	StatusStarted   Status = "started"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
)

// ProgressEvent は手順の進み具合。手順を始めたとき、終わったときに1つずつ出す。Cluster は
// domain.UIEventClusterProgress のイベントの Data として UI に配信する。
type ProgressEvent struct {
	Step Step `json:"step"`
	// Target は手順の対象（Box の提供者と Box の名前、参照先、コミット、コンポーネントの名前など）。
	Target string `json:"target,omitempty"`
	Status Status `json:"status"`
	// Error は失敗したときの理由。
	Error string `json:"error,omitempty"`
	// ErrorKind は、画面で直し方を書ける失敗の種類。どれでもなければ空。
	ErrorKind FailureKind `json:"errorKind,omitempty"`
}

// FailureKind は、クラスタの操作の失敗のうち、画面で理由と直し方を書けるものの種類。値は、画面の API のエラーが運ぶ名前
// （internal/adapter/internal/connecterr）と同じにする。
type FailureKind string

const (
	FailureUnfinishedStop    FailureKind = "unfinished-stop"
	FailureSourceUnreachable FailureKind = "source-unreachable"
	FailureNotFound          FailureKind = "not-found"
)

// failureKinds は、上から順に調べる。いくつも包まれているときは、直さないと先に進めないものを先にする。
var failureKinds = []struct {
	err  error
	kind FailureKind
}{
	{domain.ErrUnfinishedStop, FailureUnfinishedStop},
	{domain.ErrSourceUnreachable, FailureSourceUnreachable},
	{domain.ErrNotFound, FailureNotFound},
}

// FailedProgress は、手順 s（対象は target）が err で失敗したことの進み具合を返す。
func FailedProgress(s Step, target string, err error) ProgressEvent {
	e := ProgressEvent{Step: s, Target: target, Status: StatusFailed, Error: err.Error()}
	for _, k := range failureKinds {
		if errors.Is(err, k.err) {
			e.ErrorKind = k.kind
			break
		}
	}
	return e
}

// ComponentStateEvent は、domain.UIEventComponentState のイベントの Data で、Cluster.Status が返す1行。
// 全体図の状態の表示に使う。
type ComponentStateEvent struct {
	Component string `json:"component"`
	// State は全体図に出す状態（domain.DisplayState）。ビルド中、ビルドの失敗も、ここに出る。
	State string `json:"state"`
	// Process はプロセスの状態、Build は最後のビルドの段階。詳細ページでの表示に使う。
	Process string `json:"process"`
	Build   string `json:"build"`
	// BuildError は、最後のビルドが失敗したときの原因の要約。詳しい原因はビルドのログで示す。
	BuildError string `json:"buildError,omitempty"`
	// Time は、この状態になった（Cluster.Status では、読んだ）時刻。ゼロ値なら載せず、受け取る側は、前に届いたものと新しさを比べない。
	Time time.Time `json:"time,omitzero"`
	// Reason は変化の理由（domain.StateChange.Reason）。Process が domain.StateShuttingDown なら、プロセスを止め終えられない
	// 理由で、Cluster.Status も、止め終えるまでこれを返す。ほかの状態では、Cluster.Status の返す行では空。
	Reason string `json:"reason,omitempty"`
	// Edit は、最後に成功したビルドに重ねた書き換えのバージョン（Sources の行の Build.Edit）。重ねていなければ空。
	// 画面が、ビルドし直すときに今のバージョンを引き継ぐのと、全体図にバージョンを出すのに使う。RelayStates では配信するときの値を
	// 載せる。Sources の行はビルドが成功したあとで置き換わるので、ビルドの成功を知らせる変化には前のバージョンが載ることが
	// あり、そのあとの起動し直しの変化から新しいバージョンが載る。Start の途中でビルドに失敗したときは Sources の行が
	// 置き換わらないので、バージョンを重ねずにビルドし直したコンポーネントにも前のバージョンが残ることがある（Sources と同じ）。
	Edit string `json:"edit,omitempty"`
	// Failure は、プロセスの起動か実行に失敗したままのときの、その失敗。ビルドだけの失敗（BuildError）では nil。
	Failure *ProcessFailure `json:"failure,omitempty"`
	// StateError は、Cluster.Status がこのコンポーネントの状態を読めなかった理由（コンテナのエージェントにつながらないなど）。
	// 読めれば空。読めなければ、State、Process、Build は空で、動いているかは分からない。
	StateError string `json:"stateError,omitempty"`
	// LaunchArgs は、最後の起動での引数の渡し方と、ツールが変えた引数と渡した環境変数。まだ起動していなければ nil。
	LaunchArgs *LaunchArgsEvent `json:"launchArgs,omitempty"`
}

// LaunchArgsEvent は、最後の起動での引数の渡し方（domain.LaunchMode）と、合わせた結果（domain.ArgFit）と、変えてある設定値。
type LaunchArgsEvent struct {
	Mode        string               `json:"mode"`
	Adjustments []ArgAdjustmentEvent `json:"adjustments,omitempty"`
	Undecided   []UndecidedArgsEvent `json:"undecided,omitempty"`
	// Settings は、起動に使った、変えてある設定値。デフォルトから変えていなければ nil。
	Settings *SettingsEvent `json:"settings,omitempty"`
}

// SettingsEvent は、変えてある設定値（domain.Settings）。
type SettingsEvent struct {
	Flags        map[string]string `json:"flags,omitempty"`
	FeatureGates map[string]bool   `json:"featureGates,omitempty"`
}

// ArgAdjustmentEvent は、ツールが変えた引数か、渡した環境変数1つ（domain.ArgAdjustment）。
type ArgAdjustmentEvent struct {
	Action string `json:"action"`
	Arg    string `json:"arg"`
	Reason string `json:"reason,omitempty"`
}

// UndecidedArgsEvent は、変えるかを決められなかった引数か環境変数と理由（domain.UndecidedArgs）。Cause は、原因の種類が分からなければ空。
type UndecidedArgsEvent struct {
	Action string   `json:"action"`
	Args   []string `json:"args"`
	Reason string   `json:"reason"`
	Cause  string   `json:"cause,omitempty"`
}

func newLaunchArgsEvent(mode domain.LaunchMode, fit domain.ArgFit, settings domain.Settings) *LaunchArgsEvent {
	e := &LaunchArgsEvent{Mode: string(mode), Settings: newSettingsEvent(settings)}
	for _, a := range fit.Adjustments {
		e.Adjustments = append(e.Adjustments, ArgAdjustmentEvent{Action: string(a.Action), Arg: a.Arg, Reason: a.Reason})
	}
	for _, u := range fit.Undecided {
		e.Undecided = append(e.Undecided, UndecidedArgsEvent{Action: string(u.Action), Args: slices.Clone(u.Args), Reason: u.Reason, Cause: string(u.Cause)})
	}
	return e
}

// newSettingsEvent は、変えてある設定値を UI に配信する形にする。何も変えていなければ nil を返す。
func newSettingsEvent(s domain.Settings) *SettingsEvent {
	if len(s.Flags) == 0 && len(s.FeatureGates) == 0 {
		return nil
	}
	return &SettingsEvent{Flags: maps.Clone(s.Flags), FeatureGates: maps.Clone(s.FeatureGates)}
}

func componentStateEvent(name domain.ComponentName, state domain.ComponentState, build domain.BuildStatus, edit domain.EditVersionID, at time.Time, reason string, failure *ProcessFailure, args *LaunchArgsEvent) ComponentStateEvent {
	return ComponentStateEvent{
		Edit:       string(edit),
		Component:  string(name),
		State:      string(domain.DisplayState(state, build)),
		Process:    string(state),
		Build:      string(build.Phase),
		BuildError: build.Reason,
		Time:       at,
		Reason:     reason,
		Failure:    failure,
		LaunchArgs: args,
	}
}

// runStep は、手順の始まりと終わりを report に渡しながら fn を実行する。fn の失敗は、手順と対象を添えて
// errors.Is で判定できる形（%w）で返す。report が失敗したら、fn の成否にかかわらず、その時点でエラーを返す
// （呼び出し側の操作も、そこで止まる）。
func runStep(report func(ProgressEvent) error, s Step, target string, fn func() error) error {
	if err := report(ProgressEvent{Step: s, Target: target, Status: StatusStarted}); err != nil {
		return err
	}
	if err := fn(); err != nil {
		err = fmt.Errorf("%s %s: %w", s, target, err)
		if rerr := report(FailedProgress(s, target, err)); rerr != nil {
			return fmt.Errorf("%w (and %w)", err, rerr)
		}
		return err
	}
	return report(ProgressEvent{Step: s, Target: target, Status: StatusSucceeded})
}

// publish は v を encoding/json で data にして、kind のイベントとして配信する。
func publish(ctx context.Context, events port.EventPublisher, kind domain.UIEventKind, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s event: %w", kind, err)
	}
	if _, err := events.Publish(ctx, kind, data); err != nil {
		return fmt.Errorf("publish %s event: %w", kind, err)
	}
	return nil
}

// progressReporter は、手順の進み具合を配信する。
type progressReporter func(ctx context.Context, e ProgressEvent) error

// step は、進み具合を配信しながら fn を実行する（runStep）。
func (r progressReporter) step(ctx context.Context, s Step, target string, fn func() error) error {
	return runStep(func(e ProgressEvent) error { return r(ctx, e) }, s, target, fn)
}

// stepValue は step と同じく進み具合を配信しながら fn を実行し、fn が返した値を返す。失敗したときは T のゼロ値を返す。
// Go のメソッドは型引数を持てないので関数にしている。
func stepValue[T any](ctx context.Context, r progressReporter, s Step, target string, fn func() (T, error)) (T, error) {
	var v T
	err := r.step(ctx, s, target, func() error {
		var err error
		v, err = fn()
		return err
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return v, nil
}

// stateReadTimeout は、Status が1つのコンポーネントの状態を待つ上限。応えないエージェントが、ほかの状態を待たせ続けないようにする。
const stateReadTimeout = 5 * time.Second

// Status は、すべてのコンポーネントの今の状態を、起動の順に返す。全体図のページを開いたとき（開き直したとき）に、
// RelayStates の配信を待たずに今の表示を出すために使う。操作の途中でも待たずに答える。
// 失敗したプロセスの理由と終了コード（ProcessFailure）と、プロセスを止め終えられない理由は、RelayStates が受け取った変化から答える。
// 状態を読めないコンポーネントがあっても、ほかの状態は返し、読めない理由をその行に入れる（ComponentStateEvent.StateError）。
// エラーを返すのは、コンポーネントの一覧を読めないときと、ctx が終わったとき。
func (c *Cluster) Status(ctx context.Context) ([]ComponentStateEvent, error) {
	order, err := c.startOrder(ctx)
	if err != nil {
		return nil, err
	}
	now := c.now()
	out := make([]ComponentStateEvent, len(order))
	var wg sync.WaitGroup
	for i, name := range order {
		wg.Go(func() { out[i] = c.currentState(ctx, name, now) })
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("states of the components: %w", err)
	}
	return out, nil
}

// currentState は、name の今の状態を、Status の1行にして返す。
func (c *Cluster) currentState(ctx context.Context, name domain.ComponentName, now time.Time) ComponentStateEvent {
	ctx, cancel := context.WithTimeout(ctx, stateReadTimeout)
	defer cancel()
	state, build, err := c.readState(ctx, name)
	reason := ""
	if state == domain.StateShuttingDown {
		reason = c.state.unfinishedStop(name)
	}
	failure := c.withRetry(name, currentFailure(c.state.failure(name), state, build))
	e := componentStateEvent(name, state, build, c.state.edit(name), now, reason, failure, c.currentFit(name))
	if err != nil {
		e.StateError = err.Error()
	}
	return e
}

func (c *Cluster) readState(ctx context.Context, name domain.ComponentName) (domain.ComponentState, domain.BuildStatus, error) {
	state, err := c.processes.State(ctx, name)
	if err != nil {
		return "", domain.BuildStatus{}, fmt.Errorf("state of %s: %w", name, err)
	}
	build, err := c.builds.LastBuild(ctx, name)
	if err != nil {
		return "", domain.BuildStatus{}, fmt.Errorf("last build of %s: %w", name, err)
	}
	return state, build, nil
}

// withRetry は、name の失敗 f に、起動し直しをもう一度試す時刻（NoteRestartRetry）を入れたものを返す。f が nil なら nil。
func (c *Cluster) withRetry(name domain.ComponentName, f *ProcessFailure) *ProcessFailure {
	at := c.state.restartRetry(name)
	if f == nil || !c.now().Before(at) {
		return f
	}
	out := *f
	out.RetryAt = at
	return &out
}

// NoteRestartRetry は、自分で終わった name の起動し直し（RestartFailed）に失敗し、at にもう一度試すことを、その失敗と一緒に
// 画面に出す（ProcessFailure.RetryAt）。待っているあいだは、ほかの操作もできるので、進行中の操作（Restarting）にはしない。
func (c *Cluster) NoteRestartRetry(ctx context.Context, name domain.ComponentName, at time.Time) error {
	c.state.setRestartRetry(name, at)
	// 失敗したときの変化は、RelayStates があとから配信することがある。古いものとして捨てられないように、時刻を載せない。
	return publish(ctx, c.events, domain.UIEventComponentState, c.currentState(ctx, name, time.Time{}))
}

// RelayStates は、ProcessSupervisor の状態の変化を、domain.UIEventComponentState のイベントとして
// UI に配信し始める。プロセスの状態だけでなく、ビルドの状態の変化も、全体図に出す状態（domain.DisplayState）に
// して流す。購読を済ませてから戻るので、戻ったあとに起きた変化は取りこぼさない。
// ctx が終わるまで配信を続ける。配信に失敗しても、続く変化の配信は続ける。ctx が終わったら、ProcessSupervisor が
// 購読を閉じるのを待って、返すチャネルに最初の配信のエラー（なければ nil）を1つ送って閉じる。ctx が終わったあとの
// 配信の失敗は数えない。配信には ctx をそのまま渡すので、Publish が ctx に従って戻る限り、ctx が終わったあと
// このゴルーチンも待ち続けずに終わる。
func (c *Cluster) RelayStates(ctx context.Context) (<-chan error, error) {
	changes, err := c.processes.States(ctx)
	if err != nil {
		return nil, fmt.Errorf("subscribe component states: %w", err)
	}
	done := make(chan error, 1)
	go func() {
		defer close(done)
		var first error
		for change := range changes {
			failure := c.state.recordFailure(change)
			reason, unfinished := change.Reason, c.state.recordUnfinishedStop(change)
			if change.State == domain.StateShuttingDown {
				reason = unfinished
			}
			err := publish(ctx, c.events, domain.UIEventComponentState,
				componentStateEvent(change.Component, change.State, change.Build, c.state.edit(change.Component), change.Time, reason, c.withRetry(change.Component, failure), c.currentFit(change.Component)))
			if err != nil && first == nil && ctx.Err() == nil {
				first = err
			}
		}
		done <- first
	}()
	return done, nil
}

// TraceStepEvent は、domain.UIEventTraceStep のイベントの Data で、記録の途中のトレースに加わったステップ。
// 項目の名前は api/ui/v1 の TraceStep（ステップは api/trace/v1 の Step）の protojson の形にそろえる。
// ステップの値は含めない（大きくなりうるので、UI は TraceStore.LoadValues を引く API で別に読む）。
type TraceStepEvent struct {
	TraceID string    `json:"traceId"`
	Step    EventStep `json:"step"`
}

// EventStep は、イベントの Data の中のステップ（domain.Step）。
type EventStep struct {
	ID        string       `json:"id"`
	Probe     string       `json:"probe,omitempty"`
	Component string       `json:"component,omitempty"`
	Kind      string       `json:"kind,omitempty"`
	Function  string       `json:"function,omitempty"`
	Goroutine int64        `json:"goroutine,string,omitempty"`
	Time      time.Time    `json:"time,omitzero"`
	Stack     []EventFrame `json:"stack,omitempty"`
	Keys      []EventKey   `json:"keys,omitempty"`
}

// EventFrame は、イベントの Data の中のスタックの1フレーム（domain.Frame、api/common/v1 の Frame）。
type EventFrame struct {
	Function string `json:"function,omitempty"`
	File     string `json:"file,omitempty"`
	Line     int64  `json:"line,omitempty"`
}

// EventKey は、イベントの Data の中の関連付けのキー（domain.CorrelationKey）。
type EventKey struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// CurrentPositionEvent は、domain.UIEventCurrentPosition のイベントの Data で、処理が今通っている位置。
// 項目の名前は api/ui/v1 の CurrentPosition の protojson の形にそろえる。
type CurrentPositionEvent struct {
	TraceID   string `json:"traceId"`
	StepID    string `json:"stepId"`
	Component string `json:"component,omitempty"`
	// Frame は、通っている関数と行（ステップのスタックの先頭。スタックがなければ関数の名前だけ）。
	Frame EventFrame `json:"frame"`
	Time  time.Time  `json:"time,omitzero"`
}

// NewTraceStepEvent は、トレース id に加わったステップの trace-step のイベントの Data を作る。
func NewTraceStepEvent(id domain.TraceID, s domain.Step) TraceStepEvent {
	var stack []EventFrame
	for _, f := range s.Stack {
		stack = append(stack, eventFrame(f))
	}
	var keys []EventKey
	for _, k := range s.Keys {
		keys = append(keys, EventKey{Kind: string(k.Kind), Value: k.Value})
	}
	return TraceStepEvent{
		TraceID: string(id),
		Step: EventStep{
			ID:        string(s.ID),
			Probe:     string(s.Probe),
			Component: string(s.Component),
			Kind:      s.Kind,
			Function:  s.Function,
			Goroutine: int64(s.Goroutine),
			Time:      s.Time,
			Stack:     stack,
			Keys:      keys,
		},
	}
}

// TraceLossEvent は、domain.UIEventTraceLoss のイベントの Data で、記録の途中のトレースに加わった捨てた数の通知。
// 項目の名前は api/ui/v1 の TraceLoss（通知は api/trace/v1 の Loss）の protojson の形にそろえる。
type TraceLossEvent struct {
	TraceID string    `json:"traceId"`
	Loss    EventLoss `json:"loss"`
}

// EventLoss は、イベントの Data の中の捨てた数の通知（domain.TraceLoss）。
type EventLoss struct {
	ID        string    `json:"id"`
	Component string    `json:"component,omitempty"`
	Time      time.Time `json:"time,omitzero"`
	Count     int64     `json:"count,string,omitempty"`
}

// NewTraceLossEvent は、トレース id に加わった捨てた数の通知の trace-loss のイベントの Data を作る。
func NewTraceLossEvent(id domain.TraceID, l domain.TraceLoss) TraceLossEvent {
	return TraceLossEvent{
		TraceID: string(id),
		Loss:    EventLoss{ID: string(l.ID), Component: string(l.Lost.Component), Time: l.Lost.Time, Count: int64(l.Lost.Count)},
	}
}

// NewCurrentPositionEvent は、トレース id のステップが通った位置の current-position のイベントの Data を作る。
func NewCurrentPositionEvent(id domain.TraceID, s domain.Step) CurrentPositionEvent {
	frame := EventFrame{Function: s.Function}
	if len(s.Stack) > 0 {
		frame = eventFrame(s.Stack[0])
	}
	return CurrentPositionEvent{
		TraceID:   string(id),
		StepID:    string(s.ID),
		Component: string(s.Component),
		Frame:     frame,
		Time:      s.Time,
	}
}

func eventFrame(f domain.Frame) EventFrame {
	return EventFrame{Function: f.Function, File: f.File, Line: int64(f.Line)}
}

// PublishStep は、記録の途中のトレース id に足したステップを trace-step のイベントとして UI に配信し、続けて、
// その位置を current-position のイベントとして配信する。記録の側（Recorder）が、ステップを保存先に足したあとに呼ぶ
// （UI がイベントを受けて TraceService で読み直したときに、ステップがあるように）。
func PublishStep(ctx context.Context, events port.EventPublisher, id domain.TraceID, s domain.Step) error {
	if err := publish(ctx, events, domain.UIEventTraceStep, NewTraceStepEvent(id, s)); err != nil {
		return err
	}
	return publish(ctx, events, domain.UIEventCurrentPosition, NewCurrentPositionEvent(id, s))
}

// PublishLoss は、記録の途中のトレース id に足した捨てた数の通知を trace-loss のイベントとして UI に配信する。
// 位置を持たないので、current-position のイベントは配信しない。記録の側が、保存先に足したあとに呼ぶ。
func PublishLoss(ctx context.Context, events port.EventPublisher, id domain.TraceID, l domain.TraceLoss) error {
	return publish(ctx, events, domain.UIEventTraceLoss, NewTraceLossEvent(id, l))
}
