package usecasetest_test

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// TestStartReportsUnreadableGoVersion は、参照先の Go のバージョンが読めないとき、go-version の手順の失敗を UI に配信し、
// 何もビルドしないことを確かめる。
func TestStartReportsUnreadableGoVersion(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	for _, f := range []string{".go-version", "go.mod"} {
		if err := os.Remove(filepath.Join(h.workTree, f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("remove %s: %v", f, err)
		}
	}
	if _, err := h.start(ctx, domain.SourceSpec{Location: h.workTree, WorkingTree: true}); err == nil {
		t.Fatal("Start succeeded without a Go version")
	}
	var failed *usecase.ProgressEvent
	for _, e := range h.progress() {
		if e.Status == usecase.StatusFailed {
			failed = &e
		}
		if e.Step == usecase.StepBuild {
			t.Errorf("a build step ran without a Go version: %+v", e)
		}
	}
	if failed == nil || failed.Step != usecase.StepGoVersion || failed.Target != h.workTree || failed.Error == "" {
		t.Errorf("failed progress = %+v, want a failed go-version step for %q with the reason", failed, h.workTree)
	}
}

// restarted は、前のプロセスを止めてから起動し直したときの状態の並び。
var restarted = []domain.ComponentState{domain.StateShuttingDown, domain.StateStopped, domain.StateInitializing, domain.StateRunning}

// TestStartLaunchesControlPlaneWithDefaults は、要件の「UI でクラスタの起動ボタンを押す」行を、
// フェイク実装で確かめる。4つのコンポーネントがデフォルトの設定で、依存の順に起動し、UI に「起動中」が届く。
// `kubectl get --raw /readyz` は本物の実装での受入テストで確かめる。
func TestStartLaunchesControlPlaneWithDefaults(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	stopRelay := h.relay(ctx)
	changes := h.subscribe(ctx)

	src, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if src.Resolved.Commit != commit137 {
		t.Errorf("Start built commit %q, want %q", src.Resolved.Commit, commit137)
	}
	h.expectAll(ctx, domain.StateRunning)
	for _, n := range names() {
		loaded, err := h.runtime.LoadedSettings(ctx, n)
		if err != nil {
			t.Fatalf("LoadedSettings(%q): %v", n, err)
		}
		if !noFlags(loaded) {
			t.Errorf("%q started with %+v, want the default settings", n, loaded)
		}
	}

	// 依存する先が「起動中」になってから、依存する側を起動する。
	runningAt := map[domain.ComponentName]int{}
	for i, c := range changes.drain() {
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

	// 全体図に「起動中」を出すための状態の変化が、UI に配信される。ページを開き直したときの問い合わせも同じ。
	allRunning := map[domain.ComponentName]domain.ComponentState{}
	for _, n := range names() {
		allRunning[n] = domain.StateRunning
	}
	h.waitDisplayed(allRunning)
	h.expectStatus(ctx, nil)
	if err := stopRelay(); err != nil {
		t.Fatalf("relay: %v", err)
	}
	// 止まっていたコンポーネントは、全体図で building、initializing、running の順に変わる。
	shown := map[string][]string{}
	for _, e := range h.componentStates() {
		if e.Time.IsZero() {
			t.Errorf("component state event %+v has no time", e)
		}
		if s := shown[e.Component]; len(s) == 0 || s[len(s)-1] != e.State {
			shown[e.Component] = append(s, e.State)
		}
	}
	for _, n := range names() {
		want := []string{"building", "stopped", "initializing", "running"}
		if !slices.Equal(shown[string(n)], want) {
			t.Errorf("%q was shown as %v, want %v", n, shown[string(n)], want)
		}
	}
}

// TestStartBuildsFromResolvedCommit は、要件の「設定で参照先を別のリポジトリ、ブランチ、タグ、コミットに
// 変えて起動する」行を確かめる。SourceFetcher が解決したコミットのファイルを取り出し、その参照先の
// Go のバージョンで、そこからすべてをビルドして起動する。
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
		// フォークは .go-version を持たないので、go.mod のバージョンを使う。
		{"another repository", domain.SourceSpec{Location: fork, Ref: "my-branch"}, commitFork, "v1.37.0-fork", "1.27.0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			ctx := testContext(t)
			src, err := h.start(ctx, c.spec)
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
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err != nil {
		t.Fatalf("Start v1.36.0: %v", err)
	}
	h.expectBuiltFrom(commit136, "1.26.2")
	changes := h.subscribe(ctx)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}); err != nil {
		t.Fatalf("Start v1.37.0: %v", err)
	}
	h.expectAll(ctx, domain.StateRunning)
	h.expectBuiltFrom(commit137, "1.27.1")
	got := changes.transitions()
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
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	changes := h.subscribe(ctx)

	_, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "no-such-branch"})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Start with an unknown ref: got %v, want ErrNotFound", err)
	}
	if got := changes.drain(); len(got) != 0 {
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
// どのコンポーネントも前のプロセスのまま動き続け、全体図ではビルドに失敗したものだけが「失敗」になり、
// そのあとの Stop ですべて止まることを確かめる。ビルドの失敗は、フェイクの runtime そのものが起こす。
func TestStartKeepsRunningClusterWhenBuildFails(t *testing.T) {
	h := newHarness(t, failBuildOf("kube-scheduler", commit137))
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err != nil {
		t.Fatalf("Start v1.36.0: %v", err)
	}
	changes := h.subscribe(ctx)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}); err == nil {
		t.Fatal("Start v1.37.0 succeeded although kube-scheduler fails to build")
	}
	if got := changes.transitions(); len(got) != 0 {
		t.Errorf("processes changed state after a failed build: %v", got)
	}
	h.expectAll(ctx, domain.StateRunning)
	// 使う参照先（Sources）は前のままで、選んだ参照先（SelectedSources）はビルドできなかったものになる。
	for _, tc := range []struct {
		name string
		list []usecase.ComponentSource
		want string
	}{{"Sources", h.cluster.Sources(), "v1.36.0"}, {"SelectedSources", h.cluster.SelectedSources(), "v1.37.0"}} {
		i := slices.IndexFunc(tc.list, func(s usecase.ComponentSource) bool { return s.Component == "kube-scheduler" })
		if i < 0 || tc.list[i].Source.Build.Resolved.Spec.Ref != tc.want {
			t.Errorf("%s = %+v, want kube-scheduler at %s", tc.name, tc.list, tc.want)
		}
	}
	status := h.expectStatus(ctx, map[domain.ComponentName]domain.ComponentState{"kube-scheduler": domain.StateFailed})
	for _, s := range status {
		if s.Component == "kube-scheduler" && (s.Process != string(domain.StateRunning) || s.Build != string(domain.BuildFailed) || s.BuildError == "") {
			t.Errorf("status of kube-scheduler = %+v, want a running process with a failed build and its error", s)
		}
	}
	if err := h.cluster.ResetData(ctx); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("ResetData of the running cluster: got %v, want ErrNotReady", err)
	}

	if err := h.cluster.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	h.expectAll(ctx, domain.StateStopped)
	got := changes.transitions()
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
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err == nil {
		t.Fatal("Start succeeded although kube-scheduler fails to build")
	}
	for _, n := range names() {
		st, err := h.runtime.State(ctx, n)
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
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	stopRelay := h.relay(ctx)
	changes := h.subscribe(ctx)
	settings := domain.Settings{Flags: map[string]string{"concurrent-deployment-syncs": "10"}}

	p, err := h.cluster.Rebuild(ctx, kcm, settings)
	if err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	if p.Component != kcm || p.PID <= 0 {
		t.Errorf("Rebuild returned %+v", p)
	}

	// 要件の「クラスタの起動からビルドし直しまでを全体図で見る」行のうち、ビルドし直しの部分。UI に配信する
	// 全体図の状態は、ビルド中のあと、前のプロセスが動いている起動中に戻り、シャットダウン中、停止、初期化中、
	// 起動中と変わる。ほかのコンポーネントの状態は配信しない（変わらない）。
	h.waitShown(kcm, domain.StateBuilding, domain.StateRunning,
		domain.StateShuttingDown, domain.StateStopped, domain.StateInitializing, domain.StateRunning)
	if err := stopRelay(); err != nil {
		t.Fatalf("relay: %v", err)
	}
	for _, e := range h.componentStates() {
		if e.Component != string(kcm) {
			t.Errorf("%q was delivered while %q was rebuilt: %+v", e.Component, kcm, e)
		}
	}

	raw := changes.drain()
	for _, c := range raw {
		if c.Component != kcm {
			t.Errorf("%q changed state while %q was rebuilt: %+v", c.Component, kcm, c)
		}
	}
	got := changes.transitionsIn(raw)
	if !slices.Equal(got[kcm], restarted) {
		t.Errorf("%q went through %v, want %v", kcm, got[kcm], restarted)
	}
	h.expectAll(ctx, domain.StateRunning)
	h.expectBuiltFrom(commit137, "1.27.1")

	loaded, err := h.runtime.LoadedSettings(ctx, kcm)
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
		loaded, err := h.runtime.LoadedSettings(ctx, n)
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
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start again: %v", err)
	}
	loaded, err = h.runtime.LoadedSettings(ctx, kcm)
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
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := h.cluster.Rebuild(ctx, "kaidoku-unknown", domain.Settings{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Rebuild of an unknown component: got %v, want ErrNotFound", err)
	}
}

