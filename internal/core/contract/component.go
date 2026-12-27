package contract

import (
	"context"
	"path/filepath"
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

}

// SourceCatalogFixture は SourceCatalog の契約テストの入力。
type SourceCatalogFixture struct {
	Catalog port.SourceCatalog
	// Components は、Catalog と組み合わせて使うコンポーネントの定義（ComponentCatalog.List が返すもの）。
	Components []domain.ComponentDefinition
}

// RunSourceCatalog は SourceCatalog の契約テスト。
func RunSourceCatalog(t *testing.T, newFixture func(t *testing.T) SourceCatalogFixture) {
	t.Run("SourcesAreValid", func(t *testing.T) {
		f := newFixture(t)
		sources, err := f.Catalog.Sources(testContext(t))
		must(t, err, "Sources")
		if len(sources) == 0 {
			t.Fatal("Sources returned no definitions")
		}
		must(t, domain.ValidateSources(sources, f.Components), "ValidateSources")
	})
}

// ComponentRuntimeFixture は、port.ComponentRuntime に埋め込んだ BuildRunner、ProcessSupervisor、LaunchArgs、LogSource、
// DataResetter、DataVersions の契約テストの入力。6つは状態を共有するので、1つの ComponentRuntime で確かめる。
type ComponentRuntimeFixture struct {
	Runtime port.ComponentRuntime
	// Source は、Good、Other、Broken のビルドに使うソースコード。Dir と GoVersion は、本物の実装がそのまま
	// ビルドに使えるものにする。
	Source domain.BuildSource
	// BrokenSource は、Good のビルドが失敗するソースコード（例: コンパイルできない変更を入れた作業ツリー）。
	BrokenSource domain.BuildSource
	// NewSource は、Source と中身の違う Good のバイナリができるソースコード。Source と同じ Dir（同じ計画の
	// Binary）でもよい。手元のソースコードを1行変えてビルドし直す場合にあたる。
	NewSource domain.BuildSource
	// RunningBinary は、動いているプロセス p のバイナリを見分ける値を返す（本物の実装では、/proc/<PID>/exe の
	// 中身のハッシュ）。中身の違うバイナリには違う値を返す。
	RunningBinary func(t *testing.T, p domain.Process) string
	// Plan は、コンポーネントを src からビルドする計画を返す（本物の実装では、そのコンポーネントのビルドの方法の
	// port.Builder.Plan）。定義のないコンポーネント（Missing）にも、形の整った計画を返す。
	Plan func(name domain.ComponentName, src domain.BuildSource) domain.BuildPlan
	// Good はビルドと起動ができるコンポーネント。
	Good domain.ComponentName
	// DefinedArg は、Good の定義の引数の1つ（--名前=値）。
	DefinedArg string
	// RunningArgs は、動いているプロセス p に渡った引数を返す（本物の実装では /proc/<PID>/cmdline）。
	RunningArgs func(t *testing.T, p domain.Process) []string
	// RunningEnv は、動いているプロセス p に渡った環境変数（NAME=value）を返す（本物の実装では /proc/<PID>/environ）。
	RunningEnv func(t *testing.T, p domain.Process) []string
	// Settings は Good に渡す設定値。デフォルトと違う値にする。起動時に読み込んだ値として返ってくることを確かめる。
	Settings domain.Settings
	// Other は Good と並べて動かすコンポーネント。Good をビルドし直して再起動するあいだも、動き続けることを確かめる。
	Other domain.ComponentName
	// Broken はビルドが失敗するコンポーネント。
	Broken domain.ComponentName
	// Missing は定義のないコンポーネント。
	Missing domain.ComponentName
	// Exit は、動いているプロセス p を、Stop を経ずに終了コード1で自分で終わらせる（本物の実装では、終わる
	// ように作ったテストのプログラムにシグナルを送る）。リーダーを失って終わったプロセスにあたる。
	Exit func(t *testing.T, p domain.Process)
}

