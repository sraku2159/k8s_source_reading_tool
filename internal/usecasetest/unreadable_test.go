package usecasetest_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	capturesfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	diskfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/diskinventory/fake"
	goalstorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/file"
	identifierbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/builtin"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	tracestorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// diskStores は、本物のファイルに置くゴールとトレースの保存先。ファイルを直接壊して、読めないものがあるときの動きを確かめる。
type diskStores struct {
	goalRoot, traceRoot string
	goals               *usecase.Goals
	traces              port.TraceStore
}

func newDiskStores(t *testing.T) diskStores {
	t.Helper()
	root := t.TempDir()
	s := diskStores{goalRoot: filepath.Join(root, "goals"), traceRoot: filepath.Join(root, "traces")}
	store, err := goalstorefile.New(s.goalRoot)
	if err != nil {
		t.Fatal(err)
	}
	if s.goals, err = usecase.NewGoals(usecase.GoalsConfig{Store: store}); err != nil {
		t.Fatal(err)
	}
	if s.traces, err = tracestorefile.New(s.traceRoot); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s diskStores) goalFile(id domain.GoalID) string {
	return filepath.Join(s.goalRoot, string(id), "goal.json")
}

func (s diskStores) traceFile(id domain.TraceID, name string) string {
	return filepath.Join(s.traceRoot, string(id), name)
}

// truncate は、ファイルの後ろ半分をなくし、元の中身に戻す関数を返す。
func truncate(t *testing.T, path string) (restore func()) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write := func(b []byte) {
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(data[:len(data)/2])
	return func() { write(data) }
}

// linkedGoal は、トレース id を結んだゴールを作る。
func linkedGoal(t *testing.T, goals *usecase.Goals, id domain.TraceID) domain.GoalID {
	t.Helper()
	g := createGoal(t, goals, "Pod ができるまで")
	if err := goals.AddTrace(t.Context(), g, id); err != nil {
		t.Fatal(err)
	}
	return g
}

func unreadableIDs(items []domain.Unreadable) []string {
	var out []string
	for _, u := range items {
		out = append(out, string(u.Kind)+" "+u.ID)
	}
	return out
}

