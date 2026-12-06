package contract

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ComponentCatalogFixture は ComponentCatalog の契約テストの入力。
type ComponentCatalogFixture struct {
	Catalog port.ComponentCatalog
}

// RunComponentCatalog は ComponentCatalog の契約テスト。
func RunComponentCatalog(t *testing.T, newFixture func(t *testing.T) ComponentCatalogFixture) {
	t.Run("ListIsValid", func(t *testing.T) {
		f := newFixture(t)
		defs, err := f.Catalog.List(testContext(t))
		must(t, err, "List")
		if len(defs) == 0 {
			t.Fatal("List returned no definitions")
		}
		must(t, domain.ValidateCatalog(defs), "ValidateCatalog")
	})

	t.Run("GetReturnsListedDefinition", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		defs, err := f.Catalog.List(ctx)
		must(t, err, "List")
		for _, d := range defs {
			got, err := f.Catalog.Get(ctx, d.Name)
			must(t, err, "Get "+string(d.Name))
			if !reflect.DeepEqual(got, d) {
				t.Errorf("Get(%q) = %+v, want %+v", d.Name, got, d)
			}
		}
	})

	t.Run("GetUnknown", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Catalog.Get(testContext(t), "kaidoku-contract-unknown")
		expectErrorIs(t, err, domain.ErrNotFound, "Get with an unknown name")
	})
}

// ComponentSupervisorFixture は ComponentSupervisor の契約テストの入力。
type ComponentSupervisorFixture struct {
	Supervisor port.ComponentSupervisor
	// Source は、Good、Other、Broken のビルドに使うソースコード。Dir と GoVersion は、本物の実装がそのまま
	// ビルドに使えるものにする。
	Source domain.BuildSource
	// Good はビルドと起動ができるコンポーネント。
	Good domain.ComponentName
	// Settings は Good に渡す設定値。デフォルトと違う値にする。Good をデフォルトの設定で起動したあと、
	// この値でビルドし直して再起動し、起動時に読み込んだ値として返ってくることを確かめる。
	Settings domain.Settings
	// Other は Good と並べて動かすコンポーネント。Good をビルドし直して再起動するあいだも、動き続けることを確かめる。
	Other domain.ComponentName
	// Broken はビルドが失敗するコンポーネント。
	Broken domain.ComponentName
	// Missing は定義のないコンポーネント。
	Missing domain.ComponentName
}

