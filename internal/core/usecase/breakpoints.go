package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// debuggerDetachGrace は、操作を頼んだ相手がいなくなった（画面を閉じた、バックエンドが終わる）あと、デバッガを外し終えるのを待つ上限。
// バックエンドが終わるときの上限（10秒）の中で、この待ちのあとに Close が外せるよう、その半分にする。相手がいるあいだは、アダプターの上限
// （internal/adapter/debugger/agent）まで待つ。外したあとに観測する箇所を置き直すので、箇所が多いと10秒を超える。
const debuggerDetachGrace = 5 * time.Second

// BreakpointsConfig は Breakpoints の入力。
type BreakpointsConfig struct {
	Debugger port.Debugger
	// Targets は、アタッチするプロセス（Cluster が満たす）。コンポーネントの名前でプロセスを選ぶ。
	Targets TargetSource
	// Events は、止まったこと、続きを実行し始めたことの配信先。
	Events port.EventPublisher
	// Now は今の時刻。nil なら time.Now。
	Now func() time.Time
	// OnError は、止まったことを見張るゴルーチンが配信に失敗したときに呼ぶ。nil なら捨てる。
	OnError func(error)
	// Probes は、記録に使う観測する箇所の定義。行で置くブレークポイントが観測する箇所の行と重なるかを確かめるのに
	// 使う（BreakpointInfo.Overlaps）。nil なら確かめない。
	Probes port.ProbeCatalog
	// EditedLines は、書き換えのバージョンを重ねてビルドしたプロセスで、観測する箇所の行をバージョンの中身の行に移して比べる
	// （ブレークポイントの行はバージョンの中身の行）。nil なら移さない。
	EditedLines *EditedProbeLines
}

// BreakpointState は、ブレークポイントを動いているプロセスに置けているか（docs/decisions/0031-goal-store.md の
// 「動いていないコンポーネントの場所を、開いたゴールにあとから足す」）。
type BreakpointState string

const (
	// BreakpointPending は、場所を覚えたが、コンポーネントが動いていないので、まだ置いていないこと（準備中）。
	// 次に動いたときの Set か Refresh で置く。
	BreakpointPending BreakpointState = "pending"
	// BreakpointSet は、動いているプロセスに置いたこと（設定済み）。
	BreakpointSet BreakpointState = "set"
	// BreakpointFailed は、置こうとして置けなかったこと（失敗）。次に置こうとするとき（コンポーネントの起動、Replace）まで
	// この状態のままにする。
	BreakpointFailed BreakpointState = "failed"
)

// BreakpointInfo は置いたブレークポイント。
type BreakpointInfo struct {
	// ID はコンポーネントをまたいで一意。
	ID        domain.BreakpointID
	Component domain.ComponentName
	// Location は指定した位置。
	Location domain.Location
	// Overlaps は、Location と同じファイルと行にある、そのコンポーネントの観測する箇所。空でなければ、このブレーク
	// ポイントでは止まらない（eBPF の uprobe が同じアドレスの割り込みを先に受け取るため。
	// docs/experiments/0017-ebpf-delve-coexist.md の案A）。UI は「この行には観測する箇所があるので止まりません。
	// 1行ずらしてください」と知らせる。ブレークポイントは置いたままにする（Delve は置けたと返す）。
	// 関数の名前で置いたときは、関数の入口の観測する箇所とアドレスがずれて止まるので、確かめない。
	Overlaps []domain.ProbeID
	// State は、動いているプロセスに置けているか。
	State BreakpointState
	// Error は、State が BreakpointFailed のときの、置けなかった理由の元の文。
	Error string
	// Reason は、置けなかった理由のうち、決まったもの（BreakpointFailureReasonOf）。ほかの理由なら空。
	Reason BreakpointFailureReason
}

// BreakpointFailureReason は、ブレークポイントを置けなかった理由のうち、決まったものの名前。画面は、これで使う人に向けた文を選ぶ。
type BreakpointFailureReason string

const (
	// FunctionNotInBinary は、動いているバイナリにその関数がないこと（domain.ErrFunctionNotInBinary）。
	FunctionNotInBinary BreakpointFailureReason = "function-not-in-binary"
	// FileNotInBinary は、動いているバイナリにそのファイルが入っていないこと（domain.ErrFileNotInBinary）。
	FileNotInBinary BreakpointFailureReason = "file-not-in-binary"
	// LineNotInBinary は、その行に当たるコードがバイナリにないこと（domain.ErrLineNotInBinary）。
	LineNotInBinary BreakpointFailureReason = "line-not-in-binary"
)

// BreakpointFailureReasonOf は、置けなかったエラー err の理由の名前を返す。決まった理由でなければ空。
func BreakpointFailureReasonOf(err error) BreakpointFailureReason {
	switch {
	case errors.Is(err, domain.ErrFunctionNotInBinary):
		return FunctionNotInBinary
	case errors.Is(err, domain.ErrFileNotInBinary):
		return FileNotInBinary
	case errors.Is(err, domain.ErrLineNotInBinary):
		return LineNotInBinary
	}
	return ""
}