// 読めないゴールかトレースがあるあいだは、上限に足りなくてもスナップショットを消さず、読めないものを見積もりと一緒に返す。元に戻すと、
// 今までどおり、ゴールに結んでいないものだけを消す。
func TestCaptureSpaceKeepsEverythingWhileSomethingIsUnreadable(t *testing.T) {
	req := usecase.CaptureSpaceRequest{Processes: []domain.Process{spaceProc}}
	for _, tt := range []struct {
		name   string
		damage func(s diskStores, goal domain.GoalID, linked, other domain.TraceID) (path, unreadable string)
	}{
		{"a goal", func(s diskStores, g domain.GoalID, _, _ domain.TraceID) (string, string) {
			return s.goalFile(g), "goal " + string(g)
		}},
		{"the header of a trace linked to a goal", func(s diskStores, _ domain.GoalID, linked, _ domain.TraceID) (string, string) {
			return s.traceFile(linked, "meta.json"), "trace " + string(linked)
		}},
		{"the result of a trace linked to a goal", func(s diskStores, _ domain.GoalID, linked, _ domain.TraceID) (string, string) {
			return s.traceFile(linked, "result.json"), "trace " + string(linked)
		}},
		{"a trace without a goal", func(s diskStores, _ domain.GoalID, _, other domain.TraceID) (string, string) {
			return s.traceFile(other, "meta.json"), "trace " + string(other)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newDiskStores(t)
			linked := spaceTrace(t, s.traces, 0, "linked")
			other := spaceTrace(t, s.traces, 1, "other")
			goal := linkedGoal(t, s.goals, linked)
			captures := &spaceCaptures{captures: []domain.Capture{spaceCapture("linked", 0), spaceCapture("other", 1)}}
			space := newCaptureSpace(t, captures, s.traces, s.goals, 30*spaceMiB) // 使っている 60MiB、空き −30MiB
			path, unreadable := tt.damage(s, goal, linked, other)
			restore := truncate(t, path)

			res, err := space.Evict(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if len(captures.deleted) != 0 || len(res.Deleted) != 0 || len(res.Estimate.Evict()) != 0 || !res.Estimate.Short() {
				t.Errorf("deleted %v, planned %v, short %v, want nothing deleted though the space is short", captures.deleted, capIDs(res.Estimate.Evict()), res.Estimate.Short())
			}
			if got := unreadableIDs(res.Estimate.Unreadable); !slices.Equal(got, []string{unreadable}) {
				t.Errorf("Unreadable = %v, want [%s]", got, unreadable)
			}

			restore()
			if res, err = space.Evict(t.Context(), req); err != nil {
				t.Fatal(err)
			}
			if want := []domain.CaptureID{"other"}; !slices.Equal(captures.deleted, want) || len(res.Estimate.Unreadable) != 0 {
				t.Errorf("after the repair: deleted %v, unreadable %v, want %v and none", captures.deleted, unreadableIDs(res.Estimate.Unreadable), want)
			}
		})
	}
}

// 読めないゴールかトレースがあるあいだは、古いバージョンのトレースを1本も消さず、いつ消えるかは「決められない」と返す。ゴールに結んだ
// ことが分かるトレースは、消えないと返す。元に戻すと、今までどおり消す。
func TestPruneStopsWhileSomethingIsUnreadable(t *testing.T) {
	for _, tt := range []struct {
		name   string
		damage func(s diskStores, broken domain.GoalID, newest domain.TraceID) string
	}{
		{"a goal", func(s diskStores, g domain.GoalID, _ domain.TraceID) string { return s.goalFile(g) }},
		// v1 で最後に記録したトレース。数えないと、v1 をまだ使っているのに、2日目に使われなくなったことになる。
		{"the newest trace", func(s diskStores, _ domain.GoalID, id domain.TraceID) string { return s.traceFile(id, "meta.json") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			s := newDiskStores(t)
			kept := versionedTrace(t, s.traces, 0, "v1", "c1")
			readableLink := versionedTrace(t, s.traces, 0, "v1")
			expired := versionedTrace(t, s.traces, 2, "v2", "c2")
			newest := versionedTrace(t, s.traces, 10, "v1")
			broken := linkedGoal(t, s.goals, kept)
			linkedGoal(t, s.goals, readableLink)
			captures := &deletableCaptures{}
			r := newRetention(t, s.traces, s.goals, captures, retentionStart.AddDate(0, 0, 30), nil)
			restore := truncate(t, tt.damage(s, broken, newest))

			res, err := r.Prune(ctx)
			if _, items, _ := domain.SplitUnreadable(res, err); len(items) != 1 || len(res.Deleted) != 0 || len(captures.deleted) != 0 {
				t.Fatalf("Prune = %+v, %v (captures %v), want nothing deleted and the unreadable one", res, err, captures.deleted)
			}
			for id, want := range map[domain.TraceID]usecase.TraceKeepState{expired: usecase.TraceHeld, readableLink: usecase.TraceLinked} {
				if got, err := r.Keeping(ctx, id); err != nil || got.State != want || !got.ExpiresAt.IsZero() {
					t.Errorf("Keeping(%s) = %+v, %v, want %s", id, got, err, want)
				}
			}

			restore()
			if res, err = r.Prune(ctx); err != nil || !slices.Equal(res.Deleted, []domain.TraceID{expired}) {
				t.Errorf("Prune after the repair = %+v, %v, want only %s deleted", res, err, expired)
			}
		})
	}
}

// 読めないゴールがあるあいだは、取り出したソースを消さない。ビルドのキャッシュは、作り直せるので消せる。
func TestDiskKeepsSourcesWhileAGoalIsUnreadable(t *testing.T) {
	ctx := t.Context()
	s := newDiskStores(t)
	trace := diskTrace(t, s.traces, time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), "k-goal", nil)
	goal := linkedGoal(t, s.goals, trace)
	inventory := &removedInventory{DiskInventory: diskfake.New(domain.DiskSpace{},
		diskSource("kubernetes", "k-goal", 10, time.Time{}), diskCache("kubernetes", "k-goal", 20))}
	uc := newDiskReports(t, usecase.DiskReportsConfig{Inventory: inventory, Traces: s.traces, Goals: s.goals})
	truncate(t, s.goalFile(goal))

	r, err := uc.Report(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Versions) != 1 || r.Versions[0].Keep != usecase.KeepUnreadable || !slices.Equal(unreadableIDs(r.Unreadable), []string{"goal " + string(goal)}) {
		t.Errorf("Report = versions %+v, unreadable %v, want k-goal kept because %s is unreadable", r.Versions, unreadableIDs(r.Unreadable), goal)
	}
	if err := uc.Remove(ctx, []usecase.DiskRemoval{sourceOf("kubernetes", "k-goal")}); !errors.Is(err, domain.ErrNotReady) || len(inventory.removed) != 0 {
		t.Errorf("Remove the source = %v (removed %v), want ErrNotReady and nothing removed", err, inventory.removed)
	}
	if err := uc.Remove(ctx, []usecase.DiskRemoval{cacheOf("kubernetes", "k-goal")}); err != nil {
		t.Errorf("Remove the build cache = %v, want no error", err)
	}
}

