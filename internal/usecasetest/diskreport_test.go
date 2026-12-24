package usecasetest_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	diskfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/diskinventory/fake"
	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 一覧だけを返す、スナップショットの目録。
type (
	diskSnapshots struct {
		port.SnapshotStore
		list []domain.Snapshot
	}
	diskCaptures struct {
		port.CaptureStore
		list []domain.Capture
		err  error
	}
)

func (s diskSnapshots) List(context.Context) ([]domain.Snapshot, error) { return s.list, nil }
func (c diskCaptures) List(context.Context) ([]domain.Capture, error)   { return c.list, c.err }

func diskSource(source domain.SourceName, commit string, bytes int64, used time.Time, tags ...string) domain.DiskEntry {
	return domain.DiskEntry{Kind: domain.DiskSource, Source: source, Commit: commit, Tags: tags, Bytes: bytes, UsedAt: used}
}

func diskCache(source domain.SourceName, commit string, bytes int64) domain.DiskEntry {
	return domain.DiskEntry{Kind: domain.DiskBuildCache, Source: source, Commit: commit, Bytes: bytes}
}

func usingSource(component domain.ComponentName, source domain.SourceName, resolved domain.ResolvedSource) usecase.ComponentSource {
	return usecase.ComponentSource{Component: component, Source: domain.PreparedSource{Name: source, Build: domain.BuildSource{Resolved: resolved}}}
}

