package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const scheduler = domain.ComponentName("kube-scheduler")

var (
	gbSync      = domain.Location{File: "pkg/controller/deployment/sync.go", Line: 42}
	gbSchedule  = domain.Location{Function: "schedulePod"}
	gbEtcdPut   = domain.Location{Function: "put"}
	gbScheduler = domain.Process{Component: scheduler, PID: 30}
)

// goalBreakpointsSetup は、kube-controller-manager と etcd が動いているクラスタの GoalBreakpoints と、その部品。
type goalBreakpointsSetup struct {
	*breakpointsSetup
	gb    *usecase.GoalBreakpoints
	goals *usecase.Goals
	store *failingGoalStore
}

// failingGoalStore は、fail が立っているあいだ Update に失敗する保存先。
type failingGoalStore struct {
	*goalstorefake.Store
	mu   sync.Mutex
	fail error
}

func (f *failingGoalStore) Update(ctx context.Context, g domain.Goal) error {
	f.mu.Lock()
	err := f.fail
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.Store.Update(ctx, g)
}

func (f *failingGoalStore) failWith(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = err
}

func newGoalBreakpointsSetup(t *testing.T) *goalBreakpointsSetup {
	t.Helper()
	store := &failingGoalStore{Store: goalstorefake.New()}
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	b := newBreakpointsSetup(t)
	gb, err := usecase.NewGoalBreakpoints(usecase.GoalBreakpointsConfig{Goals: goals, Breakpoints: b.b})
	if err != nil {
		t.Fatal(err)
	}
	return &goalBreakpointsSetup{breakpointsSetup: b, gb: gb, goals: goals, store: store}
}

