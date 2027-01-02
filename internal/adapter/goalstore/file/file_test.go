package file

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	goalv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/goal/v1"
)

func newStore(t *testing.T, root string) *Store {
	t.Helper()
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContract(t *testing.T) {
	contract.RunGoalStore(t, func(t *testing.T) contract.GoalStoreFixture {
		root := filepath.Join(t.TempDir(), "goals")
		s := newStore(t, root)
		return contract.GoalStoreFixture{
			Store:  s,
			Clock:  func(now time.Time) { s.now = func() time.Time { return now } },
			Reopen: func(t *testing.T) port.GoalStore { return newStore(t, root) },
			Break: func(t *testing.T, id domain.GoalID) {
				if err := os.WriteFile(s.goalPath(id), []byte(`{"format": "kaidoku-dev/goal", "ver`), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		}
	})
}

func TestNewNeedsAbsoluteRoot(t *testing.T) {
	if _, err := New("goals"); !errors.Is(err, domain.ErrInvalidPath) {
		t.Fatalf("New(relative) = %v, want ErrInvalidPath", err)
	}
}

func TestConvertRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	g := domain.Goal{
		ID: "goal-3", Title: "t", Object: "kind: Pod\n", Note: "n", Conclusion: "c", NotesMoved: true, ClosedAt: at.Add(time.Hour),
		Subgoals:    []domain.Subgoal{{ID: "sg-1", Title: "s", Done: true, Note: "sn", Steps: domain.StepRange{Trace: "t1", From: "s2", To: "s3", StepIDs: []domain.StepID{"s2", "s1", "s3"}}}, {Title: "手"}},
		Traces:      []domain.TraceID{"t1"},
		StepNotes:   []domain.StepNote{{Trace: "t1", Step: "s1", Note: "x"}},
		Breakpoints: []domain.GoalBreakpoint{{Component: "kube-scheduler", Location: domain.Location{File: "a.go", Line: 3, Function: "f"}}},
		Snapshots:   []domain.SnapshotID{"snap"},
		Probes: domain.GoalProbes{
			Added: []domain.AddedProbe{{
				Probe: domain.Probe{
					ID: "p1", Component: "kube-scheduler", Function: "f", File: "a.go", Line: 3, Return: false,
					Detail: domain.DetailFull, Condition: "x == 1", Extract: []domain.Extraction{{Name: "k", Expr: "key"}},
					StepKind: "k", Description: "d",
				},
				Commit: "abc",
			}, {Probe: domain.Probe{ID: "p2", Component: "kube-scheduler", Function: "g", Return: true, Detail: domain.DetailStep, StepKind: "r"}}},
			Removed: []domain.ProbeRef{{Component: "kube-scheduler", ID: "builtin"}},
		},
		CreatedAt: at, UpdatedAt: at,
	}
	if got := fromProto(toProto(g, 7)); !reflect.DeepEqual(got, g) {
		t.Fatalf("fromProto(toProto(g)) = %+v, want %+v", got, g)
	}
	open := g
	open.ClosedAt = time.Time{}
	if m := toProto(open, 1); m.ClosedAt != nil {
		t.Fatalf("toProto of an open goal has closedAt %v, want none", m.ClosedAt)
	}
	if got := fromProto(toProto(open, 1)); got.Closed() {
		t.Fatalf("fromProto of an open goal = closed at %v", got.ClosedAt)
	}
	open.Probes = domain.GoalProbes{}
	if m := toProto(open, 1); m.Probes != nil {
		t.Fatalf("toProto of a goal without probes has probes %v, want none", m.Probes)
	}
}

// 範囲のステップの一覧（stepIds）を足す前に保存したゴールも、両端だけの範囲として読む。
func TestRangeSavedWithoutItsSteps(t *testing.T) {
	root := filepath.Join(t.TempDir(), "goals")
	s := newStore(t, root)
	if err := os.MkdirAll(filepath.Join(root, "goal-8"), 0o700); err != nil {
		t.Fatal(err)
	}
	saved := `{"format": "kaidoku-dev/goal", "version": 1, "id": "goal-8", "title": "Deployment を保存する",
		"subgoals": [{"title": "保存", "steps": {"trace": "t1", "from": "s13", "to": "s18"}}]}`
	path := filepath.Join(root, "goal-8", goalFileName)
	if err := os.WriteFile(path, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	g, err := s.Get(context.Background(), "goal-8")
	if err != nil {
		t.Fatal(err)
	}
	want := domain.StepRange{Trace: "t1", From: "s13", To: "s18"}
	if len(g.Subgoals) != 1 || !reflect.DeepEqual(g.Subgoals[0].Steps, want) {
		t.Fatalf("Subgoals = %+v, want one with the steps %+v", g.Subgoals, want)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil, so that the goal can be saved again", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != saved {
		t.Fatalf("reading the goal rewrote its file to %s (%v)", data, err)
	}
}

func TestInvalidIDsAreNotFound(t *testing.T) {
	s := newStore(t, filepath.Join(t.TempDir(), "goals"))
	ctx := context.Background()
	for _, id := range []domain.GoalID{"", "goal-", "goal-01", "goal-1/..", "../goal-1", "x-1", ".lock"} {
		if _, err := s.Get(ctx, id); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Get(%q) = %v, want ErrNotFound", id, err)
		}
		if err := s.Delete(ctx, id); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Delete(%q) = %v, want ErrNotFound", id, err)
		}
		if err := s.Update(ctx, domain.Goal{ID: id, Title: "a"}); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Update(%q) = %v, want ErrNotFound", id, err)
		}
	}
}