// clone は、Overlaps を複製した i を返す（呼び出し側が書き換えても、Breakpoints が持つ値は変わらない）。
func (i BreakpointInfo) clone() BreakpointInfo {
	i.Overlaps = slices.Clone(i.Overlaps)
	return i
}

// BreakpointStop は、ブレークポイントで止まっているコンポーネント。
type BreakpointStop struct {
	// Breakpoint は止まったブレークポイントの ID。止まった通知が届く前に外していたら空。
	Breakpoint domain.BreakpointID
	Component  domain.ComponentName
	Goroutine  domain.GoroutineID
	Time       time.Time
}

// BreakpointStoppedEvent は domain.UIEventBreakpointStopped のイベントの Data。
type BreakpointStoppedEvent struct {
	BreakpointID string    `json:"breakpointId,omitempty"`
	Component    string    `json:"component"`
	Goroutine    int64     `json:"goroutine,string"`
	Time         time.Time `json:"time"`
}

// BreakpointChangedEvent は domain.UIEventBreakpointChanged のイベントの Data。状態（State）か、観測する箇所との
// 重なり（Overlaps）が変わったブレークポイント。
type BreakpointChangedEvent struct {
	ID        string                  `json:"id"`
	Component string                  `json:"component"`
	Location  BreakpointEventLocation `json:"location"`
	Overlaps  []string                `json:"overlaps,omitempty"`
	State     string                  `json:"state"`
	Error     string                  `json:"error,omitempty"`
	Reason    string                  `json:"reason,omitempty"`
}

// BreakpointEventLocation は BreakpointChangedEvent の位置。
type BreakpointEventLocation struct {
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty,string"`
	Function string `json:"function,omitempty"`
}

// NewBreakpointChangedEvent は、i を domain.UIEventBreakpointChanged のイベントの Data にする。
func NewBreakpointChangedEvent(i BreakpointInfo) BreakpointChangedEvent {
	overlaps := make([]string, len(i.Overlaps))
	for k, p := range i.Overlaps {
		overlaps[k] = string(p)
	}
	return BreakpointChangedEvent{
		ID:        string(i.ID),
		Component: string(i.Component),
		Location:  BreakpointEventLocation{File: i.Location.File, Line: i.Location.Line, Function: i.Location.Function},
		Overlaps:  overlaps,
		State:     string(i.State),
		Error:     i.Error,
		Reason:    string(i.Reason),
	}
}

// BreakpointContinuedEvent は domain.UIEventBreakpointContinued のイベントの Data。
type BreakpointContinuedEvent struct {
	Component string    `json:"component"`
	Time      time.Time `json:"time"`
}

// Breakpoints は、コンポーネントをまたいでブレークポイントを置き、止まったら知らせ、止まっているコンポーネントの
// スタックと値を返し、続きを実行するユースケース。デバッガは、そのコンポーネントで最初のブレークポイントを置いた
// ときにアタッチし、最後のものを外したら外す（docs/decisions/0007-ebpf-main-tracing.md の「決めたこと」の4）。
//
// プロセスが起動し直されていたら（Targets のプロセスがアタッチしたときと違えば）、Set か Refresh のときに
// アタッチし直し、そのコンポーネントのブレークポイントを置き直す。
//
// 止まっていた時間も数える（PauseSource）。
type Breakpoints struct {
	debugger port.Debugger
	targets  TargetSource
	events   port.EventPublisher
	now      func() time.Time
	onError  func(error)
	probes   port.ProbeCatalog
	lines    *EditedProbeLines

	// mu は下のすべてを守る。デバッガの操作（アタッチ、置く、外す、続き）も mu を持ったまま行い、操作と配信の
	// 順序をそろえる。スタックと値の読み込みは時間がかかりうるので、mu を放してから行う。
	mu       sync.Mutex
	seq      int
	entries  map[domain.BreakpointID]*breakpointEntry
	attached map[domain.ComponentName]*attachment

	// pauseMu は paused と pauses を守る。mu はデバッガの操作のあいだも持つので、止まったことを数えるのも Pauses も待たせない
	// ように分ける。両方を取るときは mu を先に取る。
	pauseMu sync.Mutex
	// paused は、止まっているアタッチ。
	paused map[*attachment]struct{}
	pauses Pauses
	// pauseChanges は、pauses が変わったことを知らせる。
	pauseChanges notifier
}

type breakpointEntry struct {
	info BreakpointInfo
	seq  int
	// local は、アタッチしたデバッガの中での ID。置き直せていなければ空。
	local domain.BreakpointID
	// failure は、最後に置こうとして置けなかった理由。置けたら nil にする。
	failure error
}

// view は、e の今の状態を入れた BreakpointInfo を返す（呼び出し側が書き換えても、e は変わらない）。
func (e *breakpointEntry) view() BreakpointInfo {
	i := e.info.clone()
	i.State = entryState(e.local, e.failure)
	if i.State == BreakpointFailed {
		i.Error, i.Reason = e.failure.Error(), BreakpointFailureReasonOf(e.failure)
	}
	return i
}

// entryState は、デバッガの中での ID と置けなかった理由から、ブレークポイントの状態を決める。
func entryState(local domain.BreakpointID, failure error) BreakpointState {
	switch {
	case local != "":
		return BreakpointSet
	case failure != nil:
		return BreakpointFailed
	default:
		return BreakpointPending
	}
}

