package contract

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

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

	t.Run("SourcesAreValid", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		defs, err := f.Catalog.List(ctx)
		must(t, err, "List")
		sources, err := f.Catalog.Sources(ctx)
		must(t, err, "Sources")
		if len(sources) == 0 {
			t.Fatal("Sources returned no definitions")
		}
		must(t, domain.ValidateSources(sources, defs), "ValidateSources")
	})
}

// ComponentSupervisorFixture は ComponentSupervisor の契約テストの入力。
type ComponentSupervisorFixture struct {
	Supervisor port.ComponentSupervisor
	// Source は、Good、Other、Broken のビルドに使うソースコード。Dir と GoVersion は、本物の実装がそのまま
	// ビルドに使えるものにする。
	Source domain.BuildSource
	// BrokenSource は、Good のビルドが失敗するソースコード（例: コンパイルできない変更を入れた作業ツリー）。
	BrokenSource domain.BuildSource
	// Plan は、コンポーネントを src からビルドする計画を返す（本物の実装では、そのコンポーネントのビルドの方法の
	// port.Builder.Plan）。定義のないコンポーネント（Missing）にも、形の整った計画を返す。
	Plan func(name domain.ComponentName, src domain.BuildSource) domain.BuildPlan
	// Good はビルドと起動ができるコンポーネント。
	Good domain.ComponentName
	// Settings は Good に渡す設定値。デフォルトと違う値にする。起動時に読み込んだ値として返ってくることを確かめる。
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
		err := f.Supervisor.Build(ctx, f.Missing, f.Plan(f.Missing, f.Source), domain.Settings{})
		expectErrorIs(t, err, domain.ErrNotFound, "Build an unknown component")
		err = f.Supervisor.ResetData(ctx, f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "ResetData of an unknown component")
		_, err = f.Supervisor.LastBuild(ctx, f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "LastBuild of an unknown component")
	})

	t.Run("ResetData", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		must(t, f.Supervisor.Build(ctx, f.Good, f.Plan(f.Good, f.Source), f.Settings), "Build")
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
		ctx := testContext(t)
		expectBuild(t, f.Supervisor, f.Good, domain.BuildNone, false)
		_, err := f.Supervisor.Start(ctx, f.Good)
		expectErrorIs(t, err, domain.ErrNotReady, "Start before Build")
	})

	t.Run("Lifecycle", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		states, err := f.Supervisor.States(ctx)
		must(t, err, "States")

		// 最初はデフォルトの設定で起動する。止まっているコンポーネントは、ビルドのあいだ building になる。
		must(t, f.Supervisor.Build(ctx, f.Good, f.Plan(f.Good, f.Source), domain.Settings{}), "Build")
		expectBuild(t, f.Supervisor, f.Good, domain.BuildSucceeded, false)
		p, err := f.Supervisor.Start(ctx, f.Good)
		must(t, err, "Start")
		t.Cleanup(func() { _ = f.Supervisor.Stop(context.Background(), f.Good) })
		if p.Component != f.Good || p.PID <= 0 {
			t.Errorf("Start returned %+v", p)
		}
		// 起動するのは、計画でできるバイナリ。
		if want := f.Plan(f.Good, f.Source).Binary; p.BinaryPath != want {
			t.Errorf("Start ran %q, want the binary of the build plan %q", p.BinaryPath, want)
		}
		expectState(t, f.Supervisor, f.Good, domain.StateRunning)
		expectBuild(t, f.Supervisor, f.Good, domain.BuildSucceeded, true)
		// ビルドのあいだの LastBuild は、そのとき流れた状態の変化で確かめる。
		expectChange(t, states, f.Good, func(c domain.StateChange) bool {
			return c.State == domain.StateBuilding && c.Build.Phase == domain.BuildRunning
		}, "building with the build running")
		expectChange(t, states, f.Good, func(c domain.StateChange) bool {
			return c.Build.Phase == domain.BuildSucceeded
		}, "build succeeded")
		expectStates(t, states, f.Good, domain.StateInitializing, domain.StateRunning)

		logs, err := f.Supervisor.Logs(ctx, f.Good, domain.LogRun)
		must(t, err, "Logs")
		line := receive(t, logs, WaitTimeout, "run log line")
		if line.Component != f.Good || line.Kind != domain.LogRun {
			t.Errorf("log line %+v belongs to another component or kind", line)
		}

		// Good を f.Settings でビルドし直して再起動するあいだ、Other は動き続ける。
		must(t, f.Supervisor.Build(ctx, f.Other, f.Plan(f.Other, f.Source), domain.Settings{}), "Build other")
		_, err = f.Supervisor.Start(ctx, f.Other)
		must(t, err, "Start other")
		t.Cleanup(func() { _ = f.Supervisor.Stop(context.Background(), f.Other) })
		during, err := f.Supervisor.States(ctx)
		must(t, err, "States during restart")

		// 動いているコンポーネントをビルドしても、プロセスも、プロセスの状態も変えない。
		must(t, f.Supervisor.Build(ctx, f.Good, f.Plan(f.Good, f.Source), f.Settings), "rebuild")
		expectState(t, f.Supervisor, f.Good, domain.StateRunning)
		expectBuild(t, f.Supervisor, f.Good, domain.BuildSucceeded, false)
		p2, err := f.Supervisor.Restart(ctx, f.Good)
		must(t, err, "Restart")
		if p2.Component != f.Good || p2.PID <= 0 {
			t.Errorf("Restart returned %+v", p2)
		}
		expectState(t, f.Supervisor, f.Good, domain.StateRunning)
		expectState(t, f.Supervisor, f.Other, domain.StateRunning)
		expectBuild(t, f.Supervisor, f.Good, domain.BuildSucceeded, true)

		// ビルドのあいだ、Good のプロセスの状態は running のままで、ビルドの状態だけが building、succeeded と変わる。
		// そのあと Restart で、前のプロセスを止めてから起動し直す。
		var states2 []domain.ComponentState
		var builds []domain.BuildPhase
		prev := domain.StateRunning
		for len(states2) == 0 || states2[len(states2)-1] != domain.StateRunning {
			c := receive(t, during, WaitTimeout, "state change during rebuild and restart")
			if c.Component == f.Other {
				t.Errorf("other component changed state while %q was rebuilt and restarted: %+v", f.Good, c)
			}
			if c.Component != f.Good {
				continue
			}
			if len(builds) == 0 || builds[len(builds)-1] != c.Build.Phase {
				builds = append(builds, c.Build.Phase)
			}
			if c.State != prev {
				states2 = append(states2, c.State)
				prev = c.State
			}
		}
		wantStates := []domain.ComponentState{domain.StateShuttingDown, domain.StateStopped, domain.StateInitializing, domain.StateRunning}
		if !slices.Equal(states2, wantStates) {
			t.Errorf("%q went through %v during rebuild and restart, want %v", f.Good, states2, wantStates)
		}
		if !slices.Equal(builds, []domain.BuildPhase{domain.BuildRunning, domain.BuildSucceeded}) {
			t.Errorf("build of %q went through %v, want building then succeeded", f.Good, builds)
		}

		// 再起動したプロセスは、ビルドし直したときの設定値を読み込んでいる。
		expectLoaded(t, f.Supervisor, f.Good, f.Settings)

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

	t.Run("BuildFailureWhileRunning", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		must(t, f.Supervisor.Build(ctx, f.Good, f.Plan(f.Good, f.Source), f.Settings), "Build")
		_, err := f.Supervisor.Start(ctx, f.Good)
		must(t, err, "Start")
		t.Cleanup(func() { _ = f.Supervisor.Stop(context.Background(), f.Good) })
		changes, err := f.Supervisor.States(ctx)
		must(t, err, "States")

		// 動いているコンポーネントのビルドが失敗しても、前のビルドのプロセスが running のまま動き続ける。
		before := time.Now()
		if err := f.Supervisor.Build(ctx, f.Good, f.Plan(f.Good, f.BrokenSource), domain.Settings{}); err == nil {
			t.Fatal("Build from the broken source succeeded")
		}
		expectState(t, f.Supervisor, f.Good, domain.StateRunning)
		failed := expectBuild(t, f.Supervisor, f.Good, domain.BuildFailed, false)
		if failed.Reason == "" || failed.Time.IsZero() {
			t.Errorf("failed build %+v has no reason or time", failed)
		}
		expectLoaded(t, f.Supervisor, f.Good, f.Settings)
		expectChange(t, changes, f.Good, func(c domain.StateChange) bool {
			if c.State != domain.StateRunning {
				t.Errorf("process state changed to %q during the failed build", c.State)
			}
			return c.Build.Phase == domain.BuildFailed
		}, "build failed while running")
		expectBuildLogSince(t, f.Supervisor, f.Good, before)

		// Restart は、前に成功したビルドと、そのときの設定値で起動する。
		_, err = f.Supervisor.Restart(ctx, f.Good)
		must(t, err, "Restart after the failed build")
		// initializing を流す前に StartedAfter を立てるので、全体図は失敗から initializing、running と変わる。
		expectChange(t, changes, f.Good, func(c domain.StateChange) bool {
			if c.State == domain.StateShuttingDown && c.Build.StartedAfter {
				t.Errorf("shutting-down change %+v already has StartedAfter", c)
			}
			if c.State != domain.StateInitializing {
				return false
			}
			if !c.Build.StartedAfter || c.Build.Phase != domain.BuildFailed {
				t.Errorf("initializing change %+v, want the failed build with StartedAfter", c)
			}
			return true
		}, "initializing after the failed build")
		expectState(t, f.Supervisor, f.Good, domain.StateRunning)
		expectLoaded(t, f.Supervisor, f.Good, f.Settings)
		expectBuild(t, f.Supervisor, f.Good, domain.BuildFailed, true)

		// 止まっているときのビルドの失敗は failed になり、Start は前に成功したビルドで起動する。
		must(t, f.Supervisor.Stop(ctx, f.Good), "Stop")
		if err := f.Supervisor.Build(ctx, f.Good, f.Plan(f.Good, f.BrokenSource), domain.Settings{}); err == nil {
			t.Fatal("Build from the broken source succeeded")
		}
		expectState(t, f.Supervisor, f.Good, domain.StateFailed)
		_, err = f.Supervisor.Start(ctx, f.Good)
		must(t, err, "Start after the failed build")
		expectState(t, f.Supervisor, f.Good, domain.StateRunning)
		expectLoaded(t, f.Supervisor, f.Good, f.Settings)
	})

	t.Run("BuildFailure", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		before := time.Now()
		if err := f.Supervisor.Build(ctx, f.Broken, f.Plan(f.Broken, f.Source), domain.Settings{}); err == nil {
			t.Fatal("Build of the broken component succeeded")
		}
		expectState(t, f.Supervisor, f.Broken, domain.StateFailed)
		expectBuild(t, f.Supervisor, f.Broken, domain.BuildFailed, false)
		expectBuildLogSince(t, f.Supervisor, f.Broken, before)
		// 成功したビルドが一度もなければ、起動できない。
		_, err := f.Supervisor.Start(ctx, f.Broken)
		expectErrorIs(t, err, domain.ErrNotReady, "Start without a successful build")
	})
}

