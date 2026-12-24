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

// captureRun は、1回の記録で取り付けたスナップショットの取り付け（port.CaptureSession）と、届いたマークを持つ。
// スナップショットは記録の付け足しで、取り付けや計画に失敗しても記録は止めない（スナップショットを取らなかったマークを残す）。
type captureRun struct {
	sessions []port.CaptureSession
	wg       sync.WaitGroup

	mu    sync.Mutex
	marks []domain.CaptureMark
	skips []domain.CaptureSkipMark
}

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

// captureBudgets は、コンポーネントごとに、残しているスナップショットを引いた残りを、そのコンポーネントの取り付けの数で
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

// startCaptures は、targets のうち詳しく記録する関数があるプロセスに取り付けてスナップショットを取る計画を渡す。
// captures か detailed が nil なら何もしない。失敗は記録を止めず、関数ごとにスナップショットを取らなかったマークを残す。
func (r *Recorder) startCaptures(ctx context.Context, targets []Target) *captureRun {
	run := &captureRun{}
	if r.captures == nil || r.detailed == nil {
		return run
	}
	ts := captureTargets(targets, r.detailed.List())
	if len(ts) == 0 {
		return run
	}
	stored, err := r.captures.List(ctx)
	if err != nil {
		for _, t := range ts {
			run.skipAll(t, r.now(), domain.CaptureFailed)
		}
		return run
	}
	budgets := captureBudgets(ts, stored, r.captureBudget)
	for _, t := range ts {
		remaining := budgets[t.process.Component]
		if remaining <= 0 {
			run.skipAll(t, r.now(), domain.CaptureOverBudget)
			continue
		}
		s, err := r.captures.Capture(ctx, t.process)
		if err != nil {
			run.skipAll(t, r.now(), domain.CaptureFailed)
			continue
		}
		if err := s.SetPlan(ctx, capturePlan(t.functions, remaining)); err != nil {
			_ = s.Close(context.WithoutCancel(ctx))
			run.skipAll(t, r.now(), domain.CaptureFailed)
			continue
		}
		run.follow(s, t.process.Component)
	}
	return run
}

// skipAll は、t の関数ごとにスナップショットを取らなかったマークを残す。
func (run *captureRun) skipAll(t captureTarget, at time.Time, reason domain.CaptureSkipReason) {
	run.mu.Lock()
	defer run.mu.Unlock()
	for _, f := range t.functions {
		run.skips = append(run.skips, domain.CaptureSkipMark{Component: t.process.Component, Function: f.Function, At: at, Reason: reason})
	}
}

// follow は、s の知らせを読んでマークにする読み手を始める。
func (run *captureRun) follow(s port.CaptureSession, component domain.ComponentName) {
	run.sessions = append(run.sessions, s)
	run.wg.Add(1)
	go func() {
		defer run.wg.Done()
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

// close は、すべての取り付けを外し、残りの知らせを読み終える。外すのに失敗しても残りは外す。
func (run *captureRun) close(ctx context.Context) error {
	var errs []error
	for _, s := range run.sessions {
		if err := s.Close(ctx); err != nil {
			errs = append(errs, fmt.Errorf("close capture: %w", err))
		}
	}
	run.wg.Wait()
	return errors.Join(errs...)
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
