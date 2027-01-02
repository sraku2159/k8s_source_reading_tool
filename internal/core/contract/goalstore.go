package contract

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// GoalStoreFixture は GoalStore の契約テストの入力。
type GoalStoreFixture struct {
	Store port.GoalStore
	// Clock は、Create と Update が使う時刻を決める。契約テストは同じ時刻を返して、同じ時刻のゴールの並びを確かめる。
	Clock func(now time.Time)
	// Reopen は、同じ保存先を開き直したものを返す（nil なら確かめない）。ファイルのディレクトリで、残したものが残ることを確かめる。
	Reopen func(t *testing.T) port.GoalStore
	// Break は、残してあるゴール id を読めなくする（ファイルを壊すなど）。
	Break func(t *testing.T, id domain.GoalID)
}

func sampleGoal(title string) domain.Goal {
	return domain.Goal{
		Title:  title,
		Object: "apiVersion: apps/v1\nkind: Deployment\n",
		Subgoals: []domain.Subgoal{
			{ID: "sg-1", Title: "kube-apiserver が受け取る", Note: "a", Steps: domain.StepRange{Trace: "t1", From: "s2", To: "s3", StepIDs: []domain.StepID{"s2", "s1", "s3"}}},
			{Title: "etcd に書く", Done: true},
		},
		Note:       "# メモ\n",
		NotesMoved: true,
		Conclusion: "",
		Traces:     []domain.TraceID{"t1"},
		StepNotes:  []domain.StepNote{{Trace: "t1", Step: "s1", Note: "ここ"}},
		Breakpoints: []domain.GoalBreakpoint{
			{Component: "kube-controller-manager", Location: domain.Location{File: "pkg/controller/deployment/sync.go", Line: 10}},
		},
		Snapshots: []domain.SnapshotID{"snap-1"},
		Probes: domain.GoalProbes{
			Added: []domain.AddedProbe{{
				Probe: domain.Probe{
					ID: "sync-line", Component: "kube-controller-manager", Detail: domain.DetailStep, StepKind: "deployment-sync",
					Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
					File:     "pkg/controller/deployment/sync.go", Line: 12, Extract: []domain.Extraction{{Name: "key", Expr: "key"}},
				},
				Commit: "abc123",
			}},
			Removed: []domain.ProbeRef{{Component: "kube-controller-manager", ID: "deployment-sync"}},
		},
	}
}

// sameGoalContent は、保存先が決める ID と時刻を除いて a と b が同じかを返す。
func sameGoalContent(a, b domain.Goal) bool {
	a.ID, a.CreatedAt, a.UpdatedAt = "", time.Time{}, time.Time{}
	b.ID, b.CreatedAt, b.UpdatedAt = "", time.Time{}, time.Time{}
	if !a.ClosedAt.Equal(b.ClosedAt) {
		return false
	}
	a.ClosedAt, b.ClosedAt = time.Time{}, time.Time{}
	return reflect.DeepEqual(normalizeGoal(a), normalizeGoal(b))
}

// normalizeGoal は、空のスライスと nil を同じに扱うため、空のスライスを nil にする。
func normalizeGoal(g domain.Goal) domain.Goal {
	g = g.Clone()
	if len(g.Subgoals) == 0 {
		g.Subgoals = nil
	}
	if len(g.Traces) == 0 {
		g.Traces = nil
	}
	if len(g.StepNotes) == 0 {
		g.StepNotes = nil
	}
	if len(g.Breakpoints) == 0 {
		g.Breakpoints = nil
	}
	if len(g.Snapshots) == 0 {
		g.Snapshots = nil
	}
	if len(g.Probes.Added) == 0 {
		g.Probes.Added = nil
	}
	if len(g.Probes.Removed) == 0 {
		g.Probes.Removed = nil
	}
	for i := range g.Probes.Added {
		if len(g.Probes.Added[i].Probe.Extract) == 0 {
			g.Probes.Added[i].Probe.Extract = nil
		}
	}
	return g
}

func createGoal(t *testing.T, s port.GoalStore, g domain.Goal) domain.GoalID {
	t.Helper()
	id, err := s.Create(testContext(t), g)
	must(t, err, "Create")
	if id == "" {
		t.Fatal("Create returned an empty ID")
	}
	return id
}

func goalIDs(gs []domain.Goal) []domain.GoalID {
	ids := make([]domain.GoalID, len(gs))
	for i, g := range gs {
		ids[i] = g.ID
	}
	return ids
}

