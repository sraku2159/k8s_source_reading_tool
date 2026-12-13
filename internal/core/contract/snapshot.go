package contract

import (
	"context"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// SnapshotsFixture は Snapshotter、SnapshotStore、SnapshotReader の契約テストの入力。
type SnapshotsFixture struct {
	Snapshots port.Snapshots
	// Targets は、動いているプロセス。コンポーネントはすべて異なり、1つ以上。
	Targets []domain.Process
	// Function は、Targets のどのプロセスでも、いつ止めても、どれかの goroutine のスタックにある関数（例: runtime.main）。
	Function string
	// Missing は存在しないプロセス。Targets のどれともコンポーネントが異なる。
	Missing domain.Process
	// Running は、p が止まっていない（SIGSTOP で止めたままになっていない）ことを返す。
	Running func(t *testing.T, p domain.Process) bool
}

func takeSnapshot(t *testing.T, f SnapshotsFixture) domain.Snapshot {
	t.Helper()
	ctx := testContext(t)
	s, err := f.Snapshots.Take(ctx, f.Targets)
	must(t, err, "Take")
	t.Cleanup(func() { _ = f.Snapshots.Delete(context.WithoutCancel(ctx), s.ID) })
	return s
}

func expectAllRunning(t *testing.T, f SnapshotsFixture, what string) {
	t.Helper()
	for _, p := range f.Targets {
		if !f.Running(t, p) {
			t.Errorf("%s: %s (PID %d) is left stopped", what, p.Component, p.PID)
		}
	}
}

func snapshotIDs(ss []domain.Snapshot) []domain.SnapshotID {
	ids := make([]domain.SnapshotID, len(ss))
	for i, s := range ss {
		ids[i] = s.ID
	}
	return ids
}

// RunSnapshotter は Snapshotter の契約テスト。
func RunSnapshotter(t *testing.T, newFixture func(t *testing.T) SnapshotsFixture) {
	t.Run("TakeAll", func(t *testing.T) {
		f := newFixture(t)
		s := takeSnapshot(t, f)
		must(t, s.Validate(), "Validate the snapshot")
		if len(s.Dumps) != len(f.Targets) {
			t.Fatalf("got %d dumps, want one for each of the %d processes", len(s.Dumps), len(f.Targets))
		}
		for _, p := range f.Targets {
			d, ok := s.Dump(p.Component)
			if !ok {
				t.Errorf("no dump of %s", p.Component)
				continue
			}
			if d.PID != p.PID {
				t.Errorf("dump of %s has PID %d, want %d", p.Component, d.PID, p.PID)
			}
			if d.Size <= 0 || d.DiskUsage <= 0 {
				t.Errorf("dump of %s has size %d and disk usage %d, want both positive", p.Component, d.Size, d.DiskUsage)
			}
		}
		expectAllRunning(t, f, "after Take")
	})

	t.Run("TwoSnapshotsHaveDifferentIDs", func(t *testing.T) {
		f := newFixture(t)
		a := takeSnapshot(t, f)
		b := takeSnapshot(t, f)
		if a.ID == b.ID {
			t.Errorf("two snapshots have the same ID %q", a.ID)
		}
	})

	t.Run("TakeNothing", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Snapshots.Take(testContext(t), nil)
		expectErrorIs(t, err, domain.ErrInvalidArgument, "Take with no processes")
	})

	t.Run("TakeTheSameComponentTwice", func(t *testing.T) {
		f := newFixture(t)
		ps := []domain.Process{f.Targets[0], f.Targets[0]}
		_, err := f.Snapshots.Take(testContext(t), ps)
		expectErrorIs(t, err, domain.ErrInvalidArgument, "Take with the same component twice")
		expectAllRunning(t, f, "after Take with the same component twice")
	})

	t.Run("TakeWithAMissingProcessLeavesNothing", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		before, err := f.Snapshots.List(ctx)
		must(t, err, "List before Take")
		ps := append(slices.Clone(f.Targets), f.Missing)
		_, err = f.Snapshots.Take(ctx, ps)
		expectErrorIs(t, err, domain.ErrNotFound, "Take with a missing process")
		after, err := f.Snapshots.List(ctx)
		must(t, err, "List after Take")
		if !slices.Equal(snapshotIDs(before), snapshotIDs(after)) {
			t.Errorf("a failed Take changed the list from %v to %v", snapshotIDs(before), snapshotIDs(after))
		}
		expectAllRunning(t, f, "after a failed Take")
	})
}