// TestRebuildBuildsLocalEdits は、要件の「手元のソースコードにログを出す行を1行追加し、ビルドし直す」行を、
// フェイク実装で確かめる。作業ツリーを指定して起動すると、作業ツリーをそのままビルドに使い、手元で書き換えた
// 中身が、ビルドし直したコンポーネントのビルドに渡る。追加したログが出力されることは、本物の実装での受入テストで確かめる。
func TestRebuildBuildsLocalEdits(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	spec := domain.SourceSpec{Location: h.workTree, WorkingTree: true}
	src, err := h.start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if src.Dir != h.workTree || src.Resolved.Commit != commit137 || src.Resolved.Dirty || src.GoVersion != "1.27.1" {
		t.Errorf("Start returned %+v, want the clean working tree %q at %q with Go 1.27.1", src, h.workTree, commit137)
	}
	// 作業ツリーは取り出さない（etcd は依存に従ったタグを取り出す）。
	if _, err := os.Stat(filepath.Join(h.workDir, "source", string(sourcecatalogfake.SourceKubernetes))); !errors.Is(err, fs.ErrNotExist) {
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
	built, _ := h.runtime.BuiltFrom(kcm)
	if built.Dir != h.workTree || !built.Resolved.Dirty || built.Resolved.Commit != commit137 {
		t.Errorf("%q was built from %+v, want the dirty working tree %q at %q", kcm, built, h.workTree, commit137)
	}
	// ほかのコンポーネントはビルドし直さない。
	for _, n := range names() {
		if n == kcm || n == etcd {
			continue
		}
		if b := h.observed.builds(n); len(b) != 1 || b[0] != string(original) {
			t.Errorf("%q was built %d times from %q, want once from the original source", n, len(b), b)
		}
	}
	if n := h.observed.buildCount(etcd); n != 1 {
		t.Errorf("etcd was built %d times, want once", n)
	}
	// Sources は、ビルドし直したコンポーネントの行だけを、手元の変更を含む状態にする。同じソースを使う
	// ほかのコンポーネントは、まだ変更の前のビルドで動いている。
	for _, n := range names() {
		if n == etcd {
			continue
		}
		if got := h.view(n).Build.Resolved.Dirty; got != (n == kcm) {
			t.Errorf("Sources row %q is dirty = %v, want %v", n, got, n == kcm)
		}
	}
	h.expectAll(ctx, domain.StateRunning)
}

// startSteps は、始めた start の手順（起動と再起動）の数を返す。
func startSteps(events []usecase.ProgressEvent) int {
	n := 0
	for _, e := range events {
		if e.Step == usecase.StepStart && e.Status == usecase.StatusStarted {
			n++
		}
	}
	return n
}

// TestRebuildFailureKeepsProcessAndSettings は、要件の「ビルドが失敗する変更を入れてビルドする」行を確かめる。
// 手元のソースコードにビルドが失敗する変更を入れて kube-controller-manager をビルドし直すと、ビルドのあいだ
// 全体図は「ビルド中」になり、失敗したら「失敗」になる。前のプロセスは止めずに動き続け（再起動しない）、
// 変えた設定値も覚えない。直してから起動し直すと、前に成功したときの設定値で起動する。
// ビルドの失敗は、フェイクの runtime そのものが起こす。
func TestRebuildFailureKeepsProcessAndSettings(t *testing.T) {
	h := newHarness(t, failBuildWhenBroken(kcm))
	ctx := testContext(t)
	spec := domain.SourceSpec{Location: h.workTree, WorkingTree: true}
	if _, err := h.start(ctx, spec); err != nil {
		t.Fatalf("Start: %v", err)
	}
	working := domain.Settings{Flags: map[string]string{"concurrent-deployment-syncs": "10"}}
	if _, err := h.cluster.Rebuild(ctx, kcm, working); err != nil {
		t.Fatalf("Rebuild with %v: %v", working.Flags, err)
	}
	before, err := h.runtime.LoadedSettings(ctx, kcm)
	if err != nil {
		t.Fatalf("LoadedSettings: %v", err)
	}

	path := filepath.Join(h.workTree, filepath.FromSlash(kcmSource))
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the working tree: %v", err)
	}
	broken := strings.Replace(string(original), "func Run() {\n", "func Run() {\n\t"+brokenMarker+"\n", 1)
	if err := os.WriteFile(path, []byte(broken), 0o644); err != nil {
		t.Fatalf("break the working tree: %v", err)
	}

	stopRelay := h.relay(ctx)
	changes := h.subscribe(ctx)
	startsBefore := startSteps(h.progress())
	ignored := domain.Settings{Flags: map[string]string{"concurrent-deployment-syncs": "99"}}
	if _, err := h.cluster.Rebuild(ctx, kcm, ignored); err == nil {
		t.Fatal("Rebuild succeeded although the source does not compile")
	}

	// プロセスは止めず、状態も変えない。
	if got := changes.transitions(); len(got) != 0 {
		t.Errorf("processes changed state after the failed rebuild: %v", got)
	}
	h.expectAll(ctx, domain.StateRunning)
	loaded, err := h.runtime.LoadedSettings(ctx, kcm)
	if err != nil {
		t.Fatalf("LoadedSettings: %v", err)
	}
	if !maps.Equal(loaded.Flags, before.Flags) {
		t.Errorf("loaded flags = %v after the failed rebuild, want %v", loaded.Flags, before.Flags)
	}
	if got := startSteps(h.progress()); got != startsBefore {
		t.Errorf("the failed rebuild ran %d start steps, want none", got-startsBefore)
	}

	// 全体図は、ビルド中、失敗の順に変わる。ページを開き直しても失敗のまま。
	h.waitDisplayed(map[domain.ComponentName]domain.ComponentState{kcm: domain.StateFailed})
	if err := stopRelay(); err != nil {
		t.Fatalf("relay: %v", err)
	}
	var shown []string
	for _, e := range h.componentStates() {
		if e.Component != string(kcm) {
			t.Errorf("%q was delivered while %q was rebuilt: %+v", e.Component, kcm, e)
			continue
		}
		if len(shown) == 0 || shown[len(shown)-1] != e.State {
			shown = append(shown, e.State)
		}
	}
	if want := []string{"building", "failed"}; !slices.Equal(shown, want) {
		t.Errorf("%q was shown as %v, want %v", kcm, shown, want)
	}
	status := h.expectStatus(ctx, map[domain.ComponentName]domain.ComponentState{kcm: domain.StateFailed})
	for _, s := range status {
		if s.Component == string(kcm) && (s.Process != string(domain.StateRunning) || s.BuildError == "") {
			t.Errorf("status of %q = %+v, want a running process and the reason of the failure", kcm, s)
		}
	}
	failed, err := h.runtime.LastBuild(ctx, kcm)
	if err != nil || failed.Phase != domain.BuildFailed {
		t.Errorf("LastBuild = %+v, %v, want a failed build", failed, err)
	}

	// 直して起動し直すと、前に成功したときの設定値（working）で起動し、全体図も起動中に戻る。
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatalf("fix the working tree: %v", err)
	}
	if err := h.cluster.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := h.start(ctx, spec); err != nil {
		t.Fatalf("Start after the fix: %v", err)
	}
	loaded, err = h.runtime.LoadedSettings(ctx, kcm)
	if err != nil {
		t.Fatalf("LoadedSettings: %v", err)
	}
	if !maps.Equal(loaded.Flags, working.Flags) {
		t.Errorf("loaded flags = %v after Start, want the settings of the last successful rebuild %v", loaded.Flags, working.Flags)
	}
	h.expectStatus(ctx, nil)
}

