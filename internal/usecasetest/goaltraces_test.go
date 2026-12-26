package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newPlainGoals は、時刻を決めない Goals を返す。
func newPlainGoals(t *testing.T) *usecase.Goals {
	t.Helper()
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: goalstorefake.New()})
	if err != nil {
		t.Fatal(err)
	}
	return goals
}

func createGoal(t *testing.T, goals *usecase.Goals, title string) domain.GoalID {
	t.Helper()
	id, err := goals.Create(t.Context(), usecase.GoalChange{Goal: domain.Goal{Title: title}})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// トレースはゴールに足した順に残り、同じトレースは1回だけ入る。足す前に読んだバージョンで保存しても競合にならず、トレースは残る。
func TestAddTraceToGoal(t *testing.T) {
	goals := newPlainGoals(t)
	ctx := t.Context()
	id := createGoal(t, goals, "Pod ができるまで")
	read, err := goals.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	base := goals.Revision(read)

	for _, trace := range []domain.TraceID{"t1", "t2", "t1"} {
		if err := goals.AddTrace(ctx, id, trace); err != nil {
			t.Fatalf("AddTrace(%s) = %v", trace, err)
		}
	}
	read.Note = "メモ"
	read.Traces = []domain.TraceID{"古い中身"}
	if err := goals.Update(ctx, id, base, usecase.GoalChange{Goal: read}); err != nil {
		t.Fatalf("Update with the revision read before adding traces = %v, want nil", err)
	}
	got, err := goals.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.TraceID{"t1", "t2"}; !slices.Equal(got.Traces, want) || got.Note != "メモ" {
		t.Errorf("goal = traces %v note %q, want %v and the note", got.Traces, got.Note, want)
	}
	if err := goals.AddTrace(ctx, "goal-404", "t3"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("AddTrace to an unknown goal = %v, want ErrNotFound", err)
	}
}

// listedCaptures は、目録の一覧だけを返す port.CaptureStore。
type listedCaptures struct {
	port.CaptureStore
	list []domain.Capture
}

func (c listedCaptures) List(context.Context) ([]domain.Capture, error) {
	return slices.Clone(c.list), nil
}

// finishedTrace は、captures のマークを付けて終えたトレースを traces に作る。
func finishedTrace(t *testing.T, traces port.TraceStore, captures ...domain.CaptureID) domain.TraceID {
	t.Helper()
	ctx := t.Context()
	id, err := traces.Create(ctx, domain.TraceHeader{StartedAt: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	var marks []domain.CaptureMark
	for _, c := range captures {
		marks = append(marks, domain.CaptureMark{Capture: c})
	}
	if err := traces.Finish(ctx, id, domain.TraceResult{Captures: marks}); err != nil {
		t.Fatal(err)
	}
	return id
}

// ゴールに結んだトレースのマークが指すスナップショットだけを、目録の順で返す。目録にないもの（消したもの）、見つからない
// トレース、記録の途中のトレース、ほかのゴールのトレースのものは出ない。
func TestGoalCaptures(t *testing.T) {
	ctx := t.Context()
	goals := newPlainGoals(t)
	traces := tracestorefake.New()
	a, b := createGoal(t, goals, "Pod ができるまで"), createGoal(t, goals, "Service に届くまで")
	recording, err := traces.Create(ctx, domain.TraceHeader{})
	if err != nil {
		t.Fatal(err)
	}
	for _, trace := range []domain.TraceID{
		finishedTrace(t, traces, "c3", "c1", "c-deleted"),
		"trace-404",
		recording,
		finishedTrace(t, traces, "c4"),
	} {
		if err := goals.AddTrace(ctx, a, trace); err != nil {
			t.Fatal(err)
		}
	}
	if err := goals.AddTrace(ctx, b, finishedTrace(t, traces, "c2")); err != nil {
		t.Fatal(err)
	}
	catalog := listedCaptures{list: []domain.Capture{{ID: "c1"}, {ID: "c2"}, {ID: "c3"}, {ID: "c4"}, {ID: "c5"}}}
	gc, err := usecase.NewGoalCaptures(usecase.GoalCapturesConfig{Goals: goals, Traces: traces, Captures: catalog})
	if err != nil {
		t.Fatal(err)
	}

	got, err := gc.List(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(cs []domain.Capture) []domain.CaptureID {
		out := make([]domain.CaptureID, len(cs))
		for i, c := range cs {
			out[i] = c.ID
		}
		return out
	}
	if want := []domain.CaptureID{"c1", "c3", "c4"}; !slices.Equal(ids(got), want) {
		t.Errorf("captures of goal a = %v, want %v", ids(got), want)
	}
	if got, err := gc.List(ctx, b); err != nil || !slices.Equal(ids(got), []domain.CaptureID{"c2"}) {
		t.Errorf("captures of goal b = %v, %v, want [c2]", ids(got), err)
	}
	if _, err := gc.List(ctx, "goal-404"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("captures of an unknown goal: %v, want ErrNotFound", err)
	}
}

func TestNewGoalCapturesRequiresAll(t *testing.T) {
	goals, traces, captures := newPlainGoals(t), tracestorefake.New(), listedCaptures{}
	for name, cfg := range map[string]usecase.GoalCapturesConfig{
		"Goals":    {Traces: traces, Captures: captures},
		"Traces":   {Goals: goals, Captures: captures},
		"Captures": {Goals: goals, Traces: traces},
	} {
		if _, err := usecase.NewGoalCaptures(cfg); err == nil {
			t.Errorf("NewGoalCaptures without %s = nil error", name)
		}
	}
}
