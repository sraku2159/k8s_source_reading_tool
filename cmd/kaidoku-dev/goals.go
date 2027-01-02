package main

import (
	"context"
	"log/slog"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// goalParts は、newGoalAPI が組み立てたゴールの設定と、今のゴールと結んだ操作。
type goalParts struct {
	api httpapi.GoalConfig
	// breakpoints はブレークポイントの操作。使えないときは nil。
	breakpoints httpapi.Breakpoints
	// probes は観測する箇所を変える操作。記録を組み立てないときは nil。
	probes httpapi.Probes
}

// newGoalAPI は、ゴールの設定を組み立てる。breakpoints（ブレークポイントを使えないときは nil）があれば、置く・外すを
// 今のゴールに残す（docs/decisions/0031-goal-store.md の案B）。editor（記録を組み立てないときは nil）もあれば、観測する箇所も、
// ゴールを開くとそのゴールのものに入れ替え、足す・外す・戻すを今のゴールに残す（0031 の「観測する箇所をゴールごとに持つ形」）。
// nil の *usecase.Breakpoints や *usecase.ProbeEditor を interface に入れない（nil でない interface になるため）。
func newGoalAPI(opts options, shared sharedParts, breakpoints *usecase.Breakpoints, editor *usecase.ProbeEditor) (goalParts, error) {
	captures, err := newGoalCaptures(shared.goals, shared.traces, opts.captures)
	if err != nil {
		return goalParts{}, err
	}
	out := goalParts{api: httpapi.GoalConfig{Store: shared.goals, Captures: captures}}
	if editor != nil {
		out.probes = editor
	}
	if breakpoints == nil {
		return out, nil
	}
	current, err := usecase.NewGoalBreakpoints(usecase.GoalBreakpointsConfig{Goals: shared.goals, Breakpoints: breakpoints, Probes: editor})
	if err != nil {
		return goalParts{}, err
	}
	out.api.Current, out.breakpoints = current, current
	if editor != nil {
		if out.probes, err = usecase.NewGoalProbeEditor(editor, current); err != nil {
			return goalParts{}, err
		}
	}
	return out, nil
}

// newNotes は登録された保存先からメモの操作（usecase.Notes）を組み立てる。
func newNotes(env Env, opts options) (*usecase.Notes, error) {
	store, err := noteStores.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	return usecase.NewNotes(store)
}

// moveGoalNotes はゴールの中に保存してあるメモを、独立したメモにコピーする（docs/decisions/0043-notes.md）。元の本文は残り、次の起動で
// 続きからやり直すので、できなくても起動は続け、ログに書く。
func moveGoalNotes(ctx context.Context, goals *usecase.Goals, log *slog.Logger) {
	moved, err := goals.MoveNotes(ctx)
	if moved > 0 {
		log.InfoContext(ctx, "copied the notes in goals to separate notes", "notes", moved)
	}
	if err != nil {
		log.WarnContext(ctx, "could not copy every note in goals; it will be tried again at the next start", "err", err)
	}
}

// newGoals は登録された保存先からゴールの操作（usecase.Goals）を組み立てる。ゴールを消すと、notes のメモからそのゴールを外す。
func newGoals(env Env, opts options, notes *usecase.Notes) (*usecase.Goals, error) {
	store, err := goalStores.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	return usecase.NewGoals(usecase.GoalsConfig{Store: store, Notes: notes})
}

// newGoalCaptures は、ゴールに結んだトレースに付いた、関数の入口で取ったスナップショットを集める操作を組み立てる。
// captures が nil なら（関数の入口でスナップショットを取らない起動）組み立てず nil を返す。
// nil の *usecase.GoalCaptures を interface に入れない（nil でない interface になるため）よう、httpapi の型で返す。
func newGoalCaptures(goals *usecase.Goals, traces port.TraceStore, captures port.CaptureStore) (httpapi.GoalCaptures, error) {
	if captures == nil {
		return nil, nil
	}
	return usecase.NewGoalCaptures(usecase.GoalCapturesConfig{Goals: goals, Traces: traces, Captures: captures})
}