// RunBuildRunner は BuildRunner の契約テスト。
func RunBuildRunner(t *testing.T, newFixture func(t *testing.T) ComponentRuntimeFixture) {
	t.Run("UnknownComponent", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		err := f.Runtime.Build(ctx, f.Missing, f.Plan(f.Missing, f.Source), domain.Settings{})
		expectErrorIs(t, err, domain.ErrNotFound, "Build an unknown component")
		_, err = f.Runtime.LastBuild(ctx, f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "LastBuild of an unknown component")
	})

	t.Run("BuildStopped", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		expectBuild(t, f.Runtime, f.Good, domain.BuildNone, false)
		states, err := f.Runtime.States(ctx)
		must(t, err, "States")

		// 止まっているコンポーネントは、ビルドのあいだ building になり、成功したら stopped になる。
		must(t, f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.Source), domain.Settings{}), "Build")
		expectBuild(t, f.Runtime, f.Good, domain.BuildSucceeded, false)
		expectState(t, f.Runtime, f.Good, domain.StateStopped)
		// ビルドのあいだの LastBuild は、そのとき流れた状態の変化で確かめる。
		expectChange(t, states, f.Good, func(c domain.StateChange) bool {
			return c.State == domain.StateBuilding && c.Build.Phase == domain.BuildRunning
		}, "building with the build running")
		expectChange(t, states, f.Good, func(c domain.StateChange) bool {
			return c.Build.Phase == domain.BuildSucceeded
		}, "build succeeded")

		// 起動すると、最後のビルドのあとに起動したことが StartedAfter に残る。
		_, err = f.Runtime.Start(ctx, f.Good)
		must(t, err, "Start")
		t.Cleanup(func() { _ = f.Runtime.Stop(context.Background(), f.Good) })
		expectBuild(t, f.Runtime, f.Good, domain.BuildSucceeded, true)
	})

	t.Run("BuildWhileRunning", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		var before domain.Process
		for _, name := range []domain.ComponentName{f.Good, f.Other} {
			must(t, f.Runtime.Build(ctx, name, f.Plan(name, f.Source), domain.Settings{}), "Build "+string(name))
			p, err := f.Runtime.Start(ctx, name)
			must(t, err, "Start "+string(name))
			t.Cleanup(func() { _ = f.Runtime.Stop(context.Background(), name) })
			if name == f.Good {
				before = p
			}
		}
		oldBinary := f.RunningBinary(t, before)
		changes, err := f.Runtime.States(ctx)
		must(t, err, "States")

		// 動いているコンポーネントを中身の違うソースコードでビルドしても、プロセスも、プロセスの状態も変えない。
		must(t, f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.NewSource), f.Settings), "rebuild")
		expectState(t, f.Runtime, f.Good, domain.StateRunning)
		expectState(t, f.Runtime, f.Other, domain.StateRunning)
		expectBuild(t, f.Runtime, f.Good, domain.BuildSucceeded, false)

		// ビルドのあいだ、Good のプロセスの状態は running のままで、ビルドの状態だけが building、succeeded と変わる。
		// Other の状態は変わらない。
		var builds []domain.BuildPhase
		for len(builds) == 0 || builds[len(builds)-1] != domain.BuildSucceeded {
			c := receive(t, changes, WaitTimeout, "state change during rebuild")
			if c.Component != f.Good {
				t.Errorf("other component changed state while %q was rebuilt: %+v", f.Good, c)
				continue
			}
			if c.State != domain.StateRunning {
				t.Errorf("process state of %q changed to %q during the build", f.Good, c.State)
			}
			if len(builds) == 0 || builds[len(builds)-1] != c.Build.Phase {
				builds = append(builds, c.Build.Phase)
			}
		}
		if !slices.Equal(builds, []domain.BuildPhase{domain.BuildRunning, domain.BuildSucceeded}) {
			t.Errorf("build of %q went through %v, want building then succeeded", f.Good, builds)
		}

		// 新しいビルドは Restart で使い始め、ビルドし直したときのバイナリと設定値で起動する。動いているあいだの
		// ビルドで出力の上書きが失敗し、古いバイナリが起動し直すことはない（0005 の「決めたこと」の1）。
		after, err := f.Runtime.Restart(ctx, f.Good)
		must(t, err, "Restart")
		expectBuild(t, f.Runtime, f.Good, domain.BuildSucceeded, true)
		expectLoaded(t, f.Runtime, f.Good, f.Settings)
		if f.RunningBinary(t, after) == oldBinary {
			t.Errorf("Restart after rebuilding %q from the new source still runs the old binary (%q)", f.Good, after.BinaryPath)
		}
		// 計画の Binary ではなく、起動用に複製したものを起動する。
		if after.BinaryPath == f.Plan(f.Good, f.NewSource).Binary {
			t.Errorf("Restart ran the binary of the build plan %q, want the copy made for starting it", after.BinaryPath)
		}
	})

	t.Run("BuildFailureWhileRunning", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		must(t, f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.Source), f.Settings), "Build")
		_, err := f.Runtime.Start(ctx, f.Good)
		must(t, err, "Start")
		t.Cleanup(func() { _ = f.Runtime.Stop(context.Background(), f.Good) })
		changes, err := f.Runtime.States(ctx)
		must(t, err, "States")

		// 動いているコンポーネントのビルドが失敗しても、前のビルドのプロセスが running のまま動き続ける。
		before := time.Now()
		if err := f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.BrokenSource), domain.Settings{}); err == nil {
			t.Fatal("Build from the broken source succeeded")
		}
		expectState(t, f.Runtime, f.Good, domain.StateRunning)
		failed := expectBuild(t, f.Runtime, f.Good, domain.BuildFailed, false)
		if failed.Reason == "" || failed.Time.IsZero() {
			t.Errorf("failed build %+v has no reason or time", failed)
		}
		expectLoaded(t, f.Runtime, f.Good, f.Settings)
		expectChange(t, changes, f.Good, func(c domain.StateChange) bool {
			if c.State != domain.StateRunning {
				t.Errorf("process state changed to %q during the failed build", c.State)
			}
			return c.Build.Phase == domain.BuildFailed
		}, "build failed while running")
		expectBuildLogSince(t, f.Runtime, f.Good, before)

		// Restart は、前に成功したビルドと、そのときの設定値で起動する。
		_, err = f.Runtime.Restart(ctx, f.Good)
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
		expectState(t, f.Runtime, f.Good, domain.StateRunning)
		expectLoaded(t, f.Runtime, f.Good, f.Settings)
		expectBuild(t, f.Runtime, f.Good, domain.BuildFailed, true)

		// 止まっているときのビルドの失敗は failed になり、Start は前に成功したビルドで起動する。
		must(t, f.Runtime.Stop(ctx, f.Good), "Stop")
		if err := f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.BrokenSource), domain.Settings{}); err == nil {
			t.Fatal("Build from the broken source succeeded")
		}
		expectState(t, f.Runtime, f.Good, domain.StateFailed)
		_, err = f.Runtime.Start(ctx, f.Good)
		must(t, err, "Start after the failed build")
		expectState(t, f.Runtime, f.Good, domain.StateRunning)
		expectLoaded(t, f.Runtime, f.Good, f.Settings)
	})

	t.Run("BuildFailure", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		before := time.Now()
		if err := f.Runtime.Build(ctx, f.Broken, f.Plan(f.Broken, f.Source), domain.Settings{}); err == nil {
			t.Fatal("Build of the broken component succeeded")
		}
		expectState(t, f.Runtime, f.Broken, domain.StateFailed)
		expectBuild(t, f.Runtime, f.Broken, domain.BuildFailed, false)
		expectBuildLogSince(t, f.Runtime, f.Broken, before)
		// 成功したビルドが一度もなければ、起動できない。
		_, err := f.Runtime.Start(ctx, f.Broken)
		expectErrorIs(t, err, domain.ErrNotReady, "Start without a successful build")
	})
}