// expectBuild は、LastBuild の段階と StartedAfter を確かめ、LastBuild を返す。
func expectBuild(t *testing.T, s port.ComponentSupervisor, name domain.ComponentName, phase domain.BuildPhase, startedAfter bool) domain.BuildStatus {
	t.Helper()
	got, err := s.LastBuild(testContext(t), name)
	must(t, err, "LastBuild")
	if got.Phase != phase || got.StartedAfter != startedAfter {
		t.Errorf("LastBuild(%q) = %+v, want phase %q and StartedAfter %v", name, got, phase, startedAfter)
	}
	if phase != domain.BuildNone && got.Time.IsZero() {
		t.Errorf("LastBuild(%q) = %+v has no time", name, got)
	}
	return got
}

func expectLoaded(t *testing.T, s port.ComponentSupervisor, name domain.ComponentName, want domain.Settings) {
	t.Helper()
	loaded, err := s.LoadedSettings(testContext(t), name)
	must(t, err, "LoadedSettings")
	for flag, w := range want.Flags {
		if got := loaded.Flags[flag]; got != w {
			t.Errorf("loaded flag %s = %q, want %q", flag, got, w)
		}
	}
	for gate, w := range want.FeatureGates {
		if got, ok := loaded.FeatureGates[gate]; !ok || got != w {
			t.Errorf("loaded feature gate %s = %v (present %v), want %v", gate, got, ok, w)
		}
	}
}

// expectChange は、name の変化のうち match に合うものが届くまで待つ。
func expectChange(t *testing.T, ch <-chan domain.StateChange, name domain.ComponentName, match func(domain.StateChange) bool, what string) {
	t.Helper()
	for {
		c := receive(t, ch, WaitTimeout, what)
		if c.Time.IsZero() {
			t.Errorf("state change %+v has no time", c)
		}
		if c.Component == name && match(c) {
			return
		}
	}
}

// expectBuildLogSince は、since よりあとのビルドのログが残っていることを確かめる。
func expectBuildLogSince(t *testing.T, s port.ComponentSupervisor, name domain.ComponentName, since time.Time) {
	t.Helper()
	logs, err := s.Logs(testContext(t), name, domain.LogBuild)
	must(t, err, "Logs")
	for {
		line := receive(t, logs, WaitTimeout, "build log line of the failed build")
		if !line.Time.Before(since) {
			return
		}
	}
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