// RunGoalStore は GoalStore の契約テスト。
func RunGoalStore(t *testing.T, newFixture func(t *testing.T) GoalStoreFixture) {
	t.Run("CreateThenGet", func(t *testing.T) {
		f := newFixture(t)
		at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
		f.Clock(at)
		g := sampleGoal("Deployment を作ると Pod ができるまでを追う")
		g.ID, g.CreatedAt = "given", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		before := g.Clone()
		id := createGoal(t, f.Store, g)
		if !reflect.DeepEqual(g, before) {
			t.Errorf("Create changed its argument to %+v, want %+v", g, before)
		}
		if id == "given" {
			t.Errorf("Create used the given ID %s, want one the store chose", id)
		}
		got, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		if got.ID != id || !got.CreatedAt.Equal(at) || !got.UpdatedAt.Equal(at) {
			t.Errorf("Get = ID %s, CreatedAt %v, UpdatedAt %v, want %s, %v, %v", got.ID, got.CreatedAt, got.UpdatedAt, id, at, at)
		}
		if !sameGoalContent(got, g) {
			t.Errorf("Get = %+v, want the created %+v", got, g)
		}
	})

	t.Run("CreateGivesDistinctIDs", func(t *testing.T) {
		f := newFixture(t)
		a := createGoal(t, f.Store, sampleGoal("a"))
		b := createGoal(t, f.Store, sampleGoal("a"))
		if a == b {
			t.Errorf("Create returned %s twice, want distinct IDs", a)
		}
	})

	t.Run("CreateRejectsInvalid", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Store.Create(testContext(t), domain.Goal{Title: " "})
		if !errors.Is(err, domain.ErrInvalidArgument) {
			t.Fatalf("Create(blank title) = %v, want ErrInvalidArgument", err)
		}
		gs, err := f.Store.List(testContext(t))
		must(t, err, "List")
		if len(gs) != 0 {
			t.Errorf("List after a rejected Create = %v, want empty", goalIDs(gs))
		}
	})

	t.Run("ReturnedGoalIsACopy", func(t *testing.T) {
		f := newFixture(t)
		g := sampleGoal("a")
		id := createGoal(t, f.Store, g)
		got, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		got.Subgoals[0].Title = "changed"
		got.Traces[0] = "changed"
		again, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get again")
		if !sameGoalContent(again, g) {
			t.Errorf("changing a returned goal changed the stored one to %+v", again)
		}
	})

	t.Run("GetUnknown", func(t *testing.T) {
		f := newFixture(t)
		if _, err := f.Store.Get(testContext(t), "unknown"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Get(unknown) = %v, want ErrNotFound", err)
		}
	})

	t.Run("ListOrder", func(t *testing.T) {
		f := newFixture(t)
		gs, err := f.Store.List(testContext(t))
		must(t, err, "List")
		if len(gs) != 0 {
			t.Fatalf("List of an empty store = %v, want empty", goalIDs(gs))
		}
		t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
		f.Clock(t0)
		a := createGoal(t, f.Store, sampleGoal("a"))
		f.Clock(t0.Add(time.Minute))
		b := createGoal(t, f.Store, sampleGoal("b"))
		c := createGoal(t, f.Store, sampleGoal("c")) // b と同じ時刻
		gs, err = f.Store.List(testContext(t))
		must(t, err, "List")
		if got, want := goalIDs(gs), []domain.GoalID{c, b, a}; !slices.Equal(got, want) {
			t.Fatalf("List = %v, want %v", got, want)
		}
		for _, g := range gs {
			if !sameGoalContent(g, sampleGoal(g.Title)) {
				t.Errorf("List has %+v, want the created content", g)
			}
		}
		// a を書き換えると、いちばん新しくなる。
		f.Clock(t0.Add(2 * time.Minute))
		ga, err := f.Store.Get(testContext(t), a)
		must(t, err, "Get")
		must(t, f.Store.Update(testContext(t), ga), "Update")
		gs, err = f.Store.List(testContext(t))
		must(t, err, "List")
		if got, want := goalIDs(gs), []domain.GoalID{a, c, b}; !slices.Equal(got, want) {
			t.Fatalf("List after updating %s = %v, want %v", a, got, want)
		}
	})

	t.Run("ListWithAnUnreadableGoal", func(t *testing.T) {
		f := newFixture(t)
		t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
		var ids []domain.GoalID
		for i, title := range []string{"a", "b", "c"} {
			f.Clock(t0.Add(time.Duration(i) * time.Minute))
			ids = append(ids, createGoal(t, f.Store, sampleGoal(title)))
		}
		f.Break(t, ids[1])
		gs, err := f.Store.List(testContext(t))
		expectUnreadable(t, err, domain.UnreadableGoal, ids[1], "List")
		if got, want := goalIDs(gs), []domain.GoalID{ids[2], ids[0]}; !slices.Equal(got, want) {
			t.Errorf("List = %v, want the readable goals %v", got, want)
		}
		if _, err := f.Store.Get(testContext(t), ids[1]); err == nil || errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Get(unreadable) = %v, want an error other than ErrNotFound", err)
		}
		if d := createGoal(t, f.Store, sampleGoal("d")); slices.Contains(ids, d) {
			t.Errorf("Create returned %s, want an ID no other goal uses", d)
		}
		_, err = f.Store.List(testContext(t))
		expectUnreadable(t, err, domain.UnreadableGoal, ids[1], "List after Create")
	})

	t.Run("UpdateReplaces", func(t *testing.T) {
		f := newFixture(t)
		t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
		f.Clock(t0)
		id := createGoal(t, f.Store, sampleGoal("a"))
		g, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		closed := t0.Add(time.Hour)
		g.Title = "b"
		g.Subgoals = nil
		g.Traces = append(g.Traces, "t2")
		g.Breakpoints = append(g.Breakpoints, domain.GoalBreakpoint{Component: "kube-scheduler", Location: domain.Location{Function: "schedulePod"}})
		g.Conclusion, g.ClosedAt = "Pod は controller が作る", closed
		g.CreatedAt = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		before := g.Clone()
		f.Clock(t0.Add(2 * time.Hour))
		must(t, f.Store.Update(testContext(t), g), "Update")
		if !reflect.DeepEqual(g, before) {
			t.Errorf("Update changed its argument to %+v, want %+v", g, before)
		}
		got, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		if !sameGoalContent(got, g) {
			t.Errorf("Get after Update = %+v, want %+v", got, g)
		}
		if !got.CreatedAt.Equal(t0) || !got.UpdatedAt.Equal(t0.Add(2*time.Hour)) {
			t.Errorf("Get after Update = CreatedAt %v, UpdatedAt %v, want %v, %v", got.CreatedAt, got.UpdatedAt, t0, t0.Add(2*time.Hour))
		}
		if !got.Closed() {
			t.Errorf("Get after closing = %+v, want a closed goal", got)
		}
	})

	t.Run("UpdateRejects", func(t *testing.T) {
		f := newFixture(t)
		id := createGoal(t, f.Store, sampleGoal("a"))
		if err := f.Store.Update(testContext(t), domain.Goal{ID: "unknown", Title: "a"}); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Update(unknown) = %v, want ErrNotFound", err)
		}
		bad := sampleGoal("a")
		bad.ID, bad.Traces = id, []domain.TraceID{"t1", "t1"}
		if err := f.Store.Update(testContext(t), bad); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Update(same trace twice) = %v, want ErrInvalidArgument", err)
		}
		got, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		if !sameGoalContent(got, sampleGoal("a")) {
			t.Errorf("a rejected Update changed the goal to %+v", got)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		f := newFixture(t)
		a := createGoal(t, f.Store, sampleGoal("a"))
		b := createGoal(t, f.Store, sampleGoal("b"))
		must(t, f.Store.Delete(testContext(t), a), "Delete")
		if _, err := f.Store.Get(testContext(t), a); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Get after Delete = %v, want ErrNotFound", err)
		}
		if err := f.Store.Delete(testContext(t), a); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Delete twice = %v, want ErrNotFound", err)
		}
		gs, err := f.Store.List(testContext(t))
		must(t, err, "List")
		if got, want := goalIDs(gs), []domain.GoalID{b}; !slices.Equal(got, want) {
			t.Errorf("List after Delete = %v, want %v", got, want)
		}
	})

	t.Run("Reopen", func(t *testing.T) {
		f := newFixture(t)
		if f.Reopen == nil {
			t.Skip("the store does not outlive the process")
		}
		id := createGoal(t, f.Store, sampleGoal("a"))
		want, err := f.Store.Get(testContext(t), id)
		must(t, err, "Get")
		got, err := f.Reopen(t).Get(testContext(t), id)
		must(t, err, "Get after reopening")
		if !sameGoalContent(got, want) || !got.CreatedAt.Equal(want.CreatedAt) || !got.UpdatedAt.Equal(want.UpdatedAt) {
			t.Errorf("Get after reopening = %+v, want %+v", got, want)
		}
	})
}