// TestStopResetDataAndStart は、要件の「クラスタを停止し、etcd のデータを初期化してから起動する」行を確かめる。
// 止めるときは依存する側から止め、データはすべて止まってから消し、そのあと空の状態から起動する。
func TestStopResetDataAndStart(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	spec := domain.SourceSpec{Location: upstream, Ref: "master"}
	if _, err := h.start(ctx, spec); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// 動いているあいだは消さない。
	if err := h.cluster.ResetData(ctx); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("ResetData while running: got %v, want ErrNotReady", err)
	}
	for _, n := range names() {
		if got := h.runtime.DataResets(n); got != 0 {
			t.Errorf("data of %q was reset %d times while running", n, got)
		}
	}

	changes := h.subscribe(ctx)
	if err := h.cluster.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	h.expectAll(ctx, domain.StateStopped)
	stoppedAt := map[domain.ComponentName]int{}
	for i, c := range changes.drain() {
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
		if got := h.runtime.DataResets(n); got != 1 {
			t.Errorf("data of %q was reset %d times, want 1", n, got)
		}
	}

	// 同じコミットで起動し直す（取り出し済みのディレクトリに Fetch し直す）。
	if _, err := h.start(ctx, spec); err != nil {
		t.Fatalf("Start after ResetData: %v", err)
	}
	h.expectAll(ctx, domain.StateRunning)
}