// 読めないトレースがあっても、ほかの、途中のまま残ったトレースは完了する。読めないトレースのファイルは変えない。
func TestFinishInterruptedSkipsUnreadableTraces(t *testing.T) {
	ctx := t.Context()
	s := newDiskStores(t)
	left, err := s.traces.Create(ctx, domain.TraceHeader{StartedAt: retentionStart})
	if err != nil {
		t.Fatal(err)
	}
	broken := versionedTrace(t, s.traces, 1, "v1")
	truncate(t, s.traceFile(broken, "meta.json"))
	before, err := os.ReadFile(s.traceFile(broken, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracerfake.New(), Probes: probefake.New(), Rules: builtinRules(t), Objects: identifierbuiltin.Identifier{}, Store: s.traces,
	})
	if _, err := rec.FinishInterrupted(ctx); err == nil || !strings.Contains(err.Error(), string(broken)) {
		t.Errorf("FinishInterrupted = %v, want an error naming %s", err, broken)
	}
	if tr, err := s.traces.Get(ctx, left); err != nil || tr.Result == nil || !tr.Result.Interrupted {
		t.Errorf("the unfinished trace = %+v, %v, want it finished as interrupted", tr.Result, err)
	}
	if after, err := os.ReadFile(s.traceFile(broken, "meta.json")); err != nil || !slices.Equal(after, before) {
		t.Errorf("the unreadable trace changed: %v", err)
	}
}

// ゴールに結んだトレースの1つが読めなくても、ほかのトレースに付いたスナップショットは返す。スナップショットを消したときは、読めない
// ゴールがあっても、読めるゴールから外す。
func TestOtherGoalsWorkWhileSomethingIsUnreadable(t *testing.T) {
	ctx := t.Context()
	s := newDiskStores(t)
	broken := spaceTrace(t, s.traces, 0, "lost")
	goal := linkedGoal(t, s.goals, broken)
	if err := s.goals.AddTrace(ctx, goal, spaceTrace(t, s.traces, 1, "shown")); err != nil {
		t.Fatal(err)
	}
	truncate(t, s.traceFile(broken, "result.json"))
	captures := &spaceCaptures{captures: []domain.Capture{spaceCapture("lost", 0), spaceCapture("shown", 1)}}
	uc, err := usecase.NewGoalCaptures(usecase.GoalCapturesConfig{Goals: s.goals, Traces: s.traces, Captures: captures})
	if err != nil {
		t.Fatal(err)
	}
	list, unreadable, err := domain.SplitUnreadable(uc.List(ctx, goal))
	if err != nil || !slices.Equal(capIDs(list), []domain.CaptureID{"shown"}) || !slices.Equal(unreadableIDs(unreadable), []string{"trace " + string(broken)}) {
		t.Errorf("List = %v, unreadable %v, %v, want shown and %s", capIDs(list), unreadableIDs(unreadable), err, broken)
	}

	truncate(t, s.goalFile(createGoal(t, s.goals, "読めない")))
	holder, err := s.goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: "持っている", Snapshots: []domain.SnapshotID{"snap"}}})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := usecase.NewSnapshotCatalog(usecase.SnapshotCatalogConfig{Snapshots: deletedSnapshots{}, Goals: s.goals})
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Delete(ctx, "snap"); err != nil {
		t.Errorf("Delete a snapshot = %v, want no error", err)
	}
	if g, err := s.goals.Get(ctx, holder); err != nil || len(g.Snapshots) != 0 {
		t.Errorf("the readable goal still has %v, %v, want none", g.Snapshots, err)
	}
}

