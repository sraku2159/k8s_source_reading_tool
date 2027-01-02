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
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// DefaultCaptureBudget は、コンポーネントのコンテナごとに残すスナップショットの大きさの合計（domain.CaptureDiskUsage、残した
// バイナリを含む）のデフォルトの上限（2 GiB）。
// スナップショット1つは圧縮して約 29MB（docs/experiments/0024-detail-cost.md の #420: zstd -3 で 232〜236MB が 28.8MB）なので、
// デフォルトの回数（関数ごとに3回）で関数を20個ほど指定しても収まる。
const DefaultCaptureBudget int64 = 2 << 30

// DetailedFunctionLister は、詳しく記録する関数の一覧を返す（*DetailedFunctions が満たす）。
type DetailedFunctionLister interface {
	List() []domain.DetailedFunction
}

// captureRun は、1回の記録でアタッチしたスナップショットのアタッチ（port.CaptureSession）と、届いたマークを持つ。
// スナップショットは記録の付け足しで、アタッチや計画に失敗しても記録は止めない（スナップショットを取らなかったマークを残す）。
type captureRun struct {
	// sessions は、アタッチしたもの（終わったプロセスのものは、closeEnded が除いて外す）。tried は、アタッチを試したプロセス（失敗した
	// ものも含む）。同じプロセスの起動が二度知らされても、取らなかったマークを重ねない。どちらも、記録の途中にアタッチすることがあるので、追跡のセッションと同じく Recording.mu で守る。
	sessions []captureAttachment
	tried    []domain.Process

	// closing は、終わったプロセスのアタッチを外している途中の goroutine（closeEnded）。Recording.mu を持って、Stop を始める前に足す。
	closing sync.WaitGroup

	// mu は、下のものを守る。
	mu    sync.Mutex
	marks []domain.CaptureMark
	skips []domain.CaptureSkipMark
	// closeErrs は、終わったプロセスのアタッチを外せなかったエラー。通知がすべて届いたか分からないので、close が返す。
	closeErrs []error
}

// captureAttachment は、component のプロセス1つへのスナップショットのアタッチ。done は、通知を読み終えたら閉じる。
type captureAttachment struct {
	port.CaptureSession
	component domain.ComponentName
	done      chan struct{}
}

// captureSettleLimit は、起動し直したプロセスにアタッチする前に、終わったプロセスのスナップショットの保存を待つ上限。待っている
// あいだ、起動し直すコンポーネントは動き出さないので、短くする。1つの保存は 0.1 秒ほど（docs/decisions/0019-detailed-functions.md）。
const captureSettleLimit = 5 * time.Second

// captureTarget は、スナップショットを取るプロセスと、そのプロセスでスナップショットを取る関数。
type captureTarget struct {
	process   domain.Process
	functions []domain.DetailedFunction
}

// captureTargets は、targets のうち詳しく記録する関数があるプロセスと、その関数を返す。純粋な関数。
func captureTargets(targets []Target, fns []domain.DetailedFunction) []captureTarget {
	var out []captureTarget
	for _, t := range targets {
		var own []domain.DetailedFunction
		for _, f := range fns {
			if f.Component == t.Process.Component {
				own = append(own, f)
			}
		}
		if len(own) > 0 {
			out = append(out, captureTarget{process: t.Process, functions: own})
		}
	}
	return out
}

// readBudget は、read があればそれを、なければ、いつも fixed を返す関数を返す。
func readBudget(read func() int64, fixed int64) func() int64 {
	if read != nil {
		return read
	}
	return func() int64 { return fixed }
}

// captureBudgets は、コンポーネントごとに、残しているスナップショットを引いた残りを、そのコンポーネントのアタッチの数で
// 割った値を返す。純粋な関数。
func captureBudgets(targets []captureTarget, stored []domain.Capture, budget int64) map[domain.ComponentName]int64 {
	used := captureUsage(stored)
	count := map[domain.ComponentName]int64{}
	for _, t := range targets {
		count[t.process.Component]++
	}
	out := map[domain.ComponentName]int64{}
	for c, n := range count {
		out[c] = (budget - used[c]) / n
	}
	return out
}