// RunProcessSupervisor は ProcessSupervisor の契約テスト。
func RunProcessSupervisor(t *testing.T, newFixture func(t *testing.T) ComponentRuntimeFixture) {
	t.Run("StartBeforeBuild", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		_, err := f.Runtime.Start(ctx, f.Good)
		expectErrorIs(t, err, domain.ErrNotReady, "Start before Build")
		_, err = f.Runtime.Restart(ctx, f.Good)
		expectErrorIs(t, err, domain.ErrNotReady, "Restart before Build")
		_, err = f.Runtime.StartHeld(ctx, f.Good)
		expectErrorIs(t, err, domain.ErrNotReady, "StartHeld before Build")
		expectErrorIs(t, f.Runtime.Release(ctx, f.Good), domain.ErrNotReady, "Release before StartHeld")
		_, err = f.Runtime.Running(ctx, f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "Running of an unknown component")
		expectNotRunning(t, f.Runtime, f.Good)
	})

	t.Run("HeldStart", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		must(t, f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.Source), f.Settings), "Build")
		states, err := f.Runtime.States(ctx)
		must(t, err, "States")
		p, err := f.Runtime.StartHeld(ctx, f.Good)
		must(t, err, "StartHeld")
		t.Cleanup(func() { _ = f.Runtime.Stop(context.Background(), f.Good) })
		if p.Component != f.Good || p.PID <= 0 || !filepath.IsAbs(p.BinaryPath) {
			t.Errorf("StartHeld returned %+v", p)
		}
		// 動かすまでは initializing のままで、もう一度呼んでも同じプロセスを返す。
		expectState(t, f.Runtime, f.Good, domain.StateInitializing)
		again, err := f.Runtime.StartHeld(ctx, f.Good)
		must(t, err, "second StartHeld")
		if again != p {
			t.Errorf("second StartHeld returned %+v, want the held process %+v", again, p)
		}
		expectRunning(t, f.Runtime, f.Good, p)
		_, err = f.Runtime.LoadedSettings(ctx, f.Good)
		expectErrorIs(t, err, domain.ErrNotReady, "LoadedSettings of a held process")

		// 動かすと、Start と同じ状態になる。もう一度呼んでも何も起きない。
		must(t, f.Runtime.Release(ctx, f.Good), "Release")
		expectState(t, f.Runtime, f.Good, domain.StateRunning)
		expectStates(t, states, f.Good, domain.StateInitializing, domain.StateRunning)
		expectLoaded(t, f.Runtime, f.Good, f.Settings)
		expectRunning(t, f.Runtime, f.Good, p)
		must(t, f.Runtime.Release(ctx, f.Good), "second Release")
		started, err := f.Runtime.Start(ctx, f.Good)
		must(t, err, "Start after Release")
		if started != p {
			t.Errorf("Start after Release returned %+v, want the same process %+v", started, p)
		}

		// 待たせているプロセスも止められる。止めたあとの Release は動かすものがない。
		must(t, f.Runtime.Stop(ctx, f.Good), "Stop")
		expectStates(t, states, f.Good, domain.StateShuttingDown, domain.StateStopped)
		_, err = f.Runtime.StartHeld(ctx, f.Good)
		must(t, err, "StartHeld after Stop")
		must(t, f.Runtime.Stop(ctx, f.Good), "Stop a held process")
		expectState(t, f.Runtime, f.Good, domain.StateStopped)
		expectStates(t, states, f.Good, domain.StateInitializing, domain.StateShuttingDown, domain.StateStopped)
		expectErrorIs(t, f.Runtime.Release(ctx, f.Good), domain.ErrNotReady, "Release after Stop")

		// 待たせているあいだの Start は、そのプロセスを動かす。
		held, err := f.Runtime.StartHeld(ctx, f.Good)
		must(t, err, "StartHeld before Start")
		started, err = f.Runtime.Start(ctx, f.Good)
		must(t, err, "Start of a held process")
		if started != held {
			t.Errorf("Start of a held process returned %+v, want %+v", started, held)
		}
		expectState(t, f.Runtime, f.Good, domain.StateRunning)
	})

	t.Run("Lifecycle", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		// 最初はデフォルトの設定でビルドして起動する。
		must(t, f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.Source), domain.Settings{}), "Build")
		states, err := f.Runtime.States(ctx)
		must(t, err, "States")
		p, err := f.Runtime.Start(ctx, f.Good)
		must(t, err, "Start")
		t.Cleanup(func() { _ = f.Runtime.Stop(context.Background(), f.Good) })
		if p.Component != f.Good || p.PID <= 0 {
			t.Errorf("Start returned %+v", p)
		}
		// 起動するのは、計画でできるバイナリを起動用に複製したもの（0005 の「決めたこと」の1）。
		if p.BinaryPath == "" || !filepath.IsAbs(p.BinaryPath) {
			t.Errorf("Start returned binary path %q, want an absolute path", p.BinaryPath)
		}
		if p.BinaryPath == f.Plan(f.Good, f.Source).Binary {
			t.Errorf("Start ran the binary of the build plan %q, want the copy made for starting it", p.BinaryPath)
		}
		expectState(t, f.Runtime, f.Good, domain.StateRunning)
		expectStates(t, states, f.Good, domain.StateInitializing, domain.StateRunning)

		// Good を f.Settings でビルドし直して再起動するあいだ、Other は動き続ける。
		must(t, f.Runtime.Build(ctx, f.Other, f.Plan(f.Other, f.Source), domain.Settings{}), "Build other")
		_, err = f.Runtime.Start(ctx, f.Other)
		must(t, err, "Start other")
		t.Cleanup(func() { _ = f.Runtime.Stop(context.Background(), f.Other) })
		must(t, f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.Source), f.Settings), "rebuild")
		during, err := f.Runtime.States(ctx)
		must(t, err, "States during restart")
		p2, err := f.Runtime.Restart(ctx, f.Good)
		must(t, err, "Restart")
		if p2.Component != f.Good || p2.PID <= 0 {
			t.Errorf("Restart returned %+v", p2)
		}
		expectState(t, f.Runtime, f.Good, domain.StateRunning)
		expectState(t, f.Runtime, f.Other, domain.StateRunning)

		// Restart は、前のプロセスを止めてから起動し直す。
		var states2 []domain.ComponentState
		prev := domain.StateRunning
		for len(states2) == 0 || states2[len(states2)-1] != domain.StateRunning {
			c := receive(t, during, WaitTimeout, "state change during restart")
			if c.Component == f.Other {
				t.Errorf("other component changed state while %q was restarted: %+v", f.Good, c)
			}
			if c.Component != f.Good {
				continue
			}
			if c.State != prev {
				states2 = append(states2, c.State)
				prev = c.State
			}
		}
		wantStates := []domain.ComponentState{domain.StateShuttingDown, domain.StateStopped, domain.StateInitializing, domain.StateRunning}
		if !slices.Equal(states2, wantStates) {
			t.Errorf("%q went through %v during restart, want %v", f.Good, states2, wantStates)
		}

		// 再起動したプロセスは、ビルドし直したときの設定値を読み込んでいる。
		expectLoaded(t, f.Runtime, f.Good, f.Settings)

		must(t, f.Runtime.Stop(ctx, f.Good), "Stop")
		expectState(t, f.Runtime, f.Good, domain.StateStopped)
		// 状態の変化は順に届くので、Good が止まるまでに Other の変化が届いていなければ、
		// Other は再起動と停止のあいだ止まっていない。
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
		_, err = f.Runtime.LoadedSettings(ctx, f.Good)
		expectErrorIs(t, err, domain.ErrNotReady, "LoadedSettings after Stop")
		expectNotRunning(t, f.Runtime, f.Good)
		must(t, f.Runtime.Stop(ctx, f.Good), "second Stop")
	})

	t.Run("ExitOnItsOwn", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		must(t, f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.Source), domain.Settings{}), "Build")
		p, err := f.Runtime.Start(ctx, f.Good)
		must(t, err, "Start")
		t.Cleanup(func() { _ = f.Runtime.Stop(context.Background(), f.Good) })
		states, err := f.Runtime.States(ctx)
		must(t, err, "States")
		f.Exit(t, p)
		// 自分で終わったプロセスは failed になり、その変化に終了コードが載る。
		for {
			c := receive(t, states, WaitTimeout, "state change after the process exited")
			if c.Component != f.Good {
				continue
			}
			if c.State != domain.StateFailed {
				if c.Exit != nil {
					t.Errorf("state change %q carries exit %+v, want it only on %q", c.State, *c.Exit, domain.StateFailed)
				}
				continue
			}
			if c.Exit == nil || c.Exit.Code != 1 {
				t.Errorf("state change on exit carries exit %+v, want code 1", c.Exit)
			}
			break
		}
		expectState(t, f.Runtime, f.Good, domain.StateFailed)
		expectNotRunning(t, f.Runtime, f.Good)
		// 止めて起動し直す変化には、終わり方を載せない。
		restarted, err := f.Runtime.States(ctx)
		must(t, err, "States before Restart")
		_, err = f.Runtime.Restart(ctx, f.Good)
		must(t, err, "Restart after exit")
		for {
			c := receive(t, restarted, WaitTimeout, "state change during restart")
			if c.Component != f.Good {
				continue
			}
			if c.Exit != nil {
				t.Errorf("state change %q during restart carries exit %+v", c.State, *c.Exit)
			}
			if c.State == domain.StateRunning {
				break
			}
		}
	})
}