// TestTargetsFollowStartRebuildAndStop は、記録の対象（Cluster.Targets）が、起動したプロセスとそのソースの参照先を
// 起動の順に返し、ビルドし直しで新しいプロセスに替わり、止めたら空になることを確かめる。
func TestTargetsFollowStartRebuildAndStop(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if got := h.cluster.Targets(); len(got) != 0 {
		t.Fatalf("Targets before Start = %+v, want none", got)
	}
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	targets := h.cluster.Targets()
	var order []domain.ComponentName
	for i, tg := range targets {
		order = append(order, tg.Process.Component)
		view := h.cluster.Sources()[i]
		if tg.Process.PID <= 0 || view.Component != tg.Process.Component || tg.Source != view.Source.Build.Resolved {
			t.Errorf("target %+v does not match the started process and source %+v", tg, view)
		}
	}
	if want := names(); !slices.Equal(slices.Sorted(slices.Values(order)), slices.Sorted(slices.Values(want))) || len(order) != len(want) {
		t.Fatalf("Targets components = %v, want %v", order, want)
	}

	p, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{})
	if err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	for _, tg := range h.cluster.Targets() {
		if tg.Process.Component == kcm && tg.Process != p {
			t.Errorf("target of %s after Rebuild = %+v, want %+v", kcm, tg.Process, p)
		}
	}

	if err := h.cluster.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := h.cluster.Targets(); len(got) != 0 {
		t.Errorf("Targets after Stop = %+v, want none", got)
	}
}