// captureUsage は、stored がディスクで使っている大きさを、コンポーネントごとに返す。残したバイナリは、ビルドごとに1回だけ
// 数える（domain.CaptureDiskUsage）。純粋な関数。
func captureUsage(stored []domain.Capture) map[domain.ComponentName]int64 {
	byComponent := map[domain.ComponentName][]domain.Capture{}
	for _, c := range stored {
		byComponent[c.Component] = append(byComponent[c.Component], c)
	}
	out := make(map[domain.ComponentName]int64, len(byComponent))
	for component, captures := range byComponent {
		out[component] = domain.CaptureDiskUsage(captures)
	}
	return out
}

// capturePlan は、関数ごとにスナップショットを取る回数（domain.DetailedFunction.CaptureLimit）と上限から計画を作る。純粋な関数。
func capturePlan(fns []domain.DetailedFunction, maxBytes int64) domain.CapturePlan {
	plan := domain.CapturePlan{MaxBytes: maxBytes}
	for _, f := range fns {
		plan.Targets = append(plan.Targets, domain.CaptureTarget{Function: f.Function, Limit: f.CaptureLimit()})
	}
	return plan
}

// remainingFunctions は、fns の回数（domain.DetailedFunction.CaptureLimit）から、同じ記録でもう取ったスナップショット marks の数を
// 引いて返す。残りのない関数は除く。回数は1回の記録で数えるので、起動し直したプロセスで数え直さない。純粋な関数。
func remainingFunctions(fns []domain.DetailedFunction, marks []domain.CaptureMark) []domain.DetailedFunction {
	taken := map[domain.DetailedFunctionKey]int{}
	for _, m := range marks {
		taken[domain.DetailedFunctionKey{Component: m.Component, Function: m.Function}]++
	}
	var out []domain.DetailedFunction
	for _, f := range fns {
		if f.Limit = f.CaptureLimit() - taken[f.Key()]; f.Limit > 0 {
			out = append(out, f)
		}
	}
	return out
}

// withRemaining は、ts の関数を remainingFunctions のものにし、取る関数のなくなったものを除いて返す。純粋な関数。
func withRemaining(ts []captureTarget, marks []domain.CaptureMark) []captureTarget {
	var out []captureTarget
	for _, t := range ts {
		if t.functions = remainingFunctions(t.functions, marks); len(t.functions) > 0 {
			out = append(out, t)
		}
	}
	return out
}

// capture は、targets のうち詳しく記録する関数があるプロセスにアタッチして、スナップショットを取る計画を渡す。記録を始めるときと、
// 記録の途中に起動し直したプロセスにアタッチするときに呼ぶ。回数は同じ記録でもう取った分を、大きさの上限は残している
// スナップショットの分を引いた残りにする。どちらも正しく引けるように、同じコンポーネントの終わったプロセスのスナップショットの保存が
// 終わるのを先に待つ（closeEnded）。Recorder に Captures がなければ何もしない。一度試したプロセスと、Stop を始めた
// あとでは何もしない。失敗は記録を止めず、関数ごとにスナップショットを取らなかったマークを残す。
func (rec *Recording) capture(ctx context.Context, targets []Target) {
	r := rec.r
	if r.captures == nil {
		return
	}
	ts := rec.untried(captureTargets(targets, rec.detailed))
	if len(ts) == 0 {
		return
	}
	rec.closeEnded(ctx, ts)
	marks, _ := rec.captures.result()
	if ts = withRemaining(ts, marks); len(ts) == 0 {
		return
	}
	stored, _, err := domain.SplitUnreadable(r.captures.List(ctx)) // 目録を読めないものも、大きさは stored に入っている。
	if err != nil {
		for _, t := range ts {
			rec.captures.skipAll(t, r.now(), domain.CaptureFailed)
		}
		return
	}
	budgets := captureBudgets(ts, stored, rec.captureBudget)
	for _, t := range ts {
		remaining := budgets[t.process.Component]
		if remaining <= 0 {
			rec.captures.skipAll(t, r.now(), domain.CaptureOverBudget)
			continue
		}
		s, err := r.attachCapture(ctx, t, remaining)
		if err != nil {
			rec.captures.skipAll(t, r.now(), domain.CaptureFailed)
			continue
		}
		if !rec.followCapture(s, t.process.Component) {
			_ = s.Close(context.WithoutCancel(ctx)) // 記録はもう終わるので、外せなくても知らせる先がない。
		}
	}
}