type attachment struct {
	process domain.Process
	session port.DebugSession
	// global は、デバッガの中での ID から Breakpoints の ID を引く。
	global map[domain.BreakpointID]domain.BreakpointID
	stop   *BreakpointStop
	// leaving は、外し始めたこと。外せなかったアタッチは、このまま attached に残し、次に使う前か閉じるときに外し直す（ptrace は
	// 1つのプロセスに1つなので、忘れると、そのプロセスには付け直せない）。leaving のものには、ブレークポイントを置かない。
	leaving bool
}

// NewBreakpoints は Breakpoints を返す。Debugger、Targets、Events のどれかがなければ error を返す。
func NewBreakpoints(cfg BreakpointsConfig) (*Breakpoints, error) {
	switch {
	case cfg.Debugger == nil:
		return nil, errors.New("breakpoints: missing Debugger")
	case cfg.Targets == nil:
		return nil, errors.New("breakpoints: missing Targets")
	case cfg.Events == nil:
		return nil, errors.New("breakpoints: missing Events")
	}
	b := &Breakpoints{
		debugger: cfg.Debugger,
		targets:  cfg.Targets,
		events:   cfg.Events,
		now:      cfg.Now,
		onError:  cfg.OnError,
		probes:   cfg.Probes,
		lines:    cfg.EditedLines,
		entries:  map[domain.BreakpointID]*breakpointEntry{},
		attached: map[domain.ComponentName]*attachment{},
		paused:   map[*attachment]struct{}{},
	}
	if b.now == nil {
		b.now = time.Now
	}
	if b.onError == nil {
		b.onError = func(error) {}
	}
	return b, nil
}

// Set は component の loc にブレークポイントを置く。loc は関数の名前か、ファイルと行を指定する（どちらもなければ
// domain.ErrInvalidArgument）。component が動いていなければ domain.ErrComponentNotRunning を返す。
func (b *Breakpoints) Set(ctx context.Context, component domain.ComponentName, loc domain.Location) (BreakpointInfo, error) {
	return b.set(ctx, component, loc, false)
}

// Prepare は、component が動いていれば Set と同じにブレークポイントを置く。動いていなければ、置かずに場所を覚えて
// 準備中（BreakpointPending）で返し、次に動いたときの Set か Refresh で置く（今のゴールがあるとき。
// docs/decisions/0031-goal-store.md）。動いているのに置けなければ、Set と同じに覚えずにエラーを返す。
func (b *Breakpoints) Prepare(ctx context.Context, component domain.ComponentName, loc domain.Location) (BreakpointInfo, error) {
	return b.set(ctx, component, loc, true)
}

// set は Set と Prepare の中身。remember なら、動いていないコンポーネントの場所を置かずに覚える。
func (b *Breakpoints) set(ctx context.Context, component domain.ComponentName, loc domain.Location, remember bool) (BreakpointInfo, error) {
	if loc.Function == "" && (loc.File == "" || loc.Line <= 0) {
		return BreakpointInfo{}, fmt.Errorf("set breakpoint: need a function or a file and line: %w", domain.ErrInvalidArgument)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	a, err := b.attach(ctx, component)
	if a == nil && remember && errors.Is(err, domain.ErrNotReady) {
		return b.add(ctx, component, loc, nil, "", nil).view(), nil
	}
	if a == nil {
		return BreakpointInfo{}, fmt.Errorf("set breakpoint in %s: %w", component, err)
	}
	if err != nil {
		// 起動し直したプロセスに、ほかのブレークポイントを置き直せなかった。この Set の成否とは分けて知らせる。
		b.onError(err)
	}
	bp, err := a.session.SetBreakpoint(ctx, loc)
	if err != nil {
		if !b.hasEntries(component) {
			if derr := b.detach(ctx, component, a); derr != nil {
				b.onError(fmt.Errorf("detach from %s: %w", component, derr))
			}
		}
		return BreakpointInfo{}, fmt.Errorf("set breakpoint in %s: %w", component, err)
	}
	return b.add(ctx, component, loc, a, bp.ID, nil).view(), nil
}

// add は、ブレークポイントを覚えて返す（mu を持って呼ぶ）。a が nil なら、デバッガにはまだ置いていない（動いていない
// コンポーネントの場所か、置けなかった場所で、次にアタッチしたときに置く）。failure は置けなかった理由（置けていれば nil）。
func (b *Breakpoints) add(ctx context.Context, component domain.ComponentName, loc domain.Location, a *attachment, local domain.BreakpointID, failure error) *breakpointEntry {
	b.seq++
	e := &breakpointEntry{
		info: BreakpointInfo{
			ID:        domain.BreakpointID(fmt.Sprintf("bp-%d", b.seq)),
			Component: component,
			Location:  loc,
			Overlaps:  b.overlaps(ctx, component, loc),
		},
		seq:     b.seq,
		failure: failure,
	}
	b.entries[e.info.ID] = e
	if a != nil {
		e.local = local
		a.global[local] = e.info.ID
	}
	return e
}

// Clear はブレークポイントを外す。知らない ID には domain.ErrNotFound を返す。そのコンポーネントの最後のものなら
// デバッガも外す（止まっていれば、そこで動き出す）。
func (b *Breakpoints) Clear(ctx context.Context, id domain.BreakpointID) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.entries[id]
	if !ok {
		return fmt.Errorf("clear breakpoint %s: %w", id, domain.ErrNotFound)
	}
	return b.clear(ctx, e)
}