// TestWatchTargetsNotifiesAfterTargetsChange は、Rebuild で起動し直したとき、通知のたびに Targets を読み直す
// 受信側が、最後には新しいプロセスを見ること（#342）と、ctx が終わるとチャネルが閉じることを確かめる。
// 受信側は Rebuild と並んで動き、通知を受けた直後の Targets だけを記録する（Rebuild の戻りを待ってから読むと、
// 知らせより前に更新したかどうかを確かめられないため）。通知を Targets の更新より前に送ると、最後の通知を受けた
// 時点ではまだ古いプロセスが見え、そのあと通知が来ないので、このテストは落ちる。
func TestWatchTargetsNotifiesAfterTargetsChange(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	watchCtx, cancel := context.WithCancel(ctx)
	changes := h.cluster.WatchTargets(watchCtx)
	before := targetOf(h.cluster.Targets(), kcm)

	seen := make(chan []domain.Process, 1)
	go func() {
		var got []domain.Process
		for range changes {
			got = append(got, targetOf(h.cluster.Targets(), kcm))
		}
		seen <- got
	}()

	p, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{})
	if err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	if p == before {
		t.Fatalf("Rebuild returned the same process %+v", p)
	}
	cancel()
	var got []domain.Process
	select {
	case got = <-seen:
	case <-time.After(10 * time.Second):
		t.Fatal("the channel was not closed after the context ended")
	}
	if len(got) == 0 {
		t.Fatal("no notification after Rebuild")
	}
	if last := got[len(got)-1]; last != p {
		t.Errorf("target of %s at the last notification = %+v, want %+v (all: %+v)", kcm, last, p, got)
	}
}

