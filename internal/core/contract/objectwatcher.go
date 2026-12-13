package contract

import (
	"context"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ObjectWatcherFixture は ObjectWatcher の契約テストの入力。newFixture は呼ぶたびに、オブジェクトのない
// namespace を2つ用意する。
type ObjectWatcherFixture struct {
	Watcher port.ObjectWatcher
	// Namespace と Other は、オブジェクトのない別々の namespace。
	Namespace, Other string
	// Create は namespace に name のオブジェクトを作り、その UID を返す。作ったあとに変わらないもの
	// （ConfigMap など）を作る。
	Create func(ctx context.Context, namespace, name string) (uid string, err error)
}

// RunObjectWatcher は ObjectWatcher の契約テスト。
func RunObjectWatcher(t *testing.T, newFixture func(t *testing.T) ObjectWatcherFixture) {
	t.Run("SeesChangesInTheNamespace", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		changes, err := f.Watcher.WatchChanges(ctx, f.Namespace)
		must(t, err, "WatchChanges")
		_, err = f.Create(ctx, f.Other, "elsewhere")
		must(t, err, "Create in the other namespace")
		uid, err := f.Create(ctx, f.Namespace, "watched")
		must(t, err, "Create")
		got := waitChange(t, changes, f.Namespace, "watched")
		if got.Object.UID != uid {
			t.Errorf("change of watched has UID %q, want %q", got.Object.UID, uid)
		}
		if got.At.IsZero() {
			t.Error("change of watched has no time")
		}
		for _, c := range drainChanges(changes) {
			if c.Object.Namespace != f.Namespace {
				t.Errorf("change %+v is outside namespace %q", c, f.Namespace)
			}
		}
	})

	t.Run("DoesNotReplayEarlierChanges", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		_, err := f.Create(ctx, f.Namespace, "before")
		must(t, err, "Create before watching")
		changes, err := f.Watcher.WatchChanges(ctx, f.Namespace)
		must(t, err, "WatchChanges")
		_, err = f.Create(ctx, f.Namespace, "after")
		must(t, err, "Create after watching")
		for _, c := range append(collectUntil(t, changes, f.Namespace, "after"), drainChanges(changes)...) {
			if c.Object.Name == "before" {
				t.Errorf("change %+v happened before WatchChanges returned", c)
			}
		}
	})

	t.Run("WatchesAllNamespacesWhenEmpty", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		changes, err := f.Watcher.WatchChanges(ctx, "")
		must(t, err, "WatchChanges")
		_, err = f.Create(ctx, f.Other, "elsewhere")
		must(t, err, "Create in the other namespace")
		waitChange(t, changes, f.Other, "elsewhere")
	})

	t.Run("ClosesWhenContextEnds", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(testContext(t))
		changes, err := f.Watcher.WatchChanges(ctx, f.Namespace)
		must(t, err, "WatchChanges")
		cancel()
		deadline := time.After(WaitTimeout)
		for {
			select {
			case _, ok := <-changes:
				if !ok {
					return
				}
			case <-deadline:
				t.Fatalf("changes did not close within %s after the context ended", WaitTimeout)
			}
		}
	})
}

// collectUntil は、namespace の name の変更が届くまでに受け取った変更を、それも含めて返す。
func collectUntil(t *testing.T, changes <-chan domain.ObjectChange, namespace, name string) []domain.ObjectChange {
	t.Helper()
	var got []domain.ObjectChange
	deadline := time.After(WaitTimeout)
	for {
		select {
		case c, ok := <-changes:
			if !ok {
				t.Fatalf("changes closed before %s/%s changed", namespace, name)
			}
			got = append(got, c)
			if c.Object.Namespace == namespace && c.Object.Name == name {
				return got
			}
		case <-deadline:
			t.Fatalf("no change of %s/%s within %s (got %+v)", namespace, name, WaitTimeout, got)
		}
	}
}

// waitChange は、namespace の name の変更が届くまで待ち、それを返す。
func waitChange(t *testing.T, changes <-chan domain.ObjectChange, namespace, name string) domain.ObjectChange {
	t.Helper()
	got := collectUntil(t, changes, namespace, name)
	return got[len(got)-1]
}

// drainChanges は、QuietPeriod のあいだに届いた変更を返す。
func drainChanges(changes <-chan domain.ObjectChange) []domain.ObjectChange {
	var got []domain.ObjectChange
	quiet := time.After(QuietPeriod)
	for {
		select {
		case c, ok := <-changes:
			if !ok {
				return got
			}
			got = append(got, c)
		case <-quiet:
			return got
		}
	}
}
