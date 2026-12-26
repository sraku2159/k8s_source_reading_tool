package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// countReload は、記録の途中への反映の回数を数える usecase.ProbeReloader。
type countReload struct{ n atomic.Int32 }

func (c *countReload) ReloadProbes(context.Context) error {
	c.n.Add(1)
	return nil
}

// goalProbesSetup は、観測する箇所を今のゴールと結んだ GoalBreakpoints と GoalProbeEditor。
type goalProbesSetup struct {
	*goalBreakpointsSetup
	overrides *usecase.ProbeOverrides
	editor    *usecase.GoalProbeEditor
	reload    *countReload
}

func newGoalProbesSetup(t *testing.T) *goalProbesSetup {
	t.Helper()
	s := newGoalBreakpointsSetup(t)
	overrides := usecase.NewProbeOverrides(probefake.New(kcmProbes...))
	reload := &countReload{}
	pe, err := usecase.NewProbeEditor(overrides, reload)
	if err != nil {
		t.Fatal(err)
	}
	gb, err := usecase.NewGoalBreakpoints(usecase.GoalBreakpointsConfig{Goals: s.goals, Breakpoints: s.b, Probes: pe})
	if err != nil {
		t.Fatal(err)
	}
	s.gb = gb
	editor, err := usecase.NewGoalProbeEditor(pe, gb)
	if err != nil {
		t.Fatal(err)
	}
	return &goalProbesSetup{goalBreakpointsSetup: s, overrides: overrides, editor: editor, reload: reload}
}

func (s *goalProbesSetup) ids(t *testing.T) []domain.ProbeID {
	t.Helper()
	return probeIDs(t, s.overrides, deploymentHeader.Source, kcm)
}

func (s *goalProbesSetup) goalProbes(t *testing.T, id domain.GoalID) domain.GoalProbes {
	t.Helper()
	g, err := s.goals.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return g.Probes
}

// Overlay で取り出した内容を Replace で入れると、同じ定義を返す。Validate を満たさない内容は入れない。
func TestProbeOverridesOverlayRoundTrip(t *testing.T) {
	ctx := testContext(t)
	src := deploymentHeader.Source
	o := usecase.NewProbeOverrides(probefake.New(kcmProbes...))
	mustDo(t, o.Set(ctx, addedSyncLine, src))
	mustDo(t, o.Set(ctx, addedProcessNext, src))
	mustDo(t, o.Remove(ctx, kcm, "kcm-lease-renew", domain.ResolvedSource{}))

	ov := o.Overlay()
	if len(ov.Added) != 2 || ov.Added[0].Probe.ID != addedProcessNext.ID || ov.Added[1].Commit != src.Commit {
		t.Errorf("Overlay().Added = %+v, want process-next, then sync-line at commit %s", ov.Added, src.Commit)
	}
	if !slices.Equal(ov.Removed, []domain.ProbeRef{{Component: kcm, ID: "kcm-lease-renew"}}) {
		t.Errorf("Overlay().Removed = %+v, want kcm-lease-renew", ov.Removed)
	}

	other := usecase.NewProbeOverrides(probefake.New(kcmProbes...))
	mustDo(t, other.Replace(ov))
	if got, want := probeIDs(t, other, src, kcm), probeIDs(t, o, src, kcm); !equalIDs(got, want) {
		t.Errorf("after Replace: ProbesFor = %v, want %v", got, want)
	}
	bad := ov.Clone()
	bad.Added[1].Commit = ""
	if err := other.Replace(bad); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Replace of a line probe without a commit: got %v, want ErrInvalidArgument", err)
	}
	if got, want := probeIDs(t, other, src, kcm), probeIDs(t, o, src, kcm); !equalIDs(got, want) {
		t.Errorf("a failed Replace changed the probes: ProbesFor = %v, want %v", got, want)
	}
}