// RunComponentSupervisor は ComponentSupervisor の契約テスト。
func RunComponentSupervisor(t *testing.T, newFixture func(t *testing.T) ComponentSupervisorFixture) {
	t.Run("UnknownComponent", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		err := f.Supervisor.Build(ctx, f.Missing, f.Source, domain.Settings{})
		expectErrorIs(t, err, domain.ErrNotFound, "Build an unknown component")
		err = f.Supervisor.ResetData(ctx, f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "ResetData of an unknown component")
	})

	t.Run("ResetData", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		must(t, f.Supervisor.Build(ctx, f.Good, f.Source, f.Settings), "Build")
		_, err := f.Supervisor.Start(ctx, f.Good)
		must(t, err, "Start")
		t.Cleanup(func() { _ = f.Supervisor.Stop(context.Background(), f.Good) })

		err = f.Supervisor.ResetData(ctx, f.Good)
		expectErrorIs(t, err, domain.ErrNotReady, "ResetData while running")
		expectState(t, f.Supervisor, f.Good, domain.StateRunning)

		must(t, f.Supervisor.Stop(ctx, f.Good), "Stop")
		must(t, f.Supervisor.ResetData(ctx, f.Good), "ResetData after Stop")
		// データを消しても、ビルドし直さずに起動できる。
		_, err = f.Supervisor.Start(ctx, f.Good)
		must(t, err, "Start after ResetData")
		expectState(t, f.Supervisor, f.Good, domain.StateRunning)
	})

	t.Run("StartBeforeBuild", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Supervisor.Start(testContext(t), f.Good)
		expectErrorIs(t, err, domain.ErrNotReady, "Start before Build")
	})

	t.Run("Lifecycle", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		states, err := f.Supervisor.States(ctx)
		must(t, err, "States")

		// 最初はデフォルトの設定で起動する。
		must(t, f.Supervisor.Build(ctx, f.Good, f.Source, domain.Settings{}), "Build")
		p, err := f.Supervisor.Start(ctx, f.Good)
		must(t, err, "Start")
		t.Cleanup(func() { _ = f.Supervisor.Stop(context.Background(), f.Good) })
		if p.Component != f.Good || p.PID <= 0 {
			t.Errorf("Start returned %+v", p)
		}
		expectState(t, f.Supervisor, f.Good, domain.StateRunning)
		expectStates(t, states, f.Good, domain.StateBuilding, domain.StateInitializing, domain.StateRunning)

		logs, err := f.Supervisor.Logs(ctx, f.Good, domain.LogRun)
		must(t, err, "Logs")
		line := receive(t, logs, WaitTimeout, "run log line")
		if line.Component != f.Good || line.Kind != domain.LogRun {
			t.Errorf("log line %+v belongs to another component or kind", line)
		}

		// Good を f.Settings でビルドし直して再起動するあいだ、Other は動き続ける。
		must(t, f.Supervisor.Build(ctx, f.Other, f.Source, domain.Settings{}), "Build other")
		_, err = f.Supervisor.Start(ctx, f.Other)
		must(t, err, "Start other")
		t.Cleanup(func() { _ = f.Supervisor.Stop(context.Background(), f.Other) })
		during, err := f.Supervisor.States(ctx)
		must(t, err, "States during restart")

		// 動いているコンポーネントをビルドしても、プロセスも状態も変えない。
		must(t, f.Supervisor.Build(ctx, f.Good, f.Source, f.Settings), "rebuild")
		expectState(t, f.Supervisor, f.Good, domain.StateRunning)
		p2, err := f.Supervisor.Restart(ctx, f.Good)
		must(t, err, "Restart")
		if p2.Component != f.Good || p2.PID <= 0 {
			t.Errorf("Restart returned %+v", p2)
		}
		expectState(t, f.Supervisor, f.Good, domain.StateRunning)
		expectState(t, f.Supervisor, f.Other, domain.StateRunning)

		// ビルドのあいだに Good の状態は変わらず、Restart で前のプロセスを止めてから起動し直す。
		var good []domain.ComponentState
		for len(good) == 0 || good[len(good)-1] != domain.StateRunning {
			c := receive(t, during, WaitTimeout, "state change during rebuild and restart")
			if c.Component == f.Other {
				t.Errorf("other component changed state while %q was rebuilt and restarted: %+v", f.Good, c)
			}
			if c.Component == f.Good {
				good = append(good, c.State)
			}
		}
		if good[0] != domain.StateShuttingDown {
			t.Errorf("%q went through %v during rebuild and restart, want shutting-down first", f.Good, good)
		}
		if !slices.Contains(good, domain.StateInitializing) {
			t.Errorf("%q went through %v during restart, want initializing", f.Good, good)
		}

		// 再起動したプロセスは、ビルドし直したときの設定値を読み込んでいる。
		loaded, err := f.Supervisor.LoadedSettings(ctx, f.Good)
		must(t, err, "LoadedSettings")
		for name, want := range f.Settings.Flags {
			if got := loaded.Flags[name]; got != want {
				t.Errorf("loaded flag %s = %q, want %q", name, got, want)
			}
		}
		for name, want := range f.Settings.FeatureGates {
			if got, ok := loaded.FeatureGates[name]; !ok || got != want {
				t.Errorf("loaded feature gate %s = %v (present %v), want %v", name, got, ok, want)
			}
		}

		must(t, f.Supervisor.Stop(ctx, f.Good), "Stop")
		expectState(t, f.Supervisor, f.Good, domain.StateStopped)
		// 状態の変化は順に届くので、Good が止まるまでに Other の変化が届いていなければ、
		// Other はビルドし直しと再起動のあいだ止まっていない。
		for {
			c := receive(t, during, WaitTimeout, "state change during stop")
			if c.Component == f.Other {
				t.Errorf("other component changed state while %q was stopped: %+v", f.Good, c)
			}
			if c.Component == f.Good && c.State == domain.StateStopped {
				break
			}
		}
		expectStates(t, states, f.Good, domain.StateShuttingDown, domain.StateStopped)
		_, err = f.Supervisor.LoadedSettings(ctx, f.Good)
		expectErrorIs(t, err, domain.ErrNotReady, "LoadedSettings after Stop")
		must(t, f.Supervisor.Stop(ctx, f.Good), "second Stop")
	})

	t.Run("BuildFailure", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		if err := f.Supervisor.Build(ctx, f.Broken, f.Source, domain.Settings{}); err == nil {
			t.Fatal("Build of the broken component succeeded")
		}
		expectState(t, f.Supervisor, f.Broken, domain.StateFailed)
		logs, err := f.Supervisor.Logs(ctx, f.Broken, domain.LogBuild)
		must(t, err, "Logs")
		receive(t, logs, WaitTimeout, "build log line of the failed build")
	})
}

func expectState(t *testing.T, s port.ComponentSupervisor, name domain.ComponentName, want domain.ComponentState) {
	t.Helper()
	got, err := s.State(testContext(t), name)
	must(t, err, "State")
	if got != want {
		t.Errorf("State(%q) = %q, want %q", name, got, want)
	}
}

// expectStates は、want の状態が順に（間にほかの状態を挟んでもよい）届くことを確かめる。
func expectStates(t *testing.T, ch <-chan domain.StateChange, name domain.ComponentName, want ...domain.ComponentState) {
	t.Helper()
	for _, w := range want {
		for {
			c := receive(t, ch, WaitTimeout, "state "+string(w))
			if c.Time.IsZero() {
				t.Errorf("state change %+v has no time", c)
			}
			if c.Component == name && c.State == w {
				break
			}
		}
	}
}
