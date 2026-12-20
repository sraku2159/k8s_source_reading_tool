package usecasetest_test

import (
	"errors"
	"testing"
	"time"

	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newGoals は、時刻を now で決める Goals と、その置き場を返す。
func newGoals(t *testing.T, now *time.Time) (*usecase.Goals, *goalstorefake.Store) {
	t.Helper()
	store := goalstorefake.New()
	store.Now = func() time.Time { return *now }
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: store, Now: func() time.Time { return *now }})
	if err != nil {
		t.Fatal(err)
	}
	return goals, store
}

func TestNewGoalsRequiresStore(t *testing.T) {
	if _, err := usecase.NewGoals(usecase.GoalsConfig{}); err == nil {
		t.Error("NewGoals without a store: got nil error, want an error")
	}
}

// 作ったゴールが読め、閉じると閉じた時刻が入り、閉じたまま書き換えても時刻は変わらず、開き直すと消える。
func TestGoalsCloseAndReopen(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	goals, _ := newGoals(t, &now)
	ctx := t.Context()

	id, err := goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: "Deployment から Pod ができるまで"}})
	if err != nil {
		t.Fatal(err)
	}
	closedAt := func() time.Time {
		t.Helper()
		g, err := goals.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return g.ClosedAt
	}
	if got := closedAt(); !got.IsZero() {
		t.Fatalf("new goal: ClosedAt = %v, want zero", got)
	}

	closed := now.Add(time.Hour)
	now = closed
	change := usecase.GoalChange{Goal: domain.Goal{Title: "Deployment から Pod ができるまで", Conclusion: "ReplicaSet が作る"}, Closed: true}
	if err := goals.Update(ctx, id, change); err != nil {
		t.Fatal(err)
	}
	if got := closedAt(); !got.Equal(closed) {
		t.Fatalf("after closing: ClosedAt = %v, want %v", got, closed)
	}

	now = closed.Add(time.Hour)
	change.Goal.Note = "メモを足した"
	if err := goals.Update(ctx, id, change); err != nil {
		t.Fatal(err)
	}
	if got := closedAt(); !got.Equal(closed) {
		t.Errorf("after editing a closed goal: ClosedAt = %v, want %v (unchanged)", got, closed)
	}

	change.Closed = false
	if err := goals.Update(ctx, id, change); err != nil {
		t.Fatal(err)
	}
	if got := closedAt(); !got.IsZero() {
		t.Errorf("after reopening: ClosedAt = %v, want zero", got)
	}
}

// 渡したゴールの ID と時刻は使わず、閉じて作ったゴールは今の時刻で閉じる。
func TestGoalsCreateIgnoresIDAndTimes(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	goals, _ := newGoals(t, &now)
	ctx := t.Context()
	old := now.Add(-48 * time.Hour)
	id, err := goals.Create(ctx, usecase.GoalChange{
		Goal:   domain.Goal{ID: "mine", Title: "t", ClosedAt: old, CreatedAt: old, UpdatedAt: old},
		Closed: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if id == "mine" {
		t.Errorf("Create used the given ID %q", id)
	}
	g, err := goals.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !g.ClosedAt.Equal(now) || !g.CreatedAt.Equal(now) {
		t.Errorf("ClosedAt, CreatedAt = %v, %v, want %v for both", g.ClosedAt, g.CreatedAt, now)
	}
}

// 知らない ID と、Validate を満たさないゴールは、置き場の誤りのまま返す。
func TestGoalsErrors(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	goals, _ := newGoals(t, &now)
	ctx := t.Context()
	if _, err := goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: " "}}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Create without a title: got %v, want ErrInvalidArgument", err)
	}
	if err := goals.Update(ctx, "nope", usecase.GoalChange{Goal: domain.Goal{Title: "t"}}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Update of an unknown goal: got %v, want ErrNotFound", err)
	}
	if _, err := goals.Get(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Get of an unknown goal: got %v, want ErrNotFound", err)
	}
	if err := goals.Delete(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Delete of an unknown goal: got %v, want ErrNotFound", err)
	}
	id, err := goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: "t"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := goals.Update(ctx, id, usecase.GoalChange{Goal: domain.Goal{Title: ""}}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Update without a title: got %v, want ErrInvalidArgument", err)
	}
	if err := goals.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	gs, err := goals.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) != 0 {
		t.Errorf("List after Delete: got %d goals, want 0", len(gs))
	}
}
