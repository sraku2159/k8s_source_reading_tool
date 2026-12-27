package usecase

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// GoalCapturesConfig は GoalCaptures の入力。どれも要る。
type GoalCapturesConfig struct {
	Goals *Goals
	// Traces は、ゴールに結んだトレースを読み、スナップショットのマーク（TraceResult.Captures）を引くのに使う。
	Traces port.TraceStore
	// Captures は、関数の入口で取ったスナップショットの目録。
	Captures port.CaptureStore
}

// GoalCaptures は、ゴールに結んだトレースに付いた、詳しく記録する関数の入口で取ったスナップショットを集めるユースケース
// （docs/decisions/0031-goal-store.md の「関数の入口のスナップショットをゴールに出す」）。ゴールにはスナップショットの ID を
// 持たせず、結んだトレースのマークから引く。
type GoalCaptures struct {
	goals    *Goals
	traces   port.TraceStore
	captures port.CaptureStore
}

// NewGoalCaptures は GoalCaptures を返す。入力に欠けがあれば error を返す。
func NewGoalCaptures(cfg GoalCapturesConfig) (*GoalCaptures, error) {
	switch {
	case cfg.Goals == nil:
		return nil, errors.New("goal captures: missing Goals")
	case cfg.Traces == nil:
		return nil, errors.New("goal captures: missing Traces")
	case cfg.Captures == nil:
		return nil, errors.New("goal captures: missing Captures")
	}
	return &GoalCaptures{goals: cfg.Goals, traces: cfg.Traces, captures: cfg.Captures}, nil
}

// List は、ゴール goal に結んだトレースのマークが指すスナップショットのうち、目録に残っているものを、目録の順
// （port.CaptureStore.List）で返す。見つからないトレース（消したものなど）は飛ばし、記録の途中のトレース（Result がない）は
// まだマークがないので何も足さない。消したスナップショットは目録にないので出ない。知らないゴールには domain.ErrNotFound を返す。
// 結んだトレースと、そのスナップショットの目録に読めないものがあれば、読めた分を *domain.UnreadableError と一緒に返す。
func (c *GoalCaptures) List(ctx context.Context, goal domain.GoalID) ([]domain.Capture, error) {
	g, err := c.goals.Get(ctx, goal)
	if err != nil {
		return nil, fmt.Errorf("list goal captures: %w", err)
	}
	ids := map[domain.CaptureID]bool{}
	var unreadable []domain.Unreadable
	for _, id := range g.Traces {
		t, broken, err := domain.SplitUnreadable(c.traces.Get(ctx, id))
		switch {
		case errors.Is(err, domain.ErrNotFound):
			continue
		case err != nil:
			return nil, fmt.Errorf("list goal captures: trace %s: %w", id, err)
		}
		unreadable = append(unreadable, broken...)
		for _, m := range captureMarks(t) {
			ids[m.Capture] = true
		}
	}
	all, broken, err := domain.SplitUnreadable(c.captures.List(ctx))
	if err != nil {
		return nil, fmt.Errorf("list goal captures: %w", err)
	}
	for _, u := range broken {
		if ids[domain.CaptureID(u.ID)] {
			unreadable = append(unreadable, u)
		}
	}
	return keepCaptures(all, ids), domain.NewUnreadableError(unreadable)
}

// captureMarks は、トレース t に付いたスナップショットのマークを返す。記録の途中（Result がない）なら空。
func captureMarks(t domain.Trace) []domain.CaptureMark {
	if t.Result == nil {
		return nil
	}
	return t.Result.Captures
}

// keepCaptures は、all のうち ID が ids にあるものを、all の順で返す。all は書き換えない。
func keepCaptures(all []domain.Capture, ids map[domain.CaptureID]bool) []domain.Capture {
	var out []domain.Capture
	for _, c := range all {
		if ids[c.ID] {
			out = append(out, c)
		}
	}
	return out
}
