package usecasetest_test

import (
	"errors"
	"testing"
	"time"

	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newGoals は、時刻を now で決める Goals と、その保存先を返す。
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

// revisionOf は、今の id のゴールのバージョンを返す（読んでから書き換える読み手のまね）。
func revisionOf(t *testing.T, goals *usecase.Goals, id domain.GoalID) usecase.GoalRevision {
	t.Helper()
	g, err := goals.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return goals.Revision(g)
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
	if err := goals.Update(ctx, id, revisionOf(t, goals, id), change); err != nil {
		t.Fatal(err)
	}
	if got := closedAt(); !got.Equal(closed) {
		t.Fatalf("after closing: ClosedAt = %v, want %v", got, closed)
	}

	now = closed.Add(time.Hour)
	change.Goal.Note = "メモを足した"
	if err := goals.Update(ctx, id, revisionOf(t, goals, id), change); err != nil {
		t.Fatal(err)
	}
	if got := closedAt(); !got.Equal(closed) {
		t.Errorf("after editing a closed goal: ClosedAt = %v, want %v (unchanged)", got, closed)
	}

	change.Closed = false
	if err := goals.Update(ctx, id, revisionOf(t, goals, id), change); err != nil {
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

// 知らない ID と、Validate を満たさないゴールは、保存先のエラーのまま返す。
func TestGoalsErrors(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	goals, _ := newGoals(t, &now)
	ctx := t.Context()
	if _, err := goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: " "}}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Create without a title: got %v, want ErrInvalidArgument", err)
	}
	if err := goals.Update(ctx, "nope", "r", usecase.GoalChange{Goal: domain.Goal{Title: "t"}}); !errors.Is(err, domain.ErrNotFound) {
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
	if err := goals.Update(ctx, id, revisionOf(t, goals, id), usecase.GoalChange{Goal: domain.Goal{Title: ""}}); !errors.Is(err, domain.ErrInvalidArgument) {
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

// 同じゴールを2つのタブで読んで保存すると、あとから保存したほうは書き換えずに ErrConflict になり、先に保存した中身が残る。
// 読み直したバージョンなら保存できる。
func TestGoalsUpdateConflict(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	goals, _ := newGoals(t, &now)
	ctx := t.Context()
	id, err := goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: "t"}})
	if err != nil {
		t.Fatal(err)
	}
	read := revisionOf(t, goals, id)
	if err := goals.Update(ctx, id, read, usecase.GoalChange{Goal: domain.Goal{Title: "t", Note: "A のメモ"}}); err != nil {
		t.Fatal(err)
	}
	if err := goals.Update(ctx, id, read, usecase.GoalChange{Goal: domain.Goal{Title: "t", Note: "B のメモ"}}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("Update with a stale revision: got %v, want ErrConflict", err)
	}
	g, err := goals.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if g.Note != "A のメモ" {
		t.Fatalf("Note after a conflict = %q, want %q (kept)", g.Note, "A のメモ")
	}
	if err := goals.Update(ctx, id, goals.Revision(g), usecase.GoalChange{Goal: domain.Goal{Title: "t", Note: "B のメモ"}}); err != nil {
		t.Errorf("Update after reading again: got %v, want nil", err)
	}
}

// Concurrency を渡すと、Update はその Merge の結果を残す（CRDT などに替えられることを確かめる）。
func TestGoalsUpdateUsesConcurrency(t *testing.T) {
	merged := domain.Goal{Title: "重ねた中身"}
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: goalstorefake.New(), Concurrency: mergeInto{merged}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	id, err := goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: "t"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := goals.Update(ctx, id, "any", usecase.GoalChange{Goal: domain.Goal{Title: "送った中身"}}); err != nil {
		t.Fatal(err)
	}
	g, err := goals.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if g.Title != merged.Title {
		t.Errorf("Title = %q, want %q (from Merge)", g.Title, merged.Title)
	}
	if got := goals.Revision(g); got != "fixed" {
		t.Errorf("Revision = %q, want %q (from the concurrency)", got, "fixed")
	}
}

// mergeInto は、どのバージョンでも goal を重ねた結果にする GoalConcurrency。
type mergeInto struct{ goal domain.Goal }

func (mergeInto) Revision(domain.Goal) usecase.GoalRevision { return "fixed" }

func (m mergeInto) Merge(_ usecase.GoalRevision, current, _ domain.Goal) (domain.Goal, error) {
	g := m.goal.Clone()
	g.ID = current.ID
	return g, nil
}

// UpdateGoal で送ったゴールの観測する箇所は使わず、前のままにする。観測する箇所が変わってもバージョンは変わらない
// （docs/decisions/0031-goal-store.md の「観測する箇所をゴールごとに持つ形」）。
func TestGoalsUpdateKeepsProbes(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	goals, _ := newGoals(t, &now)
	ctx := t.Context()
	kept := domain.GoalProbes{Removed: []domain.ProbeRef{{Component: "kube-scheduler", ID: "schedule-one"}}}
	id, err := goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: "t", Probes: kept}})
	if err != nil {
		t.Fatal(err)
	}
	rev := revisionOf(t, goals, id)
	if got := goals.Revision(domain.Goal{Title: "t"}); got != rev {
		t.Errorf("Revision depends on the probes: got %q without them, %q with them", got, rev)
	}
	other := domain.GoalProbes{Removed: []domain.ProbeRef{{Component: "kube-scheduler", ID: "other"}}}
	if err := goals.Update(ctx, id, rev, usecase.GoalChange{Goal: domain.Goal{Title: "t2", Probes: other}}); err != nil {
		t.Fatal(err)
	}
	g, err := goals.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if g.Title != "t2" || len(g.Probes.Removed) != 1 || g.Probes.Removed[0] != kept.Removed[0] {
		t.Errorf("after Update: title %q, probes %+v, want t2 and %+v", g.Title, g.Probes, kept)
	}
}