// RunLogSource は LogSource の契約テスト。
func RunLogSource(t *testing.T, newFixture func(t *testing.T) ComponentRuntimeFixture) {
	t.Run("RunLog", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		must(t, f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.Source), domain.Settings{}), "Build")
		_, err := f.Runtime.Start(ctx, f.Good)
		must(t, err, "Start")
		t.Cleanup(func() { _ = f.Runtime.Stop(context.Background(), f.Good) })

		logs, err := f.Runtime.Logs(ctx, f.Good, domain.LogRun)
		must(t, err, "Logs")
		line := receive(t, logs, WaitTimeout, "run log line")
		if line.Component != f.Good || line.Kind != domain.LogRun {
			t.Errorf("log line %+v belongs to another component or kind", line)
		}
	})

	t.Run("ClosesWhenContextEnds", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(testContext(t))
		logs, err := f.Runtime.Logs(ctx, f.Good, domain.LogBuild)
		must(t, err, "Logs")
		cancel()
		expectClosed(t, logs, "Logs after the context ended")
	})
}

// RunDataResetter は DataResetter の契約テスト。
func RunDataResetter(t *testing.T, newFixture func(t *testing.T) ComponentRuntimeFixture) {
	t.Run("UnknownComponent", func(t *testing.T) {
		f := newFixture(t)
		err := f.Runtime.ResetData(testContext(t), f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "ResetData of an unknown component")
	})

	t.Run("ResetData", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		must(t, f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.Source), f.Settings), "Build")
		_, err := f.Runtime.Start(ctx, f.Good)
		must(t, err, "Start")
		t.Cleanup(func() { _ = f.Runtime.Stop(context.Background(), f.Good) })

		err = f.Runtime.ResetData(ctx, f.Good)
		expectErrorIs(t, err, domain.ErrNotReady, "ResetData while running")
		expectState(t, f.Runtime, f.Good, domain.StateRunning)

		must(t, f.Runtime.Stop(ctx, f.Good), "Stop")
		must(t, f.Runtime.ResetData(ctx, f.Good), "ResetData after Stop")
		// データを消しても、ビルドし直さずに起動できる。
		_, err = f.Runtime.Start(ctx, f.Good)
		must(t, err, "Start after ResetData")
		expectState(t, f.Runtime, f.Good, domain.StateRunning)
	})
}