// clear は e を外す（mu を持って呼ぶ）。そのコンポーネントの最後のものならデバッガも外す。
func (b *Breakpoints) clear(ctx context.Context, e *breakpointEntry) error {
	id, c := e.info.ID, e.info.Component
	a := b.attached[c]
	if process, _ := b.process(c); a != nil && a.process != process {
		// 先に忘れておき、消すものの状態の変化を配信しない。
		delete(b.entries, id)
		b.abandon(ctx, c, a)
		a = nil
	}
	if a != nil && e.local != "" {
		if err := a.session.ClearBreakpoint(ctx, e.local); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("clear breakpoint %s in %s: %w", id, c, err)
		}
		delete(a.global, e.local)
	}
	delete(b.entries, id)
	if a != nil && !b.hasEntries(c) {
		if err := b.detach(ctx, c, a); err != nil {
			return fmt.Errorf("clear breakpoint %s: detach from %s: %w", id, c, err)
		}
	}
	return nil
}

// BreakpointPlaceError は、Replace で今置けなかった場所と、そのエラー。
type BreakpointPlaceError struct {
	Place domain.GoalBreakpoint
	Err   error
}

// Replace は、置いたブレークポイントを places の場所だけにする（ゴールを切り替えたとき。docs/decisions/0031-goal-store.md
// の案B）。places にない前のブレークポイントは外し、places にある前のものは ID ごとそのまま残し（置けなかったものは
// 置き直す）、ほかの場所は新しく置く。
// 動いているコンポーネントには今置き、動いていないコンポーネントの場所は覚えておき、次に動いたときの Set か Refresh で
// 置く（Follow と同じ流れ）。places の場所のブレークポイントを places の順に返す。今置けなかった場所も覚えて返し
// （起動し直したプロセスに置き直せなかったときと同じ。Clear で外せる）、そのエラーを別に返す。同じ場所が2回あれば、
// 2回目は飛ばす。場所の指定がないもの（関数の名前もファイルと行もない）は覚えず、エラーだけを返す。前のブレークポイントを外せなかったときは、
// そのコンポーネントにデバッガをアタッチし直し（デバッガの中のブレークポイントを消すため）、エラーを OnError に渡す。
func (b *Breakpoints) Replace(ctx context.Context, places []domain.GoalBreakpoint) ([]BreakpointInfo, []BreakpointPlaceError) {
	b.mu.Lock()
	defer b.mu.Unlock()
	old := make(map[domain.GoalBreakpoint]*breakpointEntry, len(b.entries))
	for _, e := range b.entries {
		p := domain.GoalBreakpoint{Component: e.info.Component, Location: e.info.Location}
		if prev, ok := old[p]; !ok || e.seq < prev.seq {
			old[p] = e
		}
	}
	var (
		infos  []BreakpointInfo
		failed []BreakpointPlaceError
	)
	kept := make(map[domain.BreakpointID]bool, len(places))
	seen := make(map[domain.GoalBreakpoint]bool, len(places))
	for _, p := range places {
		if seen[p] {
			continue
		}
		seen[p] = true
		if e, ok := old[p]; ok {
			kept[e.info.ID] = true
			if err := b.retry(ctx, e); err != nil {
				failed = append(failed, BreakpointPlaceError{Place: p, Err: err})
			}
			infos = append(infos, e.view())
			continue
		}
		info, err := b.place(ctx, p)
		if err != nil {
			failed = append(failed, BreakpointPlaceError{Place: p, Err: err})
		}
		if info.ID == "" {
			continue
		}
		kept[info.ID] = true
		infos = append(infos, info)
	}
	// 新しく置いたあとで外すので、同じコンポーネントに残るものがあれば、デバッガを外してアタッチし直すことはない。
	for id, e := range b.entries {
		if !kept[id] {
			b.forget(ctx, e)
		}
	}
	return infos, failed
}

// retry は、置けなかった（BreakpointFailed の）e を、コンポーネントが動いていれば置き直す（mu を持って呼ぶ）。置けたか、
// 動いていないか、もともと置けなかったものでなければ nil を返す。置き直せなければ、理由を覚えてエラーを返す。
func (b *Breakpoints) retry(ctx context.Context, e *breakpointEntry) error {
	if e.local != "" || e.failure == nil {
		return nil
	}
	c := e.info.Component
	a, err := b.attach(ctx, c)
	switch {
	case a == nil && errors.Is(err, domain.ErrNotReady):
		return nil
	case a == nil:
		// アタッチできなかったことは、attach が failAll で覚えて配信した。
		return fmt.Errorf("set breakpoint in %s: %w", c, err)
	case err != nil:
		// アタッチし直したときに置き直し、e も置けなかった。
		if e.local == "" {
			return fmt.Errorf("set breakpoint in %s: %w", c, err)
		}
		b.onError(err)
	}
	if e.local != "" {
		// アタッチし直したときに置き直した。
		return nil
	}
	before := e.view()
	bp, err := a.session.SetBreakpoint(ctx, e.info.Location)
	if err != nil {
		e.failure = err
		b.changed(ctx, before, e)
		return fmt.Errorf("set breakpoint in %s: %w", c, err)
	}
	e.local, e.failure = bp.ID, nil
	a.global[bp.ID] = e.info.ID
	e.info.Overlaps = b.overlaps(ctx, c, e.info.Location)
	b.changed(ctx, before, e)
	return nil
}