func TestUnknownFormatVersionIsAnError(t *testing.T) {
	root := filepath.Join(t.TempDir(), "goals")
	s := newStore(t, root)
	ctx := context.Background()
	id, err := s.Create(ctx, domain.Goal{Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, string(id), goalFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := new(goalv1.Goal)
	if err := protojson.Unmarshal(data, m); err != nil {
		t.Fatal(err)
	}
	m.Version = 2
	if data, err = protojson.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, id); err == nil || errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Get of version 2 = %v, want a format error", err)
	}
	_, unreadable, err := domain.SplitUnreadable(s.List(ctx))
	if err != nil || len(unreadable) != 1 || unreadable[0].ID != string(id) || unreadable[0].Path != filepath.Dir(path) {
		t.Fatalf("List with a version 2 goal = unreadable %+v, %v, want %s at %s", unreadable, err, id, filepath.Dir(path))
	}
}

func TestIDMismatchIsAnError(t *testing.T) {
	root := filepath.Join(t.TempDir(), "goals")
	s := newStore(t, root)
	ctx := context.Background()
	id, err := s.Create(ctx, domain.Goal{Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, string(id)), filepath.Join(root, "goal-99")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "goal-99"); err == nil || errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Get of a moved goal = %v, want an id error", err)
	}
}

func TestConcurrentCreatesFromTwoStoresGetDistinctIDs(t *testing.T) {
	root := filepath.Join(t.TempDir(), "goals")
	stores := []*Store{newStore(t, root), newStore(t, root)}
	const n = 20
	ids := make(chan domain.GoalID, n*len(stores))
	var wg sync.WaitGroup
	for _, s := range stores {
		for range n {
			wg.Go(func() {
				id, err := s.Create(context.Background(), domain.Goal{Title: "a"})
				if err != nil {
					t.Error(err)
					return
				}
				ids <- id
			})
		}
	}
	wg.Wait()
	close(ids)
	seen := map[domain.GoalID]bool{}
	for id := range ids {
		if seen[id] {
			t.Fatalf("Create returned %s twice", id)
		}
		seen[id] = true
	}
	gs, err := stores[0].List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) != n*len(stores) {
		t.Fatalf("List has %d goals, want %d", len(gs), n*len(stores))
	}
}

func TestDeleteRemovesTheDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "goals")
	s := newStore(t, root)
	ctx := context.Background()
	id, err := s.Create(ctx, domain.Goal{Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, string(id))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat after Delete = %v, want not exist", err)
	}
	// 消した番号は使い直さない。
	again, err := s.Create(ctx, domain.Goal{Title: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if again == id {
		t.Fatalf("Create after Delete returned the deleted ID %s", id)
	}
}
