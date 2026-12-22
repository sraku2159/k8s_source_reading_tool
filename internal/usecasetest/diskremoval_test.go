package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	diskfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/diskinventory/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// diskCluster は、使っているソースを決められるクラスタ。unknown なら、ソースの分からないコンポーネントが動いている。busy なら
// 操作の途中。
type diskCluster struct {
	selectedSources
	running    []usecase.ComponentSource
	unknown    bool
	runningErr error
	busy       bool
	// before は、WhileIdle で fn を動かす直前に呼ぶ。一覧を出したあとに変わったことを表す。
	before func()
}

func (c *diskCluster) RunningSources(context.Context) ([]usecase.ComponentSource, bool, error) {
	return c.running, !c.unknown, c.runningErr
}

func (c *diskCluster) WhileIdle(fn func() error) error {
	if c.busy {
		return domain.ErrConflict
	}
	if c.before != nil {
		c.before()
	}
	return fn()
}

// removedInventory は、消したものを、消した順に覚える。failAt 番目（1から）の Remove は失敗する。
type removedInventory struct {
	port.DiskInventory
	removed []usecase.DiskRemoval
	failAt  int
}

var errDisk = errors.New("broken disk")

func (i *removedInventory) Remove(ctx context.Context, kind domain.DiskKind, source domain.SourceName, commit string) error {
	if len(i.removed)+1 == i.failAt {
		return errDisk
	}
	if err := i.DiskInventory.Remove(ctx, kind, source, commit); err != nil {
		return err
	}
	i.removed = append(i.removed, usecase.DiskRemoval{Kind: kind, Source: source, Commit: commit})
	return nil
}

func cacheOf(source domain.SourceName, commit string) usecase.DiskRemoval {
	return usecase.DiskRemoval{Kind: domain.DiskBuildCache, Source: source, Commit: commit}
}

func sourceOf(source domain.SourceName, commit string) usecase.DiskRemoval {
	return usecase.DiskRemoval{Kind: domain.DiskSource, Source: source, Commit: commit}
}

// newRemovalFixture は、使っている k-used、閉じたゴールに結んだトレースのある k-goal、使っていない k-old と e-old を持つ
// 一覧を作る。
func newRemovalFixture(t *testing.T, cluster *diskCluster) (*usecase.DiskReports, *removedInventory) {
	t.Helper()
	var entries []domain.DiskEntry
	for _, v := range [][2]string{{"kubernetes", "k-used"}, {"kubernetes", "k-goal"}, {"kubernetes", "k-old"}, {"etcd", "e-old"}} {
		entries = append(entries, diskSource(domain.SourceName(v[0]), v[1], 10, time.Time{}), diskCache(domain.SourceName(v[0]), v[1], 20))
	}
	inventory := &removedInventory{DiskInventory: diskfake.New(domain.DiskSpace{}, entries...)}
	traces := tracestorefake.New()
	linked := diskTrace(t, traces, time.Now(), "k-goal", nil)
	diskTrace(t, traces, time.Now(), "k-old", nil)
	goals, _ := newDiskGoals(t, domain.Goal{Title: "閉じたゴール", Traces: []domain.TraceID{linked}, ClosedAt: time.Now()})
	return newDiskReports(t, usecase.DiskReportsConfig{Inventory: inventory, Cluster: cluster, Traces: traces, Goals: goals}), inventory
}

func usingKubernetes() *diskCluster {
	return &diskCluster{selectedSources: selectedSources{
		built: []usecase.ComponentSource{usingSource("kube-scheduler", "kubernetes", domain.ResolvedSource{Commit: "k-used"})},
	}}
}

