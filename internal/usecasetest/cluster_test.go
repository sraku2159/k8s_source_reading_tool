package usecasetest_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// restarted は、前のプロセスを止めてから起動し直したときの状態の並び。
var restarted = []domain.ComponentState{domain.StateShuttingDown, domain.StateStopped, domain.StateInitializing, domain.StateRunning}

// TestStartLaunchesControlPlaneWithDefaults は、要件の「UI でクラスタの起動ボタンを押す」行を、
// 偽の実装で確かめる。4つのコンポーネントがデフォルトの設定で、依存の順に起動し、UI に「起動中」が届く。
// `kubectl get --raw /readyz` は本物の実装での受入テストで確かめる。
func TestStartLaunchesControlPlaneWithDefaults(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	stopRelay := h.relay(ctx)
	changes := h.subscribe(ctx)

	src, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if src.Resolved.Commit != commit137 {
		t.Errorf("Start built commit %q, want %q", src.Resolved.Commit, commit137)
	}
	h.expectAll(ctx, domain.StateRunning)
	for _, n := range names() {
		loaded, err := h.supervisor.LoadedSettings(ctx, n)
		if err != nil {
			t.Fatalf("LoadedSettings(%q): %v", n, err)
		}
		if !noFlags(loaded) {
			t.Errorf("%q started with %+v, want the default settings", n, loaded)
		}
	}

	// 依存する先が「起動中」になってから、依存する側を起動する。
	runningAt := map[domain.ComponentName]int{}
	for i, c := range drain(changes) {
		if c.State == domain.StateRunning {
			runningAt[c.Component] = i
		}
	}
	for _, d := range controlPlane {
		for _, dep := range d.DependsOn {
			if runningAt[dep] >= runningAt[d.Name] {
				t.Errorf("%q became running before its dependency %q", d.Name, dep)
			}
		}
	}

	// 全体図に「起動中」を出すための状態の変化が、UI に配信される。
	last := map[string]string{}
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, e := range h.componentStates() {
			if e.Time.IsZero() {
				t.Fatalf("component state event %+v has no time", e)
			}
			last[e.Component] = e.State
		}
		all := true
		for _, n := range names() {
			all = all && last[string(n)] == string(domain.StateRunning)
		}
		if all {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("last states delivered to the UI = %v, want running for all components", last)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := stopRelay(); err != nil {
		t.Fatalf("relay: %v", err)
	}
}

// TestStartBuildsFromResolvedCommit は、要件の「設定で参照先を別のリポジトリ、ブランチ、タグ、コミットに
// 変えて起動する」行を確かめる。SourceRepository が解決したコミットのファイルを取り出し、その参照先の
// Go の版で、そこからすべてをビルドして起動する。
func TestStartBuildsFromResolvedCommit(t *testing.T) {
	cases := []struct {
		name      string
		spec      domain.SourceSpec
		commit    string
		version   string
		goVersion string
	}{
		{"tag", domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}, commit136, "v1.36.0", "1.26.2"},
		{"branch", domain.SourceSpec{Location: upstream, Ref: "release-1.37"}, commit137, "v1.37.0", "1.27.1"},
		{"commit", domain.SourceSpec{Location: upstream, Ref: commit136}, commit136, "v1.36.0", "1.26.2"},
		// フォークは .go-version を持たないので、go.mod の版を使う。
		{"another repository", domain.SourceSpec{Location: fork, Ref: "my-branch"}, commitFork, "v1.37.0-fork", "1.27.0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			ctx := testContext(t)
			src, err := h.cluster.Start(ctx, c.spec)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			if src.Resolved.Commit != c.commit || src.Resolved.Spec != c.spec || src.GoVersion != c.goVersion {
				t.Errorf("Start returned %+v, want commit %q of %+v with Go %q", src, c.commit, c.spec, c.goVersion)
			}
			h.expectAll(ctx, domain.StateRunning)
			h.expectBuiltFrom(c.commit, c.goVersion)
			// ビルドしたディレクトリには、そのコミットのファイルが取り出されている。
			got, err := os.ReadFile(filepath.Join(src.Dir, "VERSION"))
			if err != nil {
				t.Fatalf("read the fetched source: %v", err)
			}
			if string(got) != c.version {
				t.Errorf("fetched VERSION = %q, want %q", got, c.version)
			}
		})
	}
}

// TestStartWithAnotherRefRestartsEveryComponent は、動いているクラスタの参照先を変えて起動し直すと、
// すべてのコンポーネントが新しいコミットからビルドし直され、前のプロセスを止めてから起動し直すことを確かめる。
func TestStartWithAnotherRefRestartsEveryComponent(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err != nil {
		t.Fatalf("Start v1.36.0: %v", err)
	}
	h.expectBuiltFrom(commit136, "1.26.2")
	changes := h.subscribe(ctx)
	if _, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}); err != nil {
		t.Fatalf("Start v1.37.0: %v", err)
	}
	h.expectAll(ctx, domain.StateRunning)
	h.expectBuiltFrom(commit137, "1.27.1")
	got := statesOf(drain(changes))
	for _, n := range names() {
		if !slices.Equal(got[n], restarted) {
			t.Errorf("%q went through %v, want %v", n, got[n], restarted)
		}
	}
}

