package usecasetest_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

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
	if err := stopRelay(); err != nil {
		t.Fatalf("relay: %v", err)
	}
	last := map[string]string{}
	for _, e := range h.componentStates() {
		if e.Time.IsZero() {
			t.Errorf("component state event %+v has no time", e)
		}
		last[e.Component] = e.State
	}
	for _, n := range names() {
		if last[string(n)] != string(domain.StateRunning) {
			t.Errorf("last state of %q delivered to the UI = %q, want running", n, last[string(n)])
		}
	}
}

// TestStartBuildsFromResolvedCommit は、要件の「設定で参照先を別のリポジトリ、ブランチ、タグ、コミットに
// 変えて起動する」行を確かめる。SourceRepository が解決したコミットのファイルを取り出し、そこからすべてを
// ビルドして起動する。
func TestStartBuildsFromResolvedCommit(t *testing.T) {
	cases := []struct {
		name    string
		spec    domain.SourceSpec
		commit  string
		version string
	}{
		{"tag", domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}, commit136, "v1.36.0"},
		{"branch", domain.SourceSpec{Location: upstream, Ref: "release-1.37"}, commit137, "v1.37.0"},
		{"commit", domain.SourceSpec{Location: upstream, Ref: commit136}, commit136, "v1.36.0"},
		{"another repository", domain.SourceSpec{Location: fork, Ref: "my-branch"}, commitFork, "v1.37.0-fork"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			ctx := testContext(t)
			src, err := h.cluster.Start(ctx, c.spec)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			if src.Resolved.Commit != c.commit || src.Resolved.Spec != c.spec {
				t.Errorf("Start returned %+v, want commit %q of %+v", src.Resolved, c.commit, c.spec)
			}
			h.expectAll(ctx, domain.StateRunning)
			h.expectBuiltFrom(c.commit)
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

// TestStartWithAnotherRefRebuildsRunningCluster は、動いているクラスタの参照先を変えて起動し直すと、
// すべてのコンポーネントが新しいコミットからビルドし直されて動くことを確かめる。
func TestStartWithAnotherRefRebuildsRunningCluster(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err != nil {
		t.Fatalf("Start v1.36.0: %v", err)
	}
	h.expectBuiltFrom(commit136)
	if _, err := h.cluster.Start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}); err != nil {
		t.Fatalf("Start v1.37.0: %v", err)
	}
	h.expectAll(ctx, domain.StateRunning)
	h.expectBuiltFrom(commit137)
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
	h.expectBuiltFrom(commit136)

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

// TestStartStartsNothingWhenBuildFails は、ビルドに失敗したら、どのコンポーネントも起動しないことを確かめる。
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
// ビルドボタンを押す」行を確かめる。kube-controller-manager だけがビルドし直されて再起動し、
// ほかのコンポーネントは状態を変えずに動き続け、起動時に読み込んだ値が変更後の値になる。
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

	var kcmStates []domain.ComponentState
	for _, c := range drain(changes) {
		if c.Component != kcm {
			t.Errorf("%q changed state while %q was rebuilt: %+v", c.Component, kcm, c)
			continue
		}
		kcmStates = append(kcmStates, c.State)
	}
	if len(kcmStates) == 0 || kcmStates[0] != domain.StateBuilding || kcmStates[len(kcmStates)-1] != domain.StateRunning {
		t.Errorf("%q went through %v, want building first and running last", kcm, kcmStates)
	}
	h.expectAll(ctx, domain.StateRunning)
	h.expectBuiltFrom(commit137)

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

	if _, err := h.cluster.Start(ctx, spec); err != nil {
		t.Fatalf("Start after ResetData: %v", err)
	}
	h.expectAll(ctx, domain.StateRunning)
}

// TestUpWithFakeEnvironment は、要件の「実行環境を偽の実装に差し替えて、テストを動かす」行を確かめる。
// 偽の実行環境にマシンを作り、定義のツールを入れ、参照先を取り出してから、クラスタを起動する。
func TestUpWithFakeEnvironment(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	def := provisionDefinition()

	src, err := h.cluster.Up(ctx, def)
	if err != nil {
		t.Fatalf("Up: %v", err)
	}
	if st, err := h.env.Status(ctx); err != nil || st != domain.EnvironmentRunning {
		t.Errorf("environment status = %q, %v, want running", st, err)
	}
	var got [][]string
	for _, c := range h.env.Commands() {
		got = append(got, c.Args)
	}
	var want [][]string
	for _, tool := range def.Tools {
		want = append(want, tool.InstallCommand().Args)
	}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("commands run in the environment = %q, want %q", got, want)
	}
	if src.Resolved.Commit != commit136 {
		t.Errorf("Up built commit %q, want %q", src.Resolved.Commit, commit136)
	}
	h.expectAll(ctx, domain.StateRunning)
	h.expectBuiltFrom(commit136)

	// 手順の進み具合が、マシンの作成、ツールの導入、参照先の解決と取得、ビルド、起動の順に UI に届く。
	order := []usecase.Step{
		usecase.StepCreateMachine, usecase.StepInstallTool, usecase.StepResolveSource,
		usecase.StepFetchSource, usecase.StepBuild, usecase.StepStart,
	}
	var steps []usecase.Step
	for _, p := range h.progress() {
		if p.Status == usecase.StatusFailed {
			t.Errorf("unexpected failure: %+v", p)
		}
		if p.Status == usecase.StatusSucceeded && (len(steps) == 0 || steps[len(steps)-1] != p.Step) {
			steps = append(steps, p.Step)
		}
	}
	if !slices.Equal(steps, order) {
		t.Errorf("succeeded steps = %v, want %v", steps, order)
	}
}

// TestUpStopsWhenToolInstallFails は、ツールの導入に失敗したら、そこで止めて失敗を UI に届け、
// ビルドも起動もしないことを確かめる。
func TestUpStopsWhenToolInstallFails(t *testing.T) {
	h := newHarness(t, failTool("aqua:etcd-io/etcd"))
	ctx := testContext(t)
	def := provisionDefinition()

	if _, err := h.cluster.Up(ctx, def); err == nil {
		t.Fatal("Up succeeded although installing etcd failed")
	}
	if n := len(h.env.Commands()); n != 2 {
		t.Errorf("%d commands ran, want 2 (stop at the failed tool)", n)
	}
	for _, n := range names() {
		if _, built := h.supervisor.BuiltFrom(n); built {
			t.Errorf("%q was built although provisioning failed", n)
		}
	}
	var failed *usecase.ProgressEvent
	for _, p := range h.progress() {
		if p.Step == usecase.StepResolveSource {
			t.Errorf("source was resolved although provisioning failed: %+v", p)
		}
		if p.Status == usecase.StatusFailed {
			failed = &p
		}
	}
	if failed == nil || failed.Step != usecase.StepInstallTool || failed.Target != "aqua:etcd-io/etcd@v3.6.5" || failed.Error == "" {
		t.Errorf("failed progress = %+v, want a failed install-tool of etcd with the error", failed)
	}
}

func provisionDefinition() domain.ProvisionDefinition {
	return domain.ProvisionDefinition{
		Machine: domain.MachineSpec{Name: "kaidoku", Distro: "ubuntu", CPUs: 4, MemoryMiB: 8192},
		Tools: []domain.Tool{
			{Name: "go", Version: "1.25.3"},
			{Name: "aqua:etcd-io/etcd", Version: "v3.6.5"},
			{Name: "go:github.com/go-delve/delve/cmd/dlv", Version: "1.25.2"},
		},
		Source: domain.SourceSpec{Location: upstream, Ref: "v1.36.0"},
	}
}