// expectBuild は、LastBuild の段階と StartedAfter を確かめ、LastBuild を返す。
func expectBuild(t *testing.T, s port.BuildRunner, name domain.ComponentName, phase domain.BuildPhase, startedAfter bool) domain.BuildStatus {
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

// expectRunning は、Running が want を返すことを確かめる。
func expectRunning(t *testing.T, s port.ProcessSupervisor, name domain.ComponentName, want domain.Process) {
	t.Helper()
	got, err := s.Running(testContext(t), name)
	must(t, err, "Running")
	if got != want {
		t.Errorf("Running(%q) = %+v, want %+v", name, got, want)
	}
}

// expectNotRunning は、止まっているコンポーネントでは Running が domain.ErrNotReady を返し、起動もしないことを確かめる。
func expectNotRunning(t *testing.T, s port.ProcessSupervisor, name domain.ComponentName) {
	t.Helper()
	before, err := s.State(testContext(t), name)
	must(t, err, "State")
	_, err = s.Running(testContext(t), name)
	expectErrorIs(t, err, domain.ErrNotReady, "Running of a "+string(before)+" component")
	expectState(t, s, name, before)
}

func expectLoaded(t *testing.T, s port.ProcessSupervisor, name domain.ComponentName, want domain.Settings) {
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
func expectBuildLogSince(t *testing.T, s port.LogSource, name domain.ComponentName, since time.Time) {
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

func expectState(t *testing.T, s port.ProcessSupervisor, name domain.ComponentName, want domain.ComponentState) {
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