// 使っていないバージョンは消せる。ゴールに結んだトレースのあるバージョンは、ビルドのキャッシュだけ消せる。順番は、
// 渡した順によらず、ビルドのキャッシュが先。
func TestDiskRemove(t *testing.T) {
	uc, inventory := newRemovalFixture(t, usingKubernetes())
	if err := uc.Remove(t.Context(), []usecase.DiskRemoval{sourceOf("kubernetes", "k-old"), cacheOf("kubernetes", "k-goal"), cacheOf("etcd", "e-old")}); err != nil {
		t.Fatal(err)
	}
	want := []usecase.DiskRemoval{cacheOf("kubernetes", "k-goal"), cacheOf("etcd", "e-old"), sourceOf("kubernetes", "k-old")}
	if !slices.Equal(inventory.removed, want) {
		t.Errorf("removed %v, want %v", inventory.removed, want)
	}
	r, err := uc.Report(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	keeps := map[string]usecase.DiskKeep{}
	for _, v := range r.Versions {
		keeps[v.Commit] = v.Keep
	}
	if len(keeps) != 3 || keeps["k-used"] != usecase.KeepInUse || keeps["k-goal"] != usecase.KeepGoalSource || keeps["e-old"] != "" {
		t.Errorf("versions left = %v", keeps)
	}
}

// 消してはいけないものが1つでも入っていれば、一緒に選んだ消してよいものも含めて、何も消さない。
func TestDiskRemoveKeeps(t *testing.T) {
	startsUsing := &diskCluster{}
	startsUsing.before = func() {
		startsUsing.selected = []usecase.ComponentSource{usingSource("etcd", "etcd", domain.ResolvedSource{Commit: "e-old"})}
	}
	for name, c := range map[string]struct {
		cluster *diskCluster
		removal usecase.DiskRemoval
		want    error
	}{
		"the cache of a version in use":               {usingKubernetes(), cacheOf("kubernetes", "k-used"), domain.ErrNotReady},
		"the source of a version in use":              {usingKubernetes(), sourceOf("kubernetes", "k-used"), domain.ErrNotReady},
		"the source of a goal":                        {usingKubernetes(), sourceOf("kubernetes", "k-goal"), domain.ErrNotReady},
		"used after the list was shown":               {startsUsing, cacheOf("etcd", "e-old"), domain.ErrNotReady},
		"running, but the version is unknown":         {&diskCluster{unknown: true, selectedSources: usingKubernetes().selectedSources}, cacheOf("etcd", "e-old"), domain.ErrNotReady},
		"cannot tell whether anything is running":     {&diskCluster{runningErr: domain.ErrAgentUnreachable}, cacheOf("etcd", "e-old"), domain.ErrNotReady},
		"still running from an older version":         {&diskCluster{running: []usecase.ComponentSource{usingSource("etcd", "etcd", domain.ResolvedSource{Commit: "e-old"})}}, cacheOf("etcd", "e-old"), domain.ErrNotReady},
		"during another operation":                    {&diskCluster{busy: true}, cacheOf("etcd", "e-old"), domain.ErrConflict},
		"something that is not a version of a source": {&diskCluster{}, usecase.DiskRemoval{Kind: domain.DiskRepository, Source: "etcd", Commit: "e-old"}, domain.ErrInvalidArgument},
	} {
		t.Run(name, func(t *testing.T) {
			uc, inventory := newRemovalFixture(t, c.cluster)
			if err := uc.Remove(t.Context(), []usecase.DiskRemoval{cacheOf("kubernetes", "k-old"), c.removal}); !errors.Is(err, c.want) {
				t.Errorf("Remove() = %v, want %v", err, c.want)
			}
			if len(inventory.removed) > 0 {
				t.Errorf("removed %v, want nothing", inventory.removed)
			}
		})
	}
}

// クラスタをまだ起動しておらず、止まっていないコンポーネントもなければ消せる。
func TestDiskRemoveBeforeTheFirstStart(t *testing.T) {
	uc, inventory := newRemovalFixture(t, &diskCluster{})
	if err := uc.Remove(t.Context(), []usecase.DiskRemoval{sourceOf("etcd", "e-old")}); err != nil || len(inventory.removed) != 1 {
		t.Errorf("Remove() = %v, removed %v; want the version to be removed", err, inventory.removed)
	}
	if err := uc.Remove(t.Context(), nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Remove(nothing) = %v, want %v", err, domain.ErrInvalidArgument)
	}
	if err := uc.Remove(t.Context(), []usecase.DiskRemoval{sourceOf("etcd", "e-old")}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Remove(twice) = %v, want %v", err, domain.ErrNotFound)
	}
}

func TestDiskRemoveStopsAtTheFirstFailure(t *testing.T) {
	uc, inventory := newRemovalFixture(t, &diskCluster{})
	inventory.failAt = 2
	err := uc.Remove(t.Context(), []usecase.DiskRemoval{cacheOf("kubernetes", "k-old"), cacheOf("etcd", "e-old"), sourceOf("etcd", "e-old")})
	if !errors.Is(err, errDisk) || len(inventory.removed) != 1 {
		t.Errorf("Remove() = %v after removing %v, want %v after the first one", err, inventory.removed, errDisk)
	}
}

// 本物の Cluster で、動いているプロセスのソースと、操作の途中かが分かる。
func TestClusterRunningSources(t *testing.T) {
	ctx := testContext(t)
	var h *harness
	var during error
	h = newHarness(t, withBeforeRun(func(context.Context, usecase.Launch) {
		during = h.cluster.WhileIdle(func() error { t.Error("called during Start"); return nil })
	}))
	expect := func(what string, wantCount int) {
		t.Helper()
		got, known, err := h.cluster.RunningSources(ctx)
		if err != nil || !known || len(got) != wantCount {
			t.Errorf("%s: RunningSources() = %d sources, known %t, %v; want %d, all known", what, len(got), known, err, wantCount)
		}
	}
	expect("before the start", 0)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(during, domain.ErrConflict) {
		t.Errorf("WhileIdle during Start = %v, want %v", during, domain.ErrConflict)
	}
	expect("running", len(names()))
	if err := h.cluster.WhileIdle(func() error { return errDisk }); !errors.Is(err, errDisk) {
		t.Errorf("WhileIdle() = %v, want the error of the function", err)
	}
	if err := h.cluster.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	expect("stopped", 0)
}

// 前のバージョンのプロセスが動いているあいだは、新しいバージョンの起動に失敗したあとも、前のバージョンを消さない。Sources と
// SelectedSources は新しいバージョンだけを返すことがあるので、動いているプロセスのソースで確かめる。
func TestDiskRemoveKeepsWhatStillRunsAfterAFailedStart(t *testing.T) {
	for name, c := range map[string]struct {
		opts   []option
		before func(h *harness)
	}{
		"a build fails after the backend restarted": {[]option{failBuildOf("kube-scheduler", commit137)}, func(h *harness) { h.restartBackend() }},
		"the old processes cannot be stopped": {nil, func(h *harness) {
			h.config.Processes = &switchedStop{ProcessSupervisor: h.config.Processes, broken: true}
			h.restartBackend()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := testContext(t)
			h := newHarness(t, c.opts...)
			tag := func(ref string) domain.SourceSpec { return domain.SourceSpec{Location: upstream, Ref: ref} }
			remove := func(commit string) error {
				uc := newDiskReports(t, usecase.DiskReportsConfig{Cluster: h.cluster, Inventory: diskfake.New(domain.DiskSpace{},
					diskSource("kubernetes", commit, 1, time.Time{}), diskCache("kubernetes", commit, 1))})
				return uc.Remove(ctx, []usecase.DiskRemoval{cacheOf("kubernetes", commit)})
			}
			if _, err := h.start(ctx, tag("v1.36.0")); err != nil {
				t.Fatal(err)
			}
			c.before(h)
			if err := remove(commit136); !errors.Is(err, domain.ErrNotReady) {
				t.Errorf("Remove() after the backend restarted = %v, want %v", err, domain.ErrNotReady)
			}
			if _, err := h.start(ctx, tag("v1.37.0")); err == nil {
				t.Fatal("the start must fail")
			}
			if err := remove(commit136); !errors.Is(err, domain.ErrNotReady) {
				t.Errorf("Remove() after the failed start = %v, want %v", err, domain.ErrNotReady)
			}
		})
	}
}

// 止められなかったプロセスのソースは、新しいバージョンの起動に失敗したあとも分かる。
func TestClusterRunningSourcesAfterAFailedStop(t *testing.T) {
	ctx := testContext(t)
	h := newHarness(t)
	broken := &switchedStop{ProcessSupervisor: h.config.Processes}
	h.config.Processes = broken
	h.restartBackend()
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err != nil {
		t.Fatal(err)
	}
	broken.broken = true
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}); !errors.Is(err, errDisk) {
		t.Fatalf("Start() = %v, want %v", err, errDisk)
	}
	sources, known, err := h.cluster.RunningSources(ctx)
	if err != nil || !known || len(sources) != len(names()) {
		t.Fatalf("RunningSources() = %d sources, known %t, %v; want all the components", len(sources), known, err)
	}
	for _, s := range sources {
		if s.Source.Name == "kubernetes" && s.Source.Build.Resolved.Commit != commit136 {
			t.Errorf("%s runs from %s, want %s", s.Component, s.Source.Build.Resolved.Commit, commit136)
		}
	}
}

// switchedStop は、broken のあいだ、プロセスを止められない。
type switchedStop struct {
	port.ProcessSupervisor
	broken bool
}

func (s *switchedStop) Stop(ctx context.Context, name domain.ComponentName) error {
	if s.broken {
		return errDisk
	}
	return s.ProcessSupervisor.Stop(ctx, name)
}