// forget は e を外して忘れる（mu を持って呼ぶ）。デバッガの中から外せなければ、そのコンポーネントにデバッガをアタッチし直して
// 残りを置き直し、エラーを OnError に渡す。
func (b *Breakpoints) forget(ctx context.Context, e *breakpointEntry) {
	err := b.clear(ctx, e)
	if err == nil {
		return
	}
	b.onError(err)
	c := e.info.Component
	delete(b.entries, e.info.ID)
	a := b.attached[c]
	if a == nil || a.leaving {
		return // clear が外したか、外せなかった。外せなかったものは、次に使うときに外し直す。
	}
	if err := b.detach(ctx, c, a); err != nil {
		b.onError(fmt.Errorf("detach from %s: %w", c, err))
		b.failAll(ctx, c, fmt.Errorf("detach the debugger: %w", err))
		return
	}
	if b.hasEntries(c) {
		if _, err := b.attach(ctx, c); err != nil {
			b.onError(err)
		}
	}
}

// place は、p にブレークポイントを置いて覚える（mu を持って呼ぶ）。コンポーネントが動いていなければ、置かずに覚える。
// アタッチできないか置けなければ、置かずに覚えて、そのエラーとともに返す。場所の指定がなければ、覚えずにエラーを返す。
func (b *Breakpoints) place(ctx context.Context, p domain.GoalBreakpoint) (BreakpointInfo, error) {
	loc := p.Location
	if loc.Function == "" && (loc.File == "" || loc.Line <= 0) {
		return BreakpointInfo{}, fmt.Errorf("set breakpoint: need a function or a file and line: %w", domain.ErrInvalidArgument)
	}
	a, err := b.attach(ctx, p.Component)
	if a == nil {
		if errors.Is(err, domain.ErrNotReady) {
			return b.add(ctx, p.Component, loc, nil, "", nil).view(), nil
		}
		return b.add(ctx, p.Component, loc, nil, "", err).view(), fmt.Errorf("set breakpoint in %s: %w", p.Component, err)
	}
	if err != nil {
		b.onError(err)
	}
	bp, err := a.session.SetBreakpoint(ctx, loc)
	if err != nil {
		return b.add(ctx, p.Component, loc, nil, "", err).view(), fmt.Errorf("set breakpoint in %s: %w", p.Component, err)
	}
	return b.add(ctx, p.Component, loc, a, bp.ID, nil).view(), nil
}

// List は置いたブレークポイントを、置いた順に返す。
func (b *Breakpoints) List() []BreakpointInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	entries := slices.SortedFunc(maps.Values(b.entries), func(x, y *breakpointEntry) int { return cmp.Compare(x.seq, y.seq) })
	out := make([]BreakpointInfo, len(entries))
	for i, e := range entries {
		out[i] = e.view()
	}
	return out
}

// Stops は、今止まっているコンポーネントを名前の順に返す。ページを開き直したときに、配信を待たずに表示を出すのに使う。
func (b *Breakpoints) Stops() []BreakpointStop {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []BreakpointStop
	for _, a := range b.attached {
		if a.stop != nil {
			out = append(out, *a.stop)
		}
	}
	slices.SortFunc(out, func(x, y BreakpointStop) int { return cmp.Compare(x.Component, y.Component) })
	return out
}

// Pauses は PauseSource を満たす。
func (b *Breakpoints) Pauses() Pauses {
	b.pauseMu.Lock()
	defer b.pauseMu.Unlock()
	return b.pauses
}

// WatchPauses は PauseSource を満たす。
func (b *Breakpoints) WatchPauses(ctx context.Context) <-chan struct{} {
	return b.pauseChanges.watch(ctx)
}

// setPaused は、a が止まっているか（paused）を覚えて、止まっていた時間に入れる。mu がなくても呼べる。
func (b *Breakpoints) setPaused(a *attachment, paused bool) {
	b.pauseMu.Lock()
	if paused {
		b.paused[a] = struct{}{}
	} else {
		delete(b.paused, a)
	}
	b.pauses = b.pauses.Change(len(b.paused) > 0, time.Now()) // 経過を測るので、記録に使う時刻（now）ではなく time.Now にする。
	b.pauseMu.Unlock()
	b.pauseChanges.notify()
}

// Stack は、止まっているコンポーネントの、止まった goroutine のスタックと引数・ローカル変数を返す。
// depth が 0 以下なら、すべてのフレームを返す。止まっていなければ domain.ErrNotReady を返す。
func (b *Breakpoints) Stack(ctx context.Context, component domain.ComponentName, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	session, stop, err := b.stopped(component)
	if err != nil {
		return nil, nil, fmt.Errorf("stack of %s: %w", component, err)
	}
	frames, values, err := session.Stack(ctx, stop.Goroutine, depth)
	if err != nil {
		return nil, nil, fmt.Errorf("stack of %s: %w", component, err)
	}
	return frames, values, nil
}