// untried は、ts のうちまだアタッチを試していないプロセスのものを返し、試したことにする。Stop を始めていれば何も返さない。
func (rec *Recording) untried(ts []captureTarget) []captureTarget {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.closed {
		return nil
	}
	var out []captureTarget
	for _, t := range ts {
		if !slices.Contains(rec.captures.tried, t.process) {
			rec.captures.tried = append(rec.captures.tried, t.process)
			out = append(out, t)
		}
	}
	return out
}

// closeEnded は、ts のコンポーネントにもうあるアタッチを外し、当たっていたスナップショットの保存が終わって、通知を読み終えるまで、
// captureSettleLimit を上限に待つ。上限が過ぎても、外すのと通知を読むのは裏で続け、あとから届いたスナップショットもマークにする（終わるのは
// close が待つ）。Cluster はコンポーネントごとにプロセスを1つだけ動かし、前のものを止めてから次を起動するので、
// 新しいプロセスにアタッチするときには、前のアタッチのプロセスはもうない。終わるのを待つだけにしないのは、デバッガが付いていて
// スナップショットを止めていたアタッチは、プロセスが終わっても閉じないため。
func (rec *Recording) closeEnded(ctx context.Context, ts []captureTarget) {
	rec.mu.Lock()
	if rec.closed {
		rec.mu.Unlock()
		return
	}
	var ended, kept []captureAttachment
	for _, s := range rec.captures.sessions {
		if slices.ContainsFunc(ts, func(t captureTarget) bool { return t.process.Component == s.component }) {
			ended = append(ended, s)
		} else {
			kept = append(kept, s)
		}
	}
	rec.captures.sessions = kept
	for _, s := range ended {
		rec.captures.closing.Go(func() { rec.captures.closeEnded(context.WithoutCancel(ctx), s, &rec.r.left) })
	}
	rec.mu.Unlock()
	settled, cancel := context.WithTimeout(ctx, captureSettleLimit)
	defer cancel()
	for _, s := range ended {
		select {
		case <-s.done:
		case <-settled.Done():
			return
		}
	}
}

// closeEnded は、終わったプロセスのアタッチ s を外し、残りの通知を読み終える。外せなければ、left に残し、そのエラーを覚える。
func (run *captureRun) closeEnded(ctx context.Context, s captureAttachment, left *leftAttachments) {
	if err := s.Close(ctx); err != nil {
		left.add(captureDetacher{s.CaptureSession})
		run.mu.Lock()
		run.closeErrs = append(run.closeErrs, fmt.Errorf("close the capture of the ended %s: %w", s.component, err))
		run.mu.Unlock()
	}
	<-s.done
}

// followCapture は、s の通知を読んでマークにする読み手を始める。Stop を始めていれば始めずに false を返す。
func (rec *Recording) followCapture(s port.CaptureSession, component domain.ComponentName) bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.closed {
		return false
	}
	rec.captures.follow(s, component)
	return true
}

// attachCapture は、t のプロセスにアタッチし、大きさの上限が maxBytes の計画を渡す。計画を渡せなければ外してエラーを返す。
func (r *Recorder) attachCapture(ctx context.Context, t captureTarget, maxBytes int64) (port.CaptureSession, error) {
	s, err := r.captures.Capture(ctx, t.process)
	if err != nil {
		return nil, err
	}
	if err := s.SetPlan(ctx, capturePlan(t.functions, maxBytes)); err != nil {
		return nil, r.left.detachAfter(ctx, captureDetacher{s}, err)
	}
	return s, nil
}

// skipAll は、t の関数ごとにスナップショットを取らなかったマークを残す。
func (run *captureRun) skipAll(t captureTarget, at time.Time, reason domain.CaptureSkipReason) {
	run.mu.Lock()
	defer run.mu.Unlock()
	for _, f := range t.functions {
		run.skips = append(run.skips, domain.CaptureSkipMark{Component: t.process.Component, Function: f.Function, At: at, Reason: reason})
	}
}