func targetOf(targets []usecase.Target, name domain.ComponentName) domain.Process {
	for _, tg := range targets {
		if tg.Process.Component == name {
			return tg.Process
		}
	}
	return domain.Process{}
}

// TestStatusTellsWhyTheProcessFailed は、プロセスが自分で終わったとき、理由と終了コードが、配信するイベントと、
// 画面を開き直したときの Status の両方に載り、起動し直すと消えることを確かめる。
func TestStatusTellsWhyTheProcessFailed(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	stopRelay := h.relay(ctx)
	if err := h.runtime.Exit(kcm, 2, "panic: boom"); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	h.waitDisplayed(map[domain.ComponentName]domain.ComponentState{kcm: domain.StateFailed})
	status := h.expectStatus(ctx, map[domain.ComponentName]domain.ComponentState{kcm: domain.StateFailed})
	for name, e := range map[string]usecase.ComponentStateEvent{
		"event":  lastComponentState(h, kcm),
		"status": status[slices.IndexFunc(status, func(s usecase.ComponentStateEvent) bool { return s.Component == string(kcm) })],
	} {
		if f := e.Failure; f == nil || f.ExitCode == nil || *f.ExitCode != 2 || f.Reason == "" {
			t.Errorf("%s: got failure %+v, want exit code 2 and a reason", name, f)
		}
	}

	if _, err := h.runtime.Restart(ctx, kcm); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	for _, s := range h.expectStatus(ctx, nil) {
		if s.Failure != nil {
			t.Errorf("%s: got failure %+v after the restart, want none", s.Component, s.Failure)
		}
	}
	if err := stopRelay(); err != nil {
		t.Fatalf("relay: %v", err)
	}
}

// checkedStop は、止める前に check を呼ぶ port.ProcessSupervisor。
type checkedStop struct {
	port.ProcessSupervisor
	check func(domain.ComponentName)
}

func (s checkedStop) Stop(ctx context.Context, name domain.ComponentName) error {
	s.check(name)
	return s.ProcessSupervisor.Stop(ctx, name)
}

// TestTargetsWhileAnotherVersionStarts は、違うバージョンで起動し直すあいだ、まだ止めていないプロセスを、起動したときのソースと
// 組にして返すことを確かめる。新しいソースと組にすると、そのあいだに始めた記録が、違う行を観測する。
func TestTargetsWhileAnotherVersionStarts(t *testing.T) {
	ctx := testContext(t)
	h := newHarness(t, upstreamDefault())
	parts := newSwitchable(h)
	if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
		t.Fatalf("Start: %v", err)
	}
	old := map[domain.Process]usecase.Target{}
	for _, tg := range h.cluster.Targets() {
		old[tg.Process] = tg
	}
	stops := 0
	broken := h.config
	broken.Processes = checkedStop{ProcessSupervisor: broken.Processes, check: func(name domain.ComponentName) {
		stops++
		for _, tg := range h.cluster.Targets() {
			if tg != old[tg.Process] {
				t.Errorf("target while %s stops = %+v, want the source it was launched from %+v", name, tg, old[tg.Process])
			}
		}
	}}
	parts.use(broken)
	if _, err := h.start(ctx, tag("v1.36.0")); err != nil {
		t.Fatalf("Start of another version: %v", err)
	}
	if stops != len(names()) {
		t.Errorf("stopped %d components, want %d", stops, len(names()))
	}
}