// LoadValue は、止まっているコンポーネントの、まだ開いていない値の中身を開く。止まっていなければ domain.ErrNotReady を返す。
func (b *Breakpoints) LoadValue(ctx context.Context, component domain.ComponentName, ref domain.ValueRef) (domain.Value, error) {
	session, _, err := b.stopped(component)
	if err != nil {
		return domain.Value{}, fmt.Errorf("load value in %s: %w", component, err)
	}
	v, err := session.LoadValue(ctx, ref)
	if err != nil {
		return domain.Value{}, fmt.Errorf("load value in %s: %w", component, err)
	}
	return v, nil
}

// Continue は、止まっているコンポーネントの続きを実行する。止まっていなければ domain.ErrNotReady を返す。
func (b *Breakpoints) Continue(ctx context.Context, component domain.ComponentName) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.attached[component]
	if a == nil || a.stop == nil {
		return fmt.Errorf("continue %s: not stopped: %w", component, domain.ErrNotReady)
	}
	if err := a.session.Continue(ctx); err != nil {
		return fmt.Errorf("continue %s: %w", component, err)
	}
	b.resumed(ctx, component, a)
	return nil
}

// Refresh は、アタッチしたコンポーネントのプロセスが起動し直されていたらアタッチし直し、ブレークポイントを置き直す。
// 動いていないコンポーネントからはデバッガを外し、ブレークポイントは、次に動いたときの Set か Refresh まで残す。
// 前に外せなかったデバッガがあれば、外し直す。置き直せなかったブレークポイントと、外せなかったデバッガのエラーを、まとめて返す。
func (b *Breakpoints) Refresh(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var errs []error
	for _, c := range b.components() {
		if !b.hasEntries(c) {
			// ブレークポイントがないのに残っているのは、外せなかったアタッチ。外すだけで、付け直さない。
			process, _ := b.process(c)
			if _, err := b.current(ctx, c, process); err != nil {
				errs = append(errs, fmt.Errorf("refresh breakpoints in %s: %w", c, err))
			}
			continue
		}
		if _, err := b.attach(ctx, c); err != nil && !errors.Is(err, domain.ErrNotReady) {
			errs = append(errs, fmt.Errorf("refresh breakpoints in %s: %w", c, err))
		}
	}
	return errors.Join(errs...)
}

// Follow は、記録の対象が変わるたびに（w.WatchTargets の通知）Refresh を呼び、起動し直したプロセスにアタッチ
// 直してブレークポイントを置き直す（#342）。Refresh のエラーは OnError に渡して続ける。ctx が終わるまで戻らず、
// ctx のエラーを返す。組み立てる側が、Breakpoints を作ったあとに別のゴルーチンで動かす。
func (b *Breakpoints) Follow(ctx context.Context, w TargetWatcher) error {
	for range w.WatchTargets(ctx) {
		if err := b.Refresh(ctx); err != nil {
			b.onError(err)
		}
	}
	return ctx.Err()
}

// Close は、すべてのコンポーネントからデバッガを外し（前に外せなかったものも外し直す）、ブレークポイントを忘れる。止まっていたものは
// 動き出す。待つのは ctx が終わるまで。コンポーネントごとに同時に外す。1つのエージェントが応えなくても、ほかを止めたまま残さないため。
func (b *Breakpoints) Close(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	// 先に忘れておき、消すものの状態の変化を配信しない。
	clear(b.entries)
	components := slices.Sorted(maps.Keys(b.attached))
	failed := make([]error, len(components))
	var wg sync.WaitGroup
	for i, c := range components {
		a := b.attached[c]
		b.leave(ctx, c, a)
		wg.Go(func() { failed[i] = a.session.Detach(ctx) })
	}
	wg.Wait()
	var errs []error
	for i, c := range components {
		b.left(ctx, c, b.attached[c], failed[i])
		if failed[i] != nil {
			errs = append(errs, fmt.Errorf("detach from %s: %w", c, failed[i]))
		}
	}
	return errors.Join(errs...)
}

// stopped は、止まっているコンポーネントのアタッチと止まった位置を返す。
func (b *Breakpoints) stopped(component domain.ComponentName) (port.DebugSession, BreakpointStop, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.attached[component]
	if a == nil || a.stop == nil {
		return nil, BreakpointStop{}, fmt.Errorf("not stopped: %w", domain.ErrNotReady)
	}
	return a.session, *a.stop, nil
}

