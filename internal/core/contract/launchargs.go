package contract

import (
	"context"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// RunLaunchArgs は LaunchArgs の契約テスト。
func RunLaunchArgs(t *testing.T, newFixture func(t *testing.T) ComponentRuntimeFixture) {
	const added = "--kaidoku-contract-added=1"

	t.Run("Refuses", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		expectErrorIs(t, f.Runtime.SetArgChanges(ctx, f.Missing, domain.ArgChanges{}), domain.ErrNotFound, "SetArgChanges of an unknown component")
		expectErrorIs(t, f.Runtime.SetArgChanges(ctx, f.Good, domain.ArgChanges{Remove: []string{"--v=1"}}), domain.ErrInvalidArgument, "SetArgChanges with a malformed name")
	})

	t.Run("UsedFromTheNextStart", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		name, ok := domain.FlagName(f.DefinedArg)
		if !ok {
			t.Fatalf("fixture: DefinedArg %q has no flag name", f.DefinedArg)
		}
		// 知らない引数で終わるかは実装の外の話なので、渡った引数だけを見る。
		expect := func(p domain.Process, when string, wantDefined, wantAdded bool) {
			t.Helper()
			args := f.RunningArgs(t, p)
			if got := slices.Contains(args, f.DefinedArg); got != wantDefined {
				t.Errorf("%s: %q in %q = %v, want %v", when, f.DefinedArg, args, got, wantDefined)
			}
			if got := slices.Contains(args, added); got != wantAdded {
				t.Errorf("%s: %q in %q = %v, want %v", when, added, args, got, wantAdded)
			}
		}
		must(t, f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.Source), domain.Settings{}), "Build")
		t.Cleanup(func() { _ = f.Runtime.Stop(context.Background(), f.Good) })
		p, err := f.Runtime.Start(ctx, f.Good)
		must(t, err, "Start")
		expect(p, "without changes", true, false)

		must(t, f.Runtime.SetArgChanges(ctx, f.Good, domain.ArgChanges{Remove: []string{name}, Add: []string{added}}), "SetArgChanges")
		expect(p, "while running", true, false)
		p, err = f.Runtime.Restart(ctx, f.Good)
		must(t, err, "Restart")
		expect(p, "after the restart", false, true)

		must(t, f.Runtime.SetArgChanges(ctx, f.Good, domain.ArgChanges{}), "SetArgChanges to none")
		must(t, f.Runtime.Stop(ctx, f.Good), "Stop")
		p, err = f.Runtime.StartHeld(ctx, f.Good)
		must(t, err, "StartHeld")
		must(t, f.Runtime.Release(ctx, f.Good), "Release")
		expect(p, "after taking the changes back", true, false)
	})
}