// TestStartKeepsRunningClusterWhenRefIsUnknown は、存在しない参照先では何もビルドせず、
// 動いているクラスタをそのまま動かし続けることを確かめる。
func TestStartKeepsRunningClusterWhenRefIsUnknown(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	changes := h.subscribe(ctx)

	_, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "no-such-branch"})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Start with an unknown ref: got %v, want ErrNotFound", err)
	}
	if got := drain(changes); len(got) != 0 {
		t.Errorf("components changed state after a failed resolve: %+v", got)
	}
	h.expectAll(ctx, domain.StateRunning)
	h.expectBuiltFrom(commit136, "1.26.2")

	failed := false
	for _, p := range h.progress() {
		if p.Step == usecase.StepResolveSource && p.Status == usecase.StatusFailed && p.Error != "" {
			failed = true
		}
	}
	if !failed {
		t.Errorf("no failed resolve-source progress was delivered: %+v", h.progress())
	}
}

// TestStartKeepsRunningClusterWhenBuildFails は、動いているクラスタで、別の参照先のビルドが1つ失敗したとき、
// どのコンポーネントも前のプロセスのまま「起動中」で動き続け、そのあとの Stop ですべて止まることを確かめる。
func TestStartKeepsRunningClusterWhenBuildFails(t *testing.T) {
	h := newHarness(t, failBuildOf("kube-scheduler", commit137))
	ctx := testContext(t)
	if _, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err != nil {
		t.Fatalf("Start v1.36.0: %v", err)
	}
	changes := h.subscribe(ctx)
	if _, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}); err == nil {
		t.Fatal("Start v1.37.0 succeeded although kube-scheduler fails to build")
	}
	if got := drain(changes); len(got) != 0 {
		t.Errorf("components changed state after a failed build: %+v", got)
	}
	h.expectAll(ctx, domain.StateRunning)
	if err := h.cluster.ResetData(ctx); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("ResetData of the running cluster: got %v, want ErrNotReady", err)
	}

	if err := h.cluster.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	h.expectAll(ctx, domain.StateStopped)
	got := statesOf(drain(changes))
	for _, n := range names() {
		want := []domain.ComponentState{domain.StateShuttingDown, domain.StateStopped}
		if !slices.Equal(got[n], want) {
			t.Errorf("%q went through %v on Stop, want %v", n, got[n], want)
		}
	}
}

// TestStartStartsNothingWhenBuildFails は、止まっているクラスタでビルドに失敗したら、どのコンポーネントも
// 起動しないことを確かめる。
func TestStartStartsNothingWhenBuildFails(t *testing.T) {
	h := newHarness(t, brokenComponent("kube-scheduler"))
	ctx := testContext(t)
	if _, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err == nil {
		t.Fatal("Start succeeded although kube-scheduler fails to build")
	}
	for _, n := range names() {
		st, err := h.supervisor.State(ctx, n)
		if err != nil {
			t.Fatalf("State(%q): %v", n, err)
		}
		if st == domain.StateRunning {
			t.Errorf("%q is running although the build failed", n)
		}
	}
}

// TestRebuildRestartsOnlyThatComponent は、要件の「kube-controller-manager の詳細ページで設定値を1つ変え、
// ビルドボタンを押す」行を確かめる。kube-controller-manager だけがビルドし直され、前のプロセスを止めてから
// 再起動し、ほかのコンポーネントは状態を変えずに動き続け、起動時に読み込んだ値が変更後の値になる。
func TestRebuildRestartsOnlyThatComponent(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	changes := h.subscribe(ctx)
	settings := domain.Settings{Flags: map[string]string{"concurrent-deployment-syncs": "10"}}

	p, err := h.cluster.Rebuild(ctx, kcm, settings)
	if err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	if p.Component != kcm || p.PID <= 0 {
		t.Errorf("Rebuild returned %+v", p)
	}

	got := statesOf(drain(changes))
	for n, states := range got {
		if n != kcm {
			t.Errorf("%q changed state while %q was rebuilt: %v", n, kcm, states)
		}
	}
	if !slices.Equal(got[kcm], restarted) {
		t.Errorf("%q went through %v, want %v", kcm, got[kcm], restarted)
	}
	h.expectAll(ctx, domain.StateRunning)
	h.expectBuiltFrom(commit137, "1.27.1")

	loaded, err := h.supervisor.LoadedSettings(ctx, kcm)
	if err != nil {
		t.Fatalf("LoadedSettings: %v", err)
	}
	if !maps.Equal(loaded.Flags, settings.Flags) {
		t.Errorf("%q loaded %v, want %v", kcm, loaded.Flags, settings.Flags)
	}
	for _, n := range names() {
		if n == kcm {
			continue
		}
		loaded, err := h.supervisor.LoadedSettings(ctx, n)
		if err != nil {
			t.Fatalf("LoadedSettings(%q): %v", n, err)
		}
		if !noFlags(loaded) {
			t.Errorf("%q loaded %+v, want the default settings", n, loaded)
		}
	}

	// クラスタを止めて起動し直しても、変えた設定値を使い続ける。
	if err := h.cluster.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start again: %v", err)
	}
	loaded, err = h.supervisor.LoadedSettings(ctx, kcm)
	if err != nil {
		t.Fatalf("LoadedSettings after restart: %v", err)
	}
	if !maps.Equal(loaded.Flags, settings.Flags) {
		t.Errorf("after restarting the cluster, %q loaded %v, want %v", kcm, loaded.Flags, settings.Flags)
	}
}