// diskTrace は、start に sources のコミットで記録したトレースを作る。
func diskTrace(t *testing.T, traces port.TraceStore, start time.Time, commit string, commits map[domain.ComponentName]string) domain.TraceID {
	t.Helper()
	h := domain.TraceHeader{Source: domain.ResolvedSource{Commit: commit}, StartedAt: start, Sources: map[domain.ComponentName]domain.ResolvedSource{}}
	for name, c := range commits {
		h.Sources[name] = domain.ResolvedSource{Commit: c}
	}
	id, err := traces.Create(t.Context(), h)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func newDiskGoals(t *testing.T, goals ...domain.Goal) (*usecase.Goals, []domain.GoalID) {
	t.Helper()
	store := goalstorefake.New()
	created := make([]domain.GoalID, 0, len(goals))
	for _, g := range goals {
		id, err := store.Create(t.Context(), g)
		if err != nil {
			t.Fatal(err)
		}
		created = append(created, id)
	}
	uc, err := usecase.NewGoals(usecase.GoalsConfig{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	return uc, created
}

func newDiskReports(t *testing.T, cfg usecase.DiskReportsConfig) *usecase.DiskReports {
	t.Helper()
	if cfg.Cluster == nil {
		cfg.Cluster = &diskCluster{}
	}
	if cfg.Traces == nil {
		cfg.Traces = tracestorefake.New()
	}
	if cfg.Goals == nil {
		cfg.Goals, _ = newDiskGoals(t)
	}
	uc, err := usecase.NewDiskReports(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return uc
}

// バージョンごとに、大きさ、最後に使った時刻、使っているコンポーネントとゴールをまとめ、最後に使った新しい順に並べる。
func TestDiskReport(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 12, n, 0, 0, 0, 0, time.UTC) }
	traces := tracestorefake.New()
	oldTrace := diskTrace(t, traces, day(9), "k-old", map[domain.ComponentName]string{"kube-scheduler": "k-old", "etcd": "e-old"})
	diskTrace(t, traces, day(2), "k-old", nil)
	goals, created := newDiskGoals(t,
		domain.Goal{Title: "リーダー選出", Traces: []domain.TraceID{oldTrace}, ClosedAt: day(10)},
		domain.Goal{Title: "トレースなし"},
	)
	repository := domain.DiskEntry{Kind: domain.DiskRepository, Name: "github.com-etcd-io-etcd", Bytes: 1000}
	now := day(20)
	uc := newDiskReports(t, usecase.DiskReportsConfig{
		Inventory: diskfake.New(domain.DiskSpace{Total: 9000, Free: 4000},
			diskSource("etcd", "e-old", 5, day(1)),
			diskSource("kubernetes", "k-new", 40, day(12), "v1.36.0"), diskCache("kubernetes", "k-new", 60),
			diskSource("kubernetes", "k-old", 30, day(1), "v1.20.0"), diskCache("kubernetes", "k-old", 50),
			diskSource("kubernetes", "k-tree", 7, day(3)),
			repository,
		),
		Cluster: &diskCluster{selectedSources: selectedSources{
			built: []usecase.ComponentSource{
				usingSource("kube-scheduler", "kubernetes", domain.ResolvedSource{Commit: "k-new"}),
				usingSource("kube-apiserver", "kubernetes", domain.ResolvedSource{Commit: "k-new"}),
				// 作業ツリーのビルドは、同じコミットの取り出したソースを使わない。
				usingSource("kubelet", "kubernetes", domain.ResolvedSource{Commit: "k-tree", WorkTree: "/src"}),
			},
			// 選んだだけで、まだビルドに成功していないソースも、使っているものに入る。
			selected: []usecase.ComponentSource{
				usingSource("kube-scheduler", "kubernetes", domain.ResolvedSource{Commit: "k-new"}),
				usingSource("etcd", "etcd", domain.ResolvedSource{Commit: "e-old"}),
			},
		}},
		Traces:    traces,
		Goals:     goals,
		Snapshots: diskSnapshots{list: []domain.Snapshot{{Dumps: []domain.ComponentDump{{DiskUsage: 3, Size: 900}, {DiskUsage: 4}}}}},
		Captures:  diskCaptures{list: []domain.Capture{{DiskUsage: 2, Binary: "1:1", BinaryDiskUsage: 1}, {DiskUsage: 2, Binary: "1:1", BinaryDiskUsage: 1}}},
		Now:       func() time.Time { return now },
	})
	got, err := uc.Report(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	goal := []usecase.DiskGoal{{ID: created[0], Title: "リーダー選出"}}
	want := usecase.DiskReport{
		Space: domain.DiskSpace{Total: 9000, Free: 4000},
		Versions: []usecase.DiskVersion{
			{Source: "kubernetes", Commit: "k-new", Tags: []string{"v1.36.0"}, SourceBytes: 40, CacheBytes: 60, UsedAt: day(12),
				Components: []domain.ComponentName{"kube-apiserver", "kube-scheduler"}, Keep: usecase.KeepInUse},
			{Source: "etcd", Commit: "e-old", SourceBytes: 5, UsedAt: day(9), Components: []domain.ComponentName{"etcd"}, Goals: goal, Keep: usecase.KeepInUse},
			{Source: "kubernetes", Commit: "k-old", Tags: []string{"v1.20.0"}, SourceBytes: 30, CacheBytes: 50, UsedAt: day(9), Goals: goal, Keep: usecase.KeepGoalSource},
			{Source: "kubernetes", Commit: "k-tree", SourceBytes: 7, UsedAt: day(3)},
		},
		Others:          []domain.DiskEntry{repository, {Kind: domain.DiskSnapshots, Bytes: 12}},
		ComponentsKnown: true,
		MeasuredAt:      now,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Report() =\n%+v\nwant\n%+v", got, want)
	}
	if used := got.Used(); used != 5+100+80+7+1000+12 {
		t.Errorf("Used() = %d", used)
	}
}

// 見込みは、ビルドしたバージョンのうち一番大きいものにする。それが参考値より小さいとき（ビルドの途中など）と、まだ一覧を
// 作っていないときは参考値にする。空きは呼ぶたびに調べる。
func TestDiskBuildSpace(t *testing.T) {
	inventory := diskfake.New(domain.DiskSpace{Total: 900, Free: 119},
		diskSource("etcd", "e1", 5, time.Time{}), diskCache("etcd", "e1", 1),
		diskSource("kubernetes", "k1", 20, time.Time{}), diskCache("kubernetes", "k1", 50),
		diskSource("kubernetes", "k2", 30, time.Time{}), diskCache("kubernetes", "k2", 60),
		diskSource("kubernetes", "k3", 800, time.Time{}),
	)
	uc := newDiskReports(t, usecase.DiskReportsConfig{Inventory: inventory, References: map[domain.SourceName]int64{"kubernetes": 70, "etcd": 10}})
	check := func(short bool, want ...usecase.DiskEstimate) {
		t.Helper()
		got, err := uc.BuildSpace(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Estimates, want) || got.Short() != short {
			t.Errorf("BuildSpace() = %+v (short %t), want %+v (short %t)", got, got.Short(), want, short)
		}
	}
	check(false, usecase.DiskEstimate{Source: "etcd", Bytes: 10}, usecase.DiskEstimate{Source: "kubernetes", Bytes: 70})
	if _, err := uc.Report(t.Context()); err != nil {
		t.Fatal(err)
	}
	measured := []usecase.DiskEstimate{{Source: "etcd", Bytes: 10}, {Source: "kubernetes", Bytes: 90, Measured: true}}
	check(false, measured...)
	inventory.SetSpace(domain.DiskSpace{Total: 900, Free: 99})
	check(true, measured...)
	inventory.SetSpace(domain.DiskSpace{Total: 900, Free: 100})
	check(false, measured...)
}

// コンポーネントのコンテナに聞けなくても、ほかの大きさは出し、スナップショットを数えられなかった理由を残す。使っている
// コンポーネントは、分からないことにする。
func TestDiskReportWithoutSnapshots(t *testing.T) {
	uc := newDiskReports(t, usecase.DiskReportsConfig{
		Inventory: diskfake.New(domain.DiskSpace{}, diskSource("etcd", "e1", 5, time.Time{})),
		Captures:  diskCaptures{err: domain.ErrAgentUnreachable},
		Cluster:   &diskCluster{runningErr: domain.ErrAgentUnreachable},
	})
	r, err := uc.Report(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(r.SnapshotsErr, domain.ErrAgentUnreachable) || len(r.Others) != 0 || len(r.Versions) != 1 {
		t.Errorf("Report() = %+v, want the version, no snapshots and the reason", r)
	}
	if r.ComponentsKnown {
		t.Error("the components are known without an answer from the containers")
	}
}

type failingInventory struct {
	port.DiskInventory
	err error
}

func (f failingInventory) Entries(context.Context) ([]domain.DiskEntry, error) { return nil, f.err }
func (f failingInventory) Space(context.Context) (domain.DiskSpace, error) {
	return domain.DiskSpace{}, f.err
}

func TestDiskReportsErrors(t *testing.T) {
	if _, err := usecase.NewDiskReports(usecase.DiskReportsConfig{}); err == nil {
		t.Error("NewDiskReports with no input must fail")
	}
	broken := errors.New("broken disk")
	uc := newDiskReports(t, usecase.DiskReportsConfig{Inventory: failingInventory{err: broken}})
	if _, err := uc.Report(t.Context()); !errors.Is(err, broken) {
		t.Errorf("Report() error = %v, want %v", err, broken)
	}
	if _, err := uc.BuildSpace(t.Context()); !errors.Is(err, broken) {
		t.Errorf("BuildSpace() error = %v, want %v", err, broken)
	}
}