// attach は、component の今のプロセスにアタッチした状態にして返す（mu を持って呼ぶ）。アタッチしたときと
// プロセスが違えば外してアタッチし直し、そのコンポーネントのブレークポイントを置き直す。動いていなければ、
// デタッチして nil と domain.ErrComponentNotRunning を返す。前に外せなかったデバッガが今のプロセスに残っていて、また外せなければ、
// nil とそのエラーを返す。アタッチできたのに置き直せないブレークポイントがあれば、アタッチとともに、そのエラーを返す。
func (b *Breakpoints) attach(ctx context.Context, component domain.ComponentName) (*attachment, error) {
	process, ok := b.process(component)
	a, err := b.current(ctx, component, process)
	if err != nil {
		b.failAll(ctx, component, err)
		return nil, err
	}
	if a != nil {
		return a, nil
	}
	if !ok {
		return nil, fmt.Errorf("%s: %w", component, domain.ErrComponentNotRunning)
	}
	session, err := b.debugger.Attach(ctx, process)
	if err != nil {
		err = fmt.Errorf("attach debugger: %w", err)
		b.failAll(ctx, component, err)
		return nil, err
	}
	a = &attachment{process: process, session: session, global: map[domain.BreakpointID]domain.BreakpointID{}}
	b.attached[component] = a
	go b.watch(context.WithoutCancel(ctx), component, a)

	var errs []error
	for _, e := range b.ordered(component) {
		before := e.view()
		bp, err := session.SetBreakpoint(ctx, e.info.Location)
		if err != nil {
			e.failure = err
			errs = append(errs, fmt.Errorf("set breakpoint %s again: %w", e.info.ID, err))
		} else {
			e.local, e.failure = bp.ID, nil
			a.global[bp.ID] = e.info.ID
			// 動いていないあいだに覚えた場所は、観測する箇所と重なるかをまだ確かめていない。
			e.info.Overlaps = b.overlaps(ctx, component, e.info.Location)
		}
		b.changed(ctx, before, e)
	}
	return a, errors.Join(errs...)
}

// failAll は、component のブレークポイントを、置けなかった（理由は failure）ことにする（mu を持って呼ぶ）。
func (b *Breakpoints) failAll(ctx context.Context, component domain.ComponentName, failure error) {
	for _, e := range b.ordered(component) {
		before := e.view()
		e.local, e.failure = "", failure
		b.changed(ctx, before, e)
	}
}

// changed は、e の状態か観測する箇所との重なりが before から変わっていれば、そのことを配信する（mu を持って呼ぶ）。
func (b *Breakpoints) changed(ctx context.Context, before BreakpointInfo, e *breakpointEntry) {
	after := e.view()
	if after.State == before.State && after.Error == before.Error && slices.Equal(after.Overlaps, before.Overlaps) {
		return
	}
	if err := publish(ctx, b.events, domain.UIEventBreakpointChanged, NewBreakpointChangedEvent(after)); err != nil {
		b.onError(err)
	}
}

// ordered は、component のブレークポイントを置いた順に返す（mu を持って呼ぶ）。配信の順をそろえるため。
func (b *Breakpoints) ordered(component domain.ComponentName) []*breakpointEntry {
	var out []*breakpointEntry
	for _, e := range b.entries {
		if e.info.Component == component {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(x, y *breakpointEntry) int { return cmp.Compare(x.seq, y.seq) })
	return out
}

// current は、component の今のプロセス process（動いていなければゼロ値）へのアタッチを返す（mu を持って呼ぶ）。なければ nil を返す。
// 使えないアタッチ（前のプロセスへのもの、前に外せなかったもの）は外す。今のプロセスに残っているのに外せなければ、エラーを返す。
func (b *Breakpoints) current(ctx context.Context, component domain.ComponentName, process domain.Process) (*attachment, error) {
	a := b.attached[component]
	switch {
	case a == nil:
		return nil, nil
	case a.process != process:
		b.abandon(ctx, component, a)
		return nil, nil
	case !a.leaving:
		return a, nil
	}
	if err := b.detach(ctx, component, a); err != nil {
		return nil, fmt.Errorf("detach the debugger left from before: %w", err)
	}
	return nil, nil
}

// abandon は、プロセスがもう終わっているアタッチ a を外して忘れる（mu を持って呼ぶ）。付け直す相手がいないので、外せなくても
// 覚えておかず、エラーも問わない。
func (b *Breakpoints) abandon(ctx context.Context, component domain.ComponentName, a *attachment) {
	_ = b.detach(ctx, component, a)
	delete(b.attached, component)
}

// detach は、component からデバッガを外す（mu を持って呼ぶ）。操作を頼んだ相手がいなくなっても（ctx が終わっても）、
// debuggerDetachGrace を上限に外す。外さなければ、デバッガが付いたまま、だれも外せなくなる。
func (b *Breakpoints) detach(ctx context.Context, component domain.ComponentName, a *attachment) error {
	ctx, cancel := outlive(ctx, debuggerDetachGrace)
	defer cancel()
	return b.detachWithin(ctx, component, a)
}

// outlive は、ctx が終わってから grace だけ長く続くコンテキストを返す。
func outlive(ctx context.Context, grace time.Duration) (context.Context, context.CancelFunc) {
	longer, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		t := time.NewTimer(grace)
		defer t.Stop()
		select {
		case <-t.C:
			cancel()
		case <-longer.Done():
		}
	})
	return longer, func() { stop(); cancel() }
}