// ゴールを開くと観測する箇所がそのゴールのものに替わり、今のゴールで足す・外すとゴールに残る。どのゴールにも残していない
// 変更があるときは、外して開くと指定しなければ開かない（docs/decisions/0031-goal-store.md）。
func TestGoalProbesFollowTheCurrentGoal(t *testing.T) {
	ctx := testContext(t)
	s := newGoalProbesSetup(t)
	a := s.createGoal(t, "a")
	b, err := s.goals.Create(ctx, usecase.GoalChange{Goal: domain.Goal{Title: "b", Probes: domain.GoalProbes{
		Added: []domain.AddedProbe{{Probe: addedProcessNext}},
	}}})
	if err != nil {
		t.Fatal(err)
	}

	// 今のゴールがないときの変更は、どのゴールにも残らない。
	mustDo(t, s.editor.Remove(ctx, kcm, "kcm-lease-renew", domain.BuildSource{}))
	var unsaved *usecase.UnsavedProbesError
	if _, err := s.gb.Open(ctx, a, usecase.GoalOpenOptions{}); !errors.As(err, &unsaved) {
		t.Fatalf("Open with an unsaved change: got %v, want UnsavedProbesError", err)
	}
	if len(unsaved.Probes.Removed) != 1 || unsaved.Probes.Removed[0].ID != "kcm-lease-renew" {
		t.Errorf("UnsavedProbesError.Probes = %+v, want the removed kcm-lease-renew", unsaved.Probes)
	}
	if _, ok, _ := s.gb.Current(ctx); ok {
		t.Error("Open that refused changed the current goal")
	}
	if containsID(s.ids(t), "kcm-lease-renew") {
		t.Error("Open that refused changed the probes")
	}

	reloads := s.reload.n.Load()
	if _, err := s.gb.Open(ctx, a, usecase.GoalOpenOptions{DiscardUnsavedProbes: true}); err != nil {
		t.Fatal(err)
	}
	if !containsID(s.ids(t), "kcm-lease-renew") {
		t.Error("after opening goal a, the unsaved removal is still in effect")
	}
	if s.reload.n.Load() == reloads {
		t.Error("Open did not apply the probes to the recording")
	}

	// 今のゴールで外すと、ゴールに残る。
	mustDo(t, s.editor.Remove(ctx, kcm, "kcm-lease-renew", domain.BuildSource{}))
	if p := s.goalProbes(t, a); len(p.Removed) != 1 {
		t.Errorf("goal a probes = %+v, want the removed kcm-lease-renew", p)
	}

	// 今のゴールがあれば、変更はゴールに残してあるので、ほかのゴールを開ける。
	if _, err := s.gb.Open(ctx, b, usecase.GoalOpenOptions{}); err != nil {
		t.Fatalf("Open b from goal a: %v", err)
	}
	if ids := s.ids(t); !containsID(ids, addedProcessNext.ID) || !containsID(ids, "kcm-lease-renew") {
		t.Errorf("probes of goal b = %v, want process-next added and lease-renew back", ids)
	}
	if _, err := s.gb.Open(ctx, a, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	if ids := s.ids(t); containsID(ids, addedProcessNext.ID) || containsID(ids, "kcm-lease-renew") {
		t.Errorf("probes of goal a again = %v, want neither process-next nor lease-renew", ids)
	}
}

// 今のゴールをやめると、観測する箇所は組み込みのものに戻り、記録の途中なら反映する。ゴールの変更はゴールに残り、どのゴールにも
// 残していない変更にはならないので、次のゴールをそのまま開ける。今のゴールがなければ、変更を外さない。
func TestGoalProbesLeave(t *testing.T) {
	ctx := testContext(t)
	s := newGoalProbesSetup(t)
	a := s.createGoal(t, "a")
	if _, err := s.gb.Open(ctx, a, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	mustDo(t, s.editor.Remove(ctx, kcm, "kcm-lease-renew", domain.BuildSource{}))
	reloads := s.reload.n.Load()

	mustDo(t, s.gb.Leave(ctx))
	if !containsID(s.ids(t), "kcm-lease-renew") {
		t.Error("after Leave, the probe goal a removed is still removed")
	}
	if s.reload.n.Load() == reloads {
		t.Error("Leave did not apply the probes to the recording")
	}
	if p := s.goalProbes(t, a); len(p.Removed) != 1 {
		t.Errorf("goal a probes after Leave = %+v, want the removed kcm-lease-renew (kept)", p)
	}
	if _, err := s.gb.Open(ctx, a, usecase.GoalOpenOptions{}); err != nil {
		t.Fatalf("Open after Leave: %v", err)
	}
	mustDo(t, s.gb.Leave(ctx))

	mustDo(t, s.editor.Remove(ctx, kcm, "kcm-lease-renew", domain.BuildSource{}))
	mustDo(t, s.gb.Leave(ctx))
	if containsID(s.ids(t), "kcm-lease-renew") {
		t.Error("Leave without a goal dropped an unsaved change")
	}
}

// ゴールに残せなければ、変更を戻してエラーを返す。今のゴールが消されていたら、今のゴールをなくして変更はメモリにだけ持つ。
func TestGoalProbeEditorUndoesWhenTheGoalCannotKeepIt(t *testing.T) {
	ctx := testContext(t)
	s := newGoalProbesSetup(t)
	a := s.createGoal(t, "a")
	if _, err := s.gb.Open(ctx, a, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("disk full")
	s.store.failWith(boom)
	if err := s.editor.Remove(ctx, kcm, "kcm-lease-renew", domain.BuildSource{}); !errors.Is(err, boom) {
		t.Fatalf("Remove when the goal cannot be written: got %v, want %v", err, boom)
	}
	if !containsID(s.ids(t), "kcm-lease-renew") {
		t.Error("Remove that could not be kept in the goal still removed the probe")
	}
	s.store.failWith(nil)

	if err := s.goals.Delete(ctx, a); err != nil {
		t.Fatal(err)
	}
	mustDo(t, s.editor.Remove(ctx, kcm, "kcm-lease-renew", domain.BuildSource{}))
	if containsID(s.ids(t), "kcm-lease-renew") {
		t.Error("Remove after the current goal was deleted did not remove the probe")
	}
	b := s.createGoal(t, "b")
	var unsaved *usecase.UnsavedProbesError
	if _, err := s.gb.Open(ctx, b, usecase.GoalOpenOptions{}); !errors.As(err, &unsaved) {
		t.Errorf("Open after the current goal was deleted: got %v, want UnsavedProbesError", err)
	}
}

// 外した組み込みの定義を戻すと、今のゴールからも外したマークが消える。ゴールに残せなければ、外したままに戻す。外していない
// 定義は戻せず、ゴールも変えない。
func TestGoalProbeEditorRestore(t *testing.T) {
	ctx := testContext(t)
	s := newGoalProbesSetup(t)
	a := s.createGoal(t, "a")
	if _, err := s.gb.Open(ctx, a, usecase.GoalOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	mustDo(t, s.editor.Remove(ctx, kcm, "kcm-lease-renew", domain.BuildSource{}))
	marked := []domain.ProbeRef{{Component: kcm, ID: "kcm-lease-renew"}}

	if err := s.editor.Restore(ctx, kcm, "not-removed"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Restore of a probe that is not removed = %v, want ErrNotFound", err)
	}
	boom := errors.New("disk full")
	s.store.failWith(boom)
	if err := s.editor.Restore(ctx, kcm, "kcm-lease-renew"); !errors.Is(err, boom) {
		t.Errorf("Restore when the goal cannot be written = %v, want %v", err, boom)
	}
	s.store.failWith(nil)
	if containsID(s.ids(t), "kcm-lease-renew") {
		t.Error("Restore that could not be kept in the goal still restored the probe")
	}
	if got := s.goalProbes(t, a).Removed; !slices.Equal(got, marked) {
		t.Errorf("goal's removed probes = %+v, want %+v", got, marked)
	}

	mustDo(t, s.editor.Restore(ctx, kcm, "kcm-lease-renew"))
	if !containsID(s.ids(t), "kcm-lease-renew") {
		t.Error("Restore did not bring the probe back")
	}
	if got := s.goalProbes(t, a).Removed; len(got) != 0 {
		t.Errorf("goal's removed probes after Restore = %+v, want none", got)
	}
}

func TestNewGoalProbeEditorNeedsTheSameEditor(t *testing.T) {
	s := newGoalProbesSetup(t)
	other, err := usecase.NewProbeEditor(s.overrides, s.reload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := usecase.NewGoalProbeEditor(other, s.gb); err == nil {
		t.Error("NewGoalProbeEditor with another ProbeEditor = nil, want an error")
	}
}

// 外した ID が組み込みにないとき、一覧に Missing で出す。組み込みにない足した定義を、ビルドしたソースを添えて外すと、外した
// マークは残さない。組み込みの代わりの足した定義を外したときも残さず、組み込みの定義に戻る。
func TestProbeOverridesListsMissingRemovals(t *testing.T) {
	ctx := testContext(t)
	src := deploymentHeader.Source
	o := usecase.NewProbeOverrides(probefake.New(kcmProbes...))
	mustDo(t, o.Replace(domain.GoalProbes{Removed: []domain.ProbeRef{{Component: kcm, ID: "gone"}, {Component: kcm, ID: "kcm-lease-renew"}}}))
	listed, err := o.List(ctx, kcm, src)
	if err != nil {
		t.Fatal(err)
	}
	last := listed[len(listed)-1]
	if !last.Missing || !last.Removed || last.Probe.ID != "gone" || last.Probe.Component != kcm {
		t.Errorf("last listed = %+v, want the missing removal of gone", last)
	}
	if n := countMissing(listed); n != 1 {
		t.Errorf("%d missing rows, want 1 (kcm-lease-renew is built in)", n)
	}

	mustDo(t, o.Set(ctx, addedProcessNext, src))
	mustDo(t, o.Remove(ctx, kcm, addedProcessNext.ID, src))
	replaced := kcmProbes[1]
	replaced.Condition = `key == "default/web"`
	mustDo(t, o.Set(ctx, replaced, src))
	mustDo(t, o.Remove(ctx, kcm, replaced.ID, src))
	removed := o.Overlay().Removed
	if slices.Contains(removed, domain.ProbeRef{Component: kcm, ID: addedProcessNext.ID}) {
		t.Errorf("removing an added probe with no built-in left a mark: %+v", removed)
	}
	if slices.Contains(removed, domain.ProbeRef{Component: kcm, ID: replaced.ID}) {
		t.Errorf("removing a replacement of a built-in also removed the built-in: %+v", removed)
	}
}

func countMissing(listed []usecase.ListedProbe) int {
	n := 0
	for _, l := range listed {
		if l.Missing {
			n++
		}
	}
	return n
}