// RunSnapshotStore は SnapshotStore の契約テスト。
func RunSnapshotStore(t *testing.T, newFixture func(t *testing.T) SnapshotsFixture) {
	t.Run("ListGetDelete", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		older := takeSnapshot(t, f)
		newer := takeSnapshot(t, f)
		if newer.TakenAt.Before(older.TakenAt) {
			t.Fatalf("the second snapshot was taken at %s, before the first (%s)", newer.TakenAt, older.TakenAt)
		}

		list, err := f.Snapshots.List(ctx)
		must(t, err, "List")
		i, j := slices.Index(snapshotIDs(list), newer.ID), slices.Index(snapshotIDs(list), older.ID)
		if i < 0 || j < 0 {
			t.Fatalf("List %v must contain %q and %q", snapshotIDs(list), newer.ID, older.ID)
		}
		if newer.TakenAt.After(older.TakenAt) && i > j {
			t.Errorf("List must return newer snapshots first, got %v", snapshotIDs(list))
		}

		got, err := f.Snapshots.Get(ctx, older.ID)
		must(t, err, "Get")
		if got.ID != older.ID || !got.TakenAt.Equal(older.TakenAt) || got.Paused != older.Paused || !slices.Equal(got.Dumps, older.Dumps) {
			t.Errorf("Get returned %+v, want %+v", got, older)
		}

		must(t, f.Snapshots.Delete(ctx, older.ID), "Delete")
		_, err = f.Snapshots.Get(ctx, older.ID)
		expectErrorIs(t, err, domain.ErrNotFound, "Get after Delete")
		expectErrorIs(t, f.Snapshots.Delete(ctx, older.ID), domain.ErrNotFound, "Delete twice")
		list, err = f.Snapshots.List(ctx)
		must(t, err, "List after Delete")
		if slices.Contains(snapshotIDs(list), older.ID) {
			t.Errorf("List after Delete still contains %q", older.ID)
		}
	})

	t.Run("GetUnknown", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Snapshots.Get(testContext(t), "kaidoku-contract-unknown-snapshot")
		expectErrorIs(t, err, domain.ErrNotFound, "Get with an unknown ID")
	})
}

// RunSnapshotReader は SnapshotReader と SnapshotView の契約テスト。
func RunSnapshotReader(t *testing.T, newFixture func(t *testing.T) SnapshotsFixture) {
	open := func(t *testing.T) (SnapshotsFixture, domain.Snapshot, port.SnapshotView) {
		f := newFixture(t)
		s := takeSnapshot(t, f)
		ctx := testContext(t)
		v, err := f.Snapshots.Open(ctx, s.ID, f.Targets[0].Component)
		must(t, err, "Open")
		t.Cleanup(func() { _ = v.Close(context.WithoutCancel(ctx)) })
		return f, s, v
	}

	t.Run("ReadGoroutinesStacksAndValues", func(t *testing.T) {
		f, _, v := open(t)
		ctx := testContext(t)
		gs, err := v.Goroutines(ctx)
		must(t, err, "Goroutines")
		if len(gs) == 0 {
			t.Fatal("Goroutines returned no goroutines")
		}
		if !slices.IsSortedFunc(gs, func(a, b domain.Goroutine) int { return int(a.ID - b.ID) }) {
			t.Errorf("Goroutines must be sorted by ID")
		}
		found := false
		for _, g := range gs {
			frames, values, err := v.Stack(ctx, g.ID, 0)
			must(t, err, "Stack")
			if len(values) > len(frames) {
				t.Errorf("values of goroutine %d has %d frames, more than the stack (%d)", g.ID, len(values), len(frames))
			}
			if !slices.ContainsFunc(frames, func(fr domain.Frame) bool { return fr.Function == f.Function }) {
				continue
			}
			found = true
			limited, _, err := v.Stack(ctx, g.ID, 1)
			must(t, err, "Stack with depth 1")
			if len(limited) != 1 {
				t.Errorf("Stack with depth 1 returned %d frames", len(limited))
			}
			if unopened, ok := firstOpenable(values); ok {
				ref := unopened.Ref
				val, err := v.LoadValue(ctx, ref)
				must(t, err, "LoadValue")
				if val.Ref == ref {
					t.Errorf("LoadValue(%q) returned the same unopened reference", ref)
				}
			}
			break
		}
		if !found {
			t.Errorf("no goroutine has %q on its stack", f.Function)
		}
	})

	t.Run("UnknownGoroutineAndValue", func(t *testing.T) {
		_, _, v := open(t)
		ctx := testContext(t)
		_, _, err := v.Stack(ctx, -1, 0)
		expectErrorIs(t, err, domain.ErrNotFound, "Stack of an unknown goroutine")
		_, err = v.LoadValue(ctx, "kaidoku-contract-unknown-ref")
		expectErrorIs(t, err, domain.ErrNotFound, "LoadValue with an unknown reference")
	})

	t.Run("CloseTwice", func(t *testing.T) {
		_, _, v := open(t)
		ctx := testContext(t)
		must(t, v.Close(ctx), "Close")
		must(t, v.Close(ctx), "second Close")
		_, err := v.Goroutines(ctx)
		expectErrorIs(t, err, domain.ErrNotReady, "Goroutines after Close")
	})

	t.Run("OpenUnknown", func(t *testing.T) {
		f := newFixture(t)
		s := takeSnapshot(t, f)
		ctx := testContext(t)
		_, err := f.Snapshots.Open(ctx, "kaidoku-contract-unknown-snapshot", f.Targets[0].Component)
		expectErrorIs(t, err, domain.ErrNotFound, "Open an unknown snapshot")
		_, err = f.Snapshots.Open(ctx, s.ID, f.Missing.Component)
		expectErrorIs(t, err, domain.ErrNotFound, "Open a component that is not in the snapshot")
	})

	t.Run("OpenAfterDelete", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		s, err := f.Snapshots.Take(ctx, f.Targets)
		must(t, err, "Take")
		must(t, f.Snapshots.Delete(ctx, s.ID), "Delete")
		_, err = f.Snapshots.Open(ctx, s.ID, f.Targets[0].Component)
		expectErrorIs(t, err, domain.ErrNotFound, "Open after Delete")
	})
}
