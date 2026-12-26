package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	snapshotfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/snapshots/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// failingGoalUpdates は、ゴールを書き換えると err を返す保存先。
type failingGoalUpdates struct {
	port.GoalStore
	err error
}

func (f failingGoalUpdates) Update(context.Context, domain.Goal) error { return f.err }

// goalSnapshots は、ゴールと、ゴールを使って取る・一覧する・消すユースケースをまとめたもの。
type goalSnapshots struct {
	goals     *usecase.Goals
	snapshots *snapshotfake.Snapshots
	taking    *usecase.Snapshotting
	catalog   *usecase.SnapshotCatalog
}

func newGoalSnapshots(t *testing.T, store port.GoalStore) goalSnapshots {
	t.Helper()
	etcd := domain.Process{Component: "etcd", PID: 10}
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	snapshots := snapshotfake.New(snapshotfake.Process{Process: etcd})
	taking, err := usecase.NewSnapshotting(usecase.SnapshottingConfig{Snapshots: snapshots, Targets: fixedTargets{{Process: etcd}}, Goals: goals})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := usecase.NewSnapshotCatalog(usecase.SnapshotCatalogConfig{Snapshots: snapshots, Goals: goals})
	if err != nil {
		t.Fatal(err)
	}
	return goalSnapshots{goals: goals, snapshots: snapshots, taking: taking, catalog: catalog}
}

func (g goalSnapshots) create(t *testing.T, title string) domain.GoalID {
	t.Helper()
	id, err := g.goals.Create(t.Context(), usecase.GoalChange{Goal: domain.Goal{Title: title}})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (g goalSnapshots) take(t *testing.T, goal domain.GoalID) domain.SnapshotID {
	t.Helper()
	taken, err := g.taking.Take(t.Context(), goal)
	if err != nil {
		t.Fatal(err)
	}
	if taken.Goal != goal {
		t.Errorf("taken goal = %q, want %q", taken.Goal, goal)
	}
	return taken.Snapshot.ID
}

func (g goalSnapshots) listIDs(t *testing.T, goal domain.GoalID) []domain.SnapshotID {
	t.Helper()
	list, err := g.catalog.List(t.Context(), goal)
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.SnapshotID
	for _, s := range list {
		out = append(out, s.ID)
	}
	return out
}

// ゴールを指定して取ると、そのゴールに足され、そのゴールで一覧するとそのゴールのものだけが新しい順に出る。
// ゴールに足してもバージョンは変わらず、古い中身で UpdateGoal してもスナップショットは消えない。
func TestSnapshotsOfGoal(t *testing.T) {
	g := newGoalSnapshots(t, goalstorefake.New())
	ctx := t.Context()
	a, b := g.create(t, "Pod ができるまで"), g.create(t, "Service に届くまで")
	read, err := g.goals.Get(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	base := g.goals.Revision(read)

	first := g.take(t, a)
	other := g.take(t, b)
	none := g.take(t, "")
	second := g.take(t, a)

	if got, want := g.listIDs(t, a), []domain.SnapshotID{second, first}; !slices.Equal(got, want) {
		t.Errorf("snapshots of goal a = %v, want %v", got, want)
	}
	if got, want := g.listIDs(t, b), []domain.SnapshotID{other}; !slices.Equal(got, want) {
		t.Errorf("snapshots of goal b = %v, want %v", got, want)
	}
	if got := g.listIDs(t, ""); len(got) != 4 || !slices.Contains(got, none) {
		t.Errorf("snapshots of the cluster = %v, want all 4", got)
	}

	// 取る前に読んだバージョンと中身で保存しても（スナップショットを持たない中身）、競合にならず、スナップショットは残る。
	read.Note = "メモ"
	if err := g.goals.Update(ctx, a, base, usecase.GoalChange{Goal: read}); err != nil {
		t.Fatalf("Update with the revision read before taking snapshots = %v, want nil", err)
	}
	got, err := g.goals.Get(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.SnapshotID{first, second}; !slices.Equal(got.Snapshots, want) || got.Note != "メモ" {
		t.Errorf("goal after Update = snapshots %v note %q, want %v and the note", got.Snapshots, got.Note, want)
	}
}

// 消すと、持っているすべてのゴールから外れ、ほかのスナップショットは残る。
func TestDeleteSnapshotForgetsItInGoals(t *testing.T) {
	g := newGoalSnapshots(t, goalstorefake.New())
	ctx := t.Context()
	a := g.create(t, "Pod ができるまで")
	gone, kept := g.take(t, a), g.take(t, a)
	if err := g.catalog.Delete(ctx, gone); err != nil {
		t.Fatal(err)
	}
	got, err := g.goals.Get(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.SnapshotID{kept}; !slices.Equal(got.Snapshots, want) {
		t.Errorf("goal snapshots = %v, want %v", got.Snapshots, want)
	}
	if err := g.catalog.Delete(ctx, gone); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("second Delete = %v, want ErrNotFound", err)
	}
}

// ゴールを指定して取れないときは、ダンプを取る前にエラーを返す。取ったあとでゴールに足せなければ、スナップショットとともにエラーを返す。
func TestTakeSnapshotForGoalErrors(t *testing.T) {
	ctx := t.Context()
	t.Run("unknown goal", func(t *testing.T) {
		g := newGoalSnapshots(t, goalstorefake.New())
		if _, err := g.taking.Take(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Take = %v, want ErrNotFound", err)
		}
		if got := g.listIDs(t, ""); len(got) != 0 {
			t.Errorf("snapshots = %v, want none taken", got)
		}
		if _, err := g.catalog.List(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("List = %v, want ErrNotFound", err)
		}
	})
	t.Run("no goals", func(t *testing.T) {
		etcd := domain.Process{Component: "etcd", PID: 10}
		snapshots := snapshotfake.New(snapshotfake.Process{Process: etcd})
		taking, err := usecase.NewSnapshotting(usecase.SnapshottingConfig{Snapshots: snapshots, Targets: fixedTargets{{Process: etcd}}})
		if err != nil {
			t.Fatal(err)
		}
		catalog, err := usecase.NewSnapshotCatalog(usecase.SnapshotCatalogConfig{Snapshots: snapshots})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := taking.Take(ctx, "g1"); !errors.Is(err, domain.ErrNotReady) {
			t.Errorf("Take = %v, want ErrNotReady", err)
		}
		if _, err := catalog.List(ctx, "g1"); !errors.Is(err, domain.ErrNotReady) {
			t.Errorf("List = %v, want ErrNotReady", err)
		}
	})
	t.Run("adding to the goal fails", func(t *testing.T) {
		boom := errors.New("disk full")
		store := goalstorefake.New()
		g := newGoalSnapshots(t, failingGoalUpdates{GoalStore: store, err: boom})
		id, err := store.Create(ctx, domain.Goal{Title: "Pod ができるまで", CreatedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		taken, err := g.taking.Take(ctx, id)
		if !errors.Is(err, boom) {
			t.Fatalf("Take = %v, want %v", err, boom)
		}
		if taken.Snapshot.ID == "" || taken.Goal != "" {
			t.Errorf("taken = %+v, want the snapshot without a goal", taken)
		}
	})
}