// TestRebuildNeedsStartedClusterAndKnownComponent は、ビルドし直す前提を確かめる。
func TestRebuildNeedsStartedClusterAndKnownComponent(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{}); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("Rebuild before Start: got %v, want ErrNotReady", err)
	}
	if _, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := h.cluster.Rebuild(ctx, "kaidoku-unknown", domain.Settings{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Rebuild of an unknown component: got %v, want ErrNotFound", err)
	}
}

// TestRebuildBuildsLocalEdits は、要件の「手元のソースコードにログを出す行を1行追加し、ビルドし直す」行を、
// 偽の実装で確かめる。作業ツリーを指定して起動すると、作業ツリーをそのままビルドに使い、手元で書き換えた
// 中身が、ビルドし直したコンポーネントのビルドに渡る。追加したログが出力されることは、本物の実装での受入テストで確かめる。
func TestRebuildBuildsLocalEdits(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	spec := domain.SourceSpec{Location: h.workTree, WorkingTree: true}
	src, err := h.cluster.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if src.Dir != h.workTree || src.Resolved.Commit != commit137 || src.Resolved.Dirty || src.GoVersion != "1.27.1" {
		t.Errorf("Start returned %+v, want the clean working tree %q at %q with Go 1.27.1", src, h.workTree, commit137)
	}
	// 作業ツリーは取り出さない。
	if _, err := os.Stat(filepath.Join(h.workDir, "source")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the working tree was fetched into the work directory: %v", err)
	}

	path := filepath.Join(h.workTree, filepath.FromSlash(kcmSource))
	const logLine = `	klog.InfoS("kaidoku: syncing deployment")`
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the working tree: %v", err)
	}
	edited := strings.Replace(string(original), "func Run() {\n", "func Run() {\n"+logLine+"\n", 1)
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatalf("edit the working tree: %v", err)
	}

	if _, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{}); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	kcmBuilds := h.observed.builds(kcm)
	if len(kcmBuilds) != 2 || kcmBuilds[1] != edited {
		t.Errorf("%q was built from %q, want the edited source last", kcm, kcmBuilds)
	}
	built, _ := h.supervisor.BuiltFrom(kcm)
	if built.Dir != h.workTree || !built.Resolved.Dirty || built.Resolved.Commit != commit137 {
		t.Errorf("%q was built from %+v, want the dirty working tree %q at %q", kcm, built, h.workTree, commit137)
	}
	// ほかのコンポーネントはビルドし直さない。
	for _, n := range names() {
		if n == kcm {
			continue
		}
		if b := h.observed.builds(n); len(b) != 1 || b[0] != string(original) {
			t.Errorf("%q was built %d times from %q, want once from the original source", n, len(b), b)
		}
	}
	h.expectAll(ctx, domain.StateRunning)
}

// TestStopResetDataAndStart は、要件の「クラスタを停止し、etcd のデータを初期化してから起動する」行を確かめる。
// 止めるときは依存する側から止め、データはすべて止まってから消し、そのあと空の状態から起動する。
func TestStopResetDataAndStart(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	spec := domain.SourceSpec{Location: upstream, Ref: "master"}
	if _, err := h.cluster.Start(ctx, spec); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// 動いているあいだは消さない。
	if err := h.cluster.ResetData(ctx); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("ResetData while running: got %v, want ErrNotReady", err)
	}
	for _, n := range names() {
		if got := h.supervisor.DataResets(n); got != 0 {
			t.Errorf("data of %q was reset %d times while running", n, got)
		}
	}

	changes := h.subscribe(ctx)
	if err := h.cluster.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	h.expectAll(ctx, domain.StateStopped)
	stoppedAt := map[domain.ComponentName]int{}
	for i, c := range drain(changes) {
		if c.State == domain.StateStopped {
			stoppedAt[c.Component] = i
		}
	}
	for _, d := range controlPlane {
		for _, dep := range d.DependsOn {
			if stoppedAt[dep] <= stoppedAt[d.Name] {
				t.Errorf("%q stopped before %q, which depends on it", dep, d.Name)
			}
		}
	}

	if err := h.cluster.ResetData(ctx); err != nil {
		t.Fatalf("ResetData: %v", err)
	}
	for _, n := range names() {
		if got := h.supervisor.DataResets(n); got != 1 {
			t.Errorf("data of %q was reset %d times, want 1", n, got)
		}
	}

	// 同じコミットで起動し直す（取り出し済みのディレクトリに Fetch し直す）。
	if _, err := h.cluster.Start(ctx, spec); err != nil {
		t.Fatalf("Start after ResetData: %v", err)
	}
	h.expectAll(ctx, domain.StateRunning)
}