// follow は、s の通知を読んでマークにする読み手を始める。Recording.mu を持って、Stop を始める前に呼ぶ。
func (run *captureRun) follow(s port.CaptureSession, component domain.ComponentName) {
	done := make(chan struct{})
	run.sessions = append(run.sessions, captureAttachment{CaptureSession: s, component: component, done: done})
	go func() {
		defer close(done)
		for e := range s.Events() {
			run.add(component, e)
		}
	}()
}

func (run *captureRun) add(component domain.ComponentName, e domain.CaptureEvent) {
	run.mu.Lock()
	defer run.mu.Unlock()
	switch e.Kind {
	case domain.CaptureTaken:
		c := e.Capture
		run.marks = append(run.marks, domain.CaptureMark{
			Capture: c.ID, Component: c.Component, Function: c.Function, Goroutine: c.Goroutine, At: c.At, Paused: c.Paused,
		})
	case domain.CaptureSkipped:
		run.skips = append(run.skips, domain.CaptureSkipMark{
			Component: component, Function: e.Function, Goroutine: e.Goroutine, At: e.At, Reason: e.Reason,
		})
	}
}

// result は、いままでに届いたマークのコピーを返す。
func (run *captureRun) result() ([]domain.CaptureMark, []domain.CaptureSkipMark) {
	run.mu.Lock()
	defer run.mu.Unlock()
	return slices.Clone(run.marks), slices.Clone(run.skips)
}

// close は、sessions をすべてデタッチし、残りの通知を読み終える。外すのに失敗しても残りは外し、失敗したものは left に残す。記録の途中に外し始めたもの
// （closeEnded）が終わるのも待ち、そのエラーも返す。sessions は、Stop を始めたあとに Recording.mu を持って写した run.sessions
// （そのあとは増えない）。
func (run *captureRun) close(ctx context.Context, sessions []captureAttachment, left *leftAttachments) error {
	var errs []error
	for _, s := range sessions {
		if err := s.Close(ctx); err != nil {
			left.add(captureDetacher{s.CaptureSession})
			errs = append(errs, fmt.Errorf("close capture: %w", err))
		}
	}
	for _, s := range sessions {
		<-s.done
	}
	run.closing.Wait()
	run.mu.Lock()
	defer run.mu.Unlock()
	return errors.Join(append(errs, run.closeErrs...)...)
}

// linkCaptureMarks は、マークごとに同じ呼び出しを観測したステップ（domain.LinkCaptureStep）を入れ、At の順に並べて
// 返す。引数は変えない。純粋な関数。
func linkCaptureMarks(marks []domain.CaptureMark, skips []domain.CaptureSkipMark, steps []domain.Step) ([]domain.CaptureMark, []domain.CaptureSkipMark) {
	var outMarks []domain.CaptureMark
	for _, m := range marks {
		m.Step = domain.LinkCaptureStep(steps, m.Component, m.Function, m.Goroutine, m.At)
		outMarks = append(outMarks, m)
	}
	var outSkips []domain.CaptureSkipMark
	for _, s := range skips {
		if s.Goroutine != 0 {
			s.Step = domain.LinkCaptureStep(steps, s.Component, s.Function, s.Goroutine, s.At)
		}
		outSkips = append(outSkips, s)
	}
	slices.SortStableFunc(outMarks, func(a, b domain.CaptureMark) int { return a.At.Compare(b.At) })
	slices.SortStableFunc(outSkips, func(a, b domain.CaptureSkipMark) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.Function, b.Function))
	})
	return outMarks, outSkips
}

// linkSteps は、記録したイベントから、スナップショットと結びつけるのに要るフィールドだけのステップを作る。純粋な関数。
func linkSteps(events []domain.Event, ids []domain.StepID) []domain.Step {
	steps := make([]domain.Step, len(events))
	for i, e := range events {
		steps[i] = domain.Step{ID: ids[i], Component: e.Component, Function: e.Function, Goroutine: e.Goroutine, Time: e.Time}
	}
	return steps
}