// deletedSnapshots は、どの ID も消せるスナップショットの目録。
type deletedSnapshots struct{ port.SnapshotStore }

func (deletedSnapshots) Delete(context.Context, domain.SnapshotID) error { return nil }

// brokenRecord は、目録を読めないスナップショット broken がある目録。分かる分は、包んだ目録の一覧に入っている。
type brokenRecord struct {
	port.Captures
	broken domain.CaptureID
}

func (b brokenRecord) List(ctx context.Context) ([]domain.Capture, error) {
	list, err := b.Captures.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == b.broken {
			list[i].Function, list[i].Goroutine = "", 0
		}
	}
	return list, domain.NewUnreadableError([]domain.Unreadable{{Kind: domain.UnreadableCapture, ID: string(b.broken), Err: errDisk}})
}

// 目録を1つ読めなくても、詳しく記録する関数の入口のスナップショットを取り続け、読めないものの大きさも上限に数える。ゴールの一覧は、
// そのゴールのスナップショットのときだけ、読めないことを知らせる。上限の片付けは、ゴールに結んだものを、読めなくても消さない。
func TestCapturesWorkWhileARecordIsUnreadable(t *testing.T) {
	ctx := testContext(t)
	s := newDiskStores(t)
	detailed := usecase.NewDetailedFunctions()
	if err := detailed.Set(ctx, domain.DetailedFunction{Component: kcm, Function: fnSyncDeployment, Limit: 1}); err != nil {
		t.Fatal(err)
	}
	inner := capturesfake.New(capturesfake.Process{Process: kcmProcess, Functions: []string{fnSyncDeployment}})
	captures := brokenRecord{Captures: inner, broken: "fake-capture-1"} // 最初に取るもの。
	tracer := tracerfake.New(kcmProcess)
	tracing, err := usecase.NewTracing(usecase.TracingConfig{
		Recorder: newRecorder(t, usecase.RecorderConfig{
			Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: s.traces, Captures: captures, DetailedFunctions: detailed,
		}),
		Targets: fixedTargets{{Process: kcmProcess, Source: deploymentHeader.Source}}, QuietPeriod: time.Hour, MaxDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	record := func() domain.Trace {
		t.Helper()
		if _, err := tracing.Start(ctx, deploymentHeader); err != nil {
			t.Fatal(err)
		}
		hit(inner, kcmProcess, fnSyncDeployment, 1)
		tr, err := tracing.Stop(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(tr.Result.Captures) != 1 || len(tr.Result.CaptureSkips) != 0 {
			t.Fatalf("captures = %+v, skips = %+v, want one capture", tr.Result.Captures, tr.Result.CaptureSkips)
		}
		return tr
	}
	first, second := record(), record()
	firstGoal, secondGoal := linkedGoal(t, s.goals, first.ID), linkedGoal(t, s.goals, second.ID)
	third := record()

	uc, err := usecase.NewGoalCaptures(usecase.GoalCapturesConfig{Goals: s.goals, Traces: s.traces, Captures: captures})
	if err != nil {
		t.Fatal(err)
	}
	for goal, want := range map[domain.GoalID][]string{firstGoal: {"capture fake-capture-1"}, secondGoal: nil} {
		list, unreadable, err := domain.SplitUnreadable(uc.List(ctx, goal))
		if err != nil || len(list) != 1 || !slices.Equal(unreadableIDs(unreadable), want) {
			t.Errorf("List(%s) = %v, unreadable %v, %v, want one capture and unreadable %v", goal, capIDs(list), unreadableIDs(unreadable), err, want)
		}
	}

	space := newCaptureSpace(t, captures, s.traces, s.goals, 1)
	res, err := space.Evict(ctx, usecase.CaptureSpaceRequest{Processes: []domain.Process{spaceProc}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.CaptureID{third.Result.Captures[0].Capture}; !slices.Equal(capIDs(res.Deleted), want) {
		t.Errorf("Evict deleted %v, want %v (not linked to a goal)", capIDs(res.Deleted), want)
	}
	if got, want := res.Estimate.Components[0].Used, 3*inner.DiskUsage; got != want {
		t.Errorf("Used = %d, want %d with the unreadable one", got, want)
	}
}