// detachWithin は、ctx が終わるまでを上限に、component からデバッガを外す（mu を持って呼ぶ）。止まっていれば、続きを実行し始めたことを
// 配信する。外せなければ、次に外し直すまで attached に残す（attachment.leaving）。
func (b *Breakpoints) detachWithin(ctx context.Context, component domain.ComponentName, a *attachment) error {
	b.leave(ctx, component, a)
	err := a.session.Detach(ctx)
	b.left(ctx, component, a, err)
	return err
}

// leave は、component からデバッガを外し始めることを記録し、置いていたブレークポイントの状態の変化を配信する（mu を持って呼ぶ）。
func (b *Breakpoints) leave(ctx context.Context, component domain.ComponentName, a *attachment) {
	a.leaving = true
	for _, e := range b.ordered(component) {
		before := e.view()
		e.local = ""
		b.changed(ctx, before, e)
	}
}

// left は、a を外した結果 err を記録する（mu を持って呼ぶ）。
func (b *Breakpoints) left(ctx context.Context, component domain.ComponentName, a *attachment, err error) {
	if err == nil {
		delete(b.attached, component)
	}
	if a.stop != nil {
		b.resumed(ctx, component, a)
	}
}

// resumed は、a が動き出したことを記録して配信する（mu を持って呼ぶ）。
func (b *Breakpoints) resumed(ctx context.Context, component domain.ComponentName, a *attachment) {
	a.stop = nil
	b.setPaused(a, false)
	err := publish(ctx, b.events, domain.UIEventBreakpointContinued,
		BreakpointContinuedEvent{Component: string(component), Time: b.now()})
	if err != nil {
		b.onError(err)
	}
}

// watch は、a の止まった通知を読み、止まったことを記録して配信する。通知のチャネルが閉じたら（外した、
// プロセスが終わった）終わる。
func (b *Breakpoints) watch(ctx context.Context, component domain.ComponentName, a *attachment) {
	for ev := range a.session.Stopped() {
		b.setPaused(a, true) // ほかのコンポーネントにアタッチしているあいだは mu を取れないので、先に数え始める。
		b.mu.Lock()
		if b.attached[component] != a || a.leaving {
			b.setPaused(a, false)
		} else {
			a.stop = &BreakpointStop{Breakpoint: a.global[ev.Breakpoint], Component: component, Goroutine: ev.Goroutine, Time: ev.Time}
			b.setPaused(a, true) // mu を待つあいだに、前の止まりの resumed が消していることがある。
			err := publish(ctx, b.events, domain.UIEventBreakpointStopped, BreakpointStoppedEvent{
				BreakpointID: string(a.stop.Breakpoint),
				Component:    string(component),
				Goroutine:    int64(ev.Goroutine),
				Time:         ev.Time,
			})
			if err != nil {
				b.onError(err)
			}
		}
		b.mu.Unlock()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.attached[component] == a && a.stop != nil {
		b.resumed(ctx, component, a)
	}
}

// process は、component の今のプロセスを返す。
func (b *Breakpoints) process(component domain.ComponentName) (domain.Process, bool) {
	for _, t := range b.targets.Targets() {
		if t.Process.Component == component {
			return t.Process, true
		}
	}
	return domain.Process{}, false
}

// overlaps は、component の loc と同じ行にある観測する箇所を返す。観測する箇所の定義を読めなければ OnError に渡し、
// 空を返す（ブレークポイントを置くことは妨げない）。
func (b *Breakpoints) overlaps(ctx context.Context, component domain.ComponentName, loc domain.Location) []domain.ProbeID {
	if b.probes == nil || loc.File == "" {
		return nil
	}
	targets := b.targets.Targets()
	i := slices.IndexFunc(targets, func(t Target) bool { return t.Process.Component == component })
	if i < 0 {
		return nil
	}
	probes, err := b.probes.ProbesFor(ctx, component, targets[i].Source)
	if err == nil {
		probes, _, err = b.lines.Move(ctx, targets[i].Source, targets[i].Edit, probes)
	}
	if err != nil {
		b.onError(fmt.Errorf("check probes on the breakpoint line in %s: %w", component, err))
		return nil
	}
	return overlappingProbes(loc, probes)
}

// overlappingProbes は、probes のうち、行で指定した loc と同じファイルと行を観測するものの ID を、probes の順に返す。
// 関数の入口と戻りを観測するもの（File が空）は含めない。
func overlappingProbes(loc domain.Location, probes []domain.Probe) []domain.ProbeID {
	var out []domain.ProbeID
	for _, p := range probes {
		if p.File != "" && p.File == loc.File && p.Line == loc.Line {
			out = append(out, p.ID)
		}
	}
	return out
}

// hasEntries は、component にブレークポイントが残っているかを返す（mu を持って呼ぶ）。
func (b *Breakpoints) hasEntries(component domain.ComponentName) bool {
	for _, e := range b.entries {
		if e.info.Component == component {
			return true
		}
	}
	return false
}

// components は、ブレークポイントのあるコンポーネントとアタッチしたコンポーネントを、名前の順に返す（mu を持って呼ぶ）。
func (b *Breakpoints) components() []domain.ComponentName {
	var out []domain.ComponentName
	for _, e := range b.entries {
		out = append(out, e.info.Component)
	}
	for c := range b.attached {
		out = append(out, c)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