// createGoal は、bps の場所を持つゴールを作って ID を返す。
func (s *goalBreakpointsSetup) createGoal(t *testing.T, title string, bps ...domain.GoalBreakpoint) domain.GoalID {
	t.Helper()
	id, err := s.goals.Create(t.Context(), usecase.GoalChange{Goal: domain.Goal{Title: title, Breakpoints: bps}})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// goalPlaces は、ゴールに残ったブレークポイントの場所を返す。
func (s *goalBreakpointsSetup) goalPlaces(t *testing.T, id domain.GoalID) []domain.GoalBreakpoint {
	t.Helper()
	g, err := s.goals.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return g.Breakpoints
}

func places(infos []usecase.BreakpointInfo) []domain.GoalBreakpoint {
	out := make([]domain.GoalBreakpoint, len(infos))
	for i, b := range infos {
		out[i] = domain.GoalBreakpoint{Component: b.Component, Location: b.Location}
	}
	return out
}

func TestNewGoalBreakpointsRequiresInputs(t *testing.T) {
	if _, err := usecase.NewGoalBreakpoints(usecase.GoalBreakpointsConfig{}); err == nil {
		t.Error("NewGoalBreakpoints without inputs: got nil error, want an error")
	}
}

// ゴールを開くと、ブレークポイントがそのゴールの場所だけになる。同じ場所のものは ID ごと残り、ほかは外れ、動いていない
// コンポーネントの場所は覚えておいて、起動したときに置く。
func TestGoalBreakpointsOpenReplaces(t *testing.T) {
	s := newGoalBreakpointsSetup(t)
	ctx := t.Context()
	kept := s.set(t, kcm, gbSync)
	s.set(t, etcd, gbEtcdPut)
	want := []domain.GoalBreakpoint{{Component: kcm, Location: gbSync}, {Component: scheduler, Location: gbSchedule}}
	id := s.createGoal(t, "Deployment から Pod ができるまで", want...)

	opened, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := places(opened.Breakpoints); !slices.Equal(got, want) {
		t.Fatalf("opened breakpoints = %+v, want %+v", got, want)
	}
	if len(opened.Failed) != 0 {
		t.Fatalf("Failed = %+v, want none", opened.Failed)
	}
	if opened.Breakpoints[0].ID != kept.ID {
		t.Errorf("breakpoint at the same place: ID = %s, want the kept %s", opened.Breakpoints[0].ID, kept.ID)
	}
	if got := places(s.gb.List()); !slices.Equal(got, want) {
		t.Errorf("List = %+v, want %+v", got, want)
	}
	if _, detaches := s.counting.counts(); detaches != 1 {
		t.Errorf("detaches = %d, want 1 (only etcd loses all its breakpoints)", detaches)
	}
	if cur, ok, err := s.gb.Current(ctx); err != nil || !ok || cur.ID != id {
		t.Errorf("Current = %s, %v, %v; want %s", cur.ID, ok, err, id)
	}

	// kube-scheduler が起動すると、覚えておいた場所に置く。
	s.targets.set(bpKCM, bpEtcd, gbScheduler)
	if err := s.b.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.counting.placedOn(gbScheduler) {
		t.Error("the scheduler's breakpoint was not placed after it started")
	}
}

// 今のゴールをやめると、置いたブレークポイントは外れるが、ゴールの場所には残り、開き直すとまた置かれる。やめたあとに置いた
// ものは、ゴールに入らない。今のゴールがなければ、何も外さない。
func TestGoalBreakpointsLeave(t *testing.T) {
	s := newGoalBreakpointsSetup(t)
	ctx := t.Context()
	want := []domain.GoalBreakpoint{{Component: kcm, Location: gbSync}, {Component: scheduler, Location: gbSchedule}}
	id := s.createGoal(t, "Deployment から Pod ができるまで", want...)
	if _, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}

	if err := s.gb.Leave(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.gb.Current(ctx); ok || err != nil {
		t.Errorf("Current after Leave = %v, %v; want none", ok, err)
	}
	if got := s.gb.List(); len(got) != 0 {
		t.Errorf("List after Leave = %+v, want none", got)
	}
	if got := s.goalPlaces(t, id); !slices.Equal(got, want) {
		t.Errorf("goal places after Leave = %+v, want %+v (kept)", got, want)
	}

	if _, err := s.gb.Set(ctx, etcd, gbEtcdPut); err != nil {
		t.Fatal(err)
	}
	if got := s.goalPlaces(t, id); !slices.Equal(got, want) {
		t.Errorf("goal places after a Set without a goal = %+v, want %+v", got, want)
	}
	if err := s.gb.Leave(ctx); err != nil {
		t.Fatal(err)
	}
	if got := places(s.gb.List()); !slices.Equal(got, []domain.GoalBreakpoint{{Component: etcd, Location: gbEtcdPut}}) {
		t.Errorf("Leave without a goal changed the breakpoints: %+v", got)
	}

	opened, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := places(opened.Breakpoints); !slices.Equal(got, want) {
		t.Errorf("breakpoints after opening again = %+v, want %+v", got, want)
	}
}

// 今のゴールがあるあいだは、置く・外すがゴールの場所にも残る。同じ場所にほかのブレークポイントが残っていれば外さない。
// ゴールの書き換え（Goals.Update）は、ブレークポイントの場所を前のままにする。ブレークポイントを置く前に読んだバージョンでも
// 書き換えられる（置く・外すはバージョンを変えない）。
func TestGoalBreakpointsSetAndClearRecord(t *testing.T) {
	s := newGoalBreakpointsSetup(t)
	ctx := t.Context()
	id := s.createGoal(t, "Pod を割り当てるまで")
	if _, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	readBeforeSet := revisionOf(t, s.goals, id)
	first, err := s.gb.Set(ctx, kcm, gbSync)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.gb.Set(ctx, kcm, gbSync)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.GoalBreakpoint{{Component: kcm, Location: gbSync}}
	if got := s.goalPlaces(t, id); !slices.Equal(got, want) {
		t.Fatalf("goal places after two Sets at one place = %+v, want %+v", got, want)
	}
	if err := s.goals.Update(ctx, id, readBeforeSet, usecase.GoalChange{Goal: domain.Goal{Title: "Pod を割り当てるまで（直した）"}}); err != nil {
		t.Fatal(err)
	}
	if got := s.goalPlaces(t, id); !slices.Equal(got, want) {
		t.Fatalf("goal places after Update = %+v, want %+v (kept)", got, want)
	}
	if err := s.gb.Clear(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if got := s.goalPlaces(t, id); !slices.Equal(got, want) {
		t.Fatalf("goal places while another breakpoint remains = %+v, want %+v", got, want)
	}
	if err := s.gb.Clear(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if got := s.goalPlaces(t, id); len(got) != 0 {
		t.Fatalf("goal places after clearing all = %+v, want none", got)
	}
}

// 今のゴールがなければ、置く・外すはゴールに触らない。ゴールを切り替えると、前のゴールには書き込まない。
func TestGoalBreakpointsOnlyCurrentGoalRecords(t *testing.T) {
	s := newGoalBreakpointsSetup(t)
	ctx := t.Context()
	before := s.createGoal(t, "前のゴール")
	if _, err := s.gb.Set(ctx, kcm, gbSync); err != nil {
		t.Fatal(err)
	}
	if got := s.goalPlaces(t, before); len(got) != 0 {
		t.Fatalf("goal places with no current goal = %+v, want none", got)
	}
	if _, err := s.gb.Open(ctx, before, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	after := s.createGoal(t, "次のゴール")
	if _, err := s.gb.Open(ctx, after, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.gb.Set(ctx, etcd, gbEtcdPut); err != nil {
		t.Fatal(err)
	}
	if got := s.goalPlaces(t, before); len(got) != 0 {
		t.Errorf("previous goal places = %+v, want none", got)
	}
	if got, want := s.goalPlaces(t, after), []domain.GoalBreakpoint{{Component: etcd, Location: gbEtcdPut}}; !slices.Equal(got, want) {
		t.Errorf("current goal places = %+v, want %+v", got, want)
	}
}

// 知らないゴールは開けず、今のゴールも変わらない。今のゴールを消すと、今のゴールはなくなり、置くことはそのままできる。
func TestGoalBreakpointsMissingGoal(t *testing.T) {
	s := newGoalBreakpointsSetup(t)
	ctx := t.Context()
	id := s.createGoal(t, "消すゴール")
	if _, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.gb.Open(ctx, "goal-404", usecase.GoalOpenOptions{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Open(unknown) error = %v, want ErrNotFound", err)
	}
	if cur, ok, _ := s.gb.Current(ctx); !ok || cur.ID != id {
		t.Fatalf("Current after a failed Open = %s, %v; want %s", cur.ID, ok, id)
	}
	if err := s.goals.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	info, err := s.gb.Set(ctx, kcm, gbSync)
	if err != nil {
		t.Fatalf("Set after the current goal was deleted: %v", err)
	}
	if err := s.gb.Clear(ctx, info.ID); err != nil {
		t.Fatalf("Clear after the current goal was deleted: %v", err)
	}
	if _, ok, err := s.gb.Current(ctx); ok || err != nil {
		t.Fatalf("Current after delete = %v, %v; want no goal", ok, err)
	}
}

// 今置けない場所（アタッチできないプロセス）は Failed に理由が入り、ほかの場所は置く。置けなかった場所も覚えて
// Breakpoints に入り、Clear で外すとゴールからも外れる。
func TestGoalBreakpointsOpenReportsFailures(t *testing.T) {
	s := newGoalBreakpointsSetup(t)
	ctx := t.Context()
	s.targets.set(bpKCM, domain.Process{Component: etcd, PID: 99})
	bad := domain.GoalBreakpoint{Component: etcd, Location: gbEtcdPut}
	good := domain.GoalBreakpoint{Component: kcm, Location: gbSync}
	id := s.createGoal(t, "置けない場所があるゴール", bad, good)
	opened, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := places(opened.Breakpoints); !slices.Equal(got, []domain.GoalBreakpoint{bad, good}) {
		t.Errorf("breakpoints = %+v, want both remembered", got)
	}
	if len(opened.Failed) != 1 || opened.Failed[0].Place != bad || !errors.Is(opened.Failed[0].Err, domain.ErrNotFound) {
		t.Errorf("Failed = %+v, want %+v with ErrNotFound", opened.Failed, bad)
	}
	if !s.counting.placedOn(bpKCM) {
		t.Error("the placeable breakpoint was not placed")
	}
	if b := opened.Breakpoints; b[0].State != usecase.BreakpointFailed || b[0].Error == "" || b[1].State != usecase.BreakpointSet {
		t.Errorf("states = %s %q, %s; want failed with a reason, set", b[0].State, b[0].Error, b[1].State)
	}
	if err := s.gb.Clear(ctx, opened.Breakpoints[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := s.goalPlaces(t, id); !slices.Equal(got, []domain.GoalBreakpoint{good}) {
		t.Errorf("goal places after clearing the failed one = %+v, want only %+v", got, good)
	}
}

// 動いていないあいだに覚えた場所も、起動して置くときに、観測する箇所と同じ行かを確かめる。
func TestGoalBreakpointsOverlapsAfterStart(t *testing.T) {
	s := newGoalBreakpointsSetup(t)
	ctx := t.Context()
	s.targets.set(bpEtcd)
	line := domain.Location{File: bpLineProbe.File, Line: bpLineProbe.Line}
	id := s.createGoal(t, "観測する箇所と同じ行", domain.GoalBreakpoint{Component: kcm, Location: line})
	if _, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	s.targets.set(bpKCM, bpEtcd)
	if err := s.b.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	got := s.gb.List()
	if len(got) != 1 || !slices.Equal(got[0].Overlaps, []domain.ProbeID{bpLineProbe.ID}) {
		t.Errorf("List = %+v, want one overlapping %s", got, bpLineProbe.ID)
	}
}

// ゴールの記録を書き換えられないときは、置いたブレークポイントを外してエラーを返す。
func TestGoalBreakpointsSetRollsBack(t *testing.T) {
	s := newGoalBreakpointsSetup(t)
	ctx := t.Context()
	id := s.createGoal(t, "書けなくなるゴール")
	if _, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	s.store.failWith(errors.New("disk full"))
	if _, err := s.gb.Set(ctx, kcm, gbSync); err == nil {
		t.Fatal("Set with a failing store: got nil error")
	}
	if got := s.gb.List(); len(got) != 0 {
		t.Errorf("List after a rolled-back Set = %+v, want none", got)
	}
}

// 今のゴールがあれば、動いていないコンポーネントにも置けて（準備中）、ゴールに場所が残る。今のゴールがなければ、今のとおり
// 動いていないコンポーネントには置けない。動いているのに置けなければ、ゴールにも足さない。
func TestGoalBreakpointsSetPendingWithCurrentGoal(t *testing.T) {
	s := newGoalBreakpointsSetup(t)
	ctx := t.Context()
	if _, err := s.gb.Set(ctx, scheduler, gbSchedule); !errors.Is(err, domain.ErrComponentNotRunning) || !errors.Is(err, domain.ErrNotReady) {
		t.Fatalf("Set on a stopped component with no current goal error = %v, want ErrComponentNotRunning, which is also ErrNotReady", err)
	}
	id := s.createGoal(t, "起動前に準備するゴール")
	if _, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	info, err := s.gb.Set(ctx, scheduler, gbSchedule)
	if err != nil {
		t.Fatalf("Set on a stopped component with a current goal: %v", err)
	}
	if info.State != usecase.BreakpointPending {
		t.Errorf("state = %s, want pending", info.State)
	}
	place := domain.GoalBreakpoint{Component: scheduler, Location: gbSchedule}
	if got := s.goalPlaces(t, id); !slices.Equal(got, []domain.GoalBreakpoint{place}) {
		t.Errorf("goal places = %+v, want %+v", got, place)
	}

	s.counting.reject(gbSync)
	if _, err := s.gb.Set(ctx, kcm, gbSync); err == nil {
		t.Fatal("Set on a rejected line succeeded")
	}
	if got := s.goalPlaces(t, id); !slices.Equal(got, []domain.GoalBreakpoint{place}) {
		t.Errorf("goal places after a rejected Set = %+v, want only %+v", got, place)
	}
}

// 置けなかった場所は、ゴールを開き直すと置き直す。
func TestGoalBreakpointsOpenRetriesFailed(t *testing.T) {
	s := newGoalBreakpointsSetup(t)
	ctx := t.Context()
	s.counting.reject(gbSync)
	id := s.createGoal(t, "置けない行があるゴール", domain.GoalBreakpoint{Component: kcm, Location: gbSync})
	opened, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(opened.Failed) != 1 || opened.Breakpoints[0].State != usecase.BreakpointFailed {
		t.Fatalf("first Open = %+v, want the place failed", opened)
	}
	s.counting.acceptAll()
	again, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Failed) != 0 || len(again.Breakpoints) != 1 || again.Breakpoints[0].ID != opened.Breakpoints[0].ID ||
		again.Breakpoints[0].State != usecase.BreakpointSet {
		t.Fatalf("second Open = %+v, want the same breakpoint set", again)
	}
	if ev := s.waitChanged(t); ev.ID != string(again.Breakpoints[0].ID) || ev.State != string(usecase.BreakpointSet) {
		t.Fatalf("changed on the second Open = %+v, want set", ev)
	}
}

// 今のゴールがあっても、止まった位置、スタック、値、続きは Breakpoints と同じに答える。
func TestGoalBreakpointsInspectAndContinue(t *testing.T) {
	s := newGoalBreakpointsSetup(t)
	ctx := t.Context()
	id := s.createGoal(t, "g", domain.GoalBreakpoint{Component: kcm, Location: bpLocation})
	opened, err := s.gb.Open(ctx, id, usecase.GoalOpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stops := s.gb.Stops(); len(stops) != 0 {
		t.Fatalf("Stops before a hit = %+v, want none", stops)
	}

	resumed := s.debugger.Hit(bpKCM, debuggerfake.Call{
		Goroutine: 7,
		Stack:     []domain.Frame{bpFrame, {Function: "processNextWorkItem"}},
		Values:    []domain.FrameValues{{Args: []domain.Value{{Name: "d", Ref: "ref-d"}}}, {}},
		Refs:      map[domain.ValueRef]domain.Value{"ref-d": {Name: "d", Text: "nginx"}},
	})
	s.waitStopped(t)
	if stops := s.gb.Stops(); len(stops) != 1 || stops[0].Breakpoint != opened.Breakpoints[0].ID || stops[0].Component != kcm || stops[0].Goroutine != 7 {
		t.Fatalf("Stops = %+v, want goroutine 7 of %s at %s", stops, kcm, opened.Breakpoints[0].ID)
	}
	frames, values, err := s.gb.Stack(ctx, kcm, 1)
	if err != nil || len(frames) != 1 || frames[0] != bpFrame || len(values) != 1 || values[0].Args[0].Ref != "ref-d" {
		t.Errorf("Stack(depth 1) = %+v, %+v, %v; want only %+v with d", frames, values, err, bpFrame)
	}
	if v, err := s.gb.LoadValue(ctx, kcm, "ref-d"); err != nil || v.Text != "nginx" {
		t.Errorf("LoadValue = %+v, %v; want nginx", v, err)
	}
	if err := s.gb.Continue(ctx, etcd); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("Continue of a component that is not stopped = %v, want ErrNotReady", err)
	}
	if err := s.gb.Continue(ctx, kcm); err != nil {
		t.Fatal(err)
	}
	waitClosed(t, resumed, "the process did not resume")
	if stops := s.gb.Stops(); len(stops) != 0 {
		t.Errorf("Stops after Continue = %+v, want none", stops)
	}
}
