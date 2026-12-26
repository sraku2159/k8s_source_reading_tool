package usecasetest_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const fnProcessNext = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).processNextWorkItem"

var (
	// addedProcessNext は、使う人が足す入口の定義（組み込みにない関数）。
	addedProcessNext = domain.Probe{
		ID: "kcm-process-next", Component: kcm, Function: fnProcessNext, Detail: domain.DetailStep, StepKind: "process-next",
	}
	// addedSyncLine は、使う人が足す行の定義。行はバージョンで変わるので、書いたときのバージョンでだけ使う。
	addedSyncLine = domain.Probe{
		ID: "kcm-sync-line", Component: kcm, Function: fnSyncDeployment,
		File: "pkg/controller/deployment/deployment_controller.go", Line: 600, Detail: domain.DetailStep, StepKind: "sync-line",
	}
	etcdProcess = domain.Process{Component: "etcd", PID: 300, BinaryPath: "/bin/etcd"}
	addedTxn    = domain.Probe{
		ID: "etcd-txn", Component: "etcd", Function: "go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn",
		Detail: domain.DetailStep, StepKind: "etcd-txn",
	}
)

func TestProbeOverridesContract(t *testing.T) {
	contract.RunProbeCatalog(t, func(t *testing.T) contract.ProbeCatalogFixture {
		o := usecase.NewProbeOverrides(probefake.New(kcmProbes...))
		ctx := testContext(t)
		mustDo(t, o.Set(ctx, addedProcessNext, deploymentHeader.Source))
		mustDo(t, o.Remove(ctx, kcm, "kcm-lease-renew", domain.ResolvedSource{}))
		return contract.ProbeCatalogFixture{Catalog: o, Component: kcm, Source: deploymentHeader.Source}
	})
}

// 使う人が組み込みの定義を置き換えても、ステップにしない定義（domain.Probe.CarryTo）は、ステップにしないまま使う。CarryTo は画面で
// 変えられず、足した定義には入らない。
func TestProbeOverridesKeepCarryTo(t *testing.T) {
	ctx := testContext(t)
	carried := domain.Probe{ID: "requester", Component: kcm, Function: "pkg.request", Detail: domain.DetailStep, StepKind: "requester", CarryTo: "write"}
	o := usecase.NewProbeOverrides(probefake.New(append(slices.Clone(kcmProbes), carried)...))
	replaced := carried
	replaced.CarryTo, replaced.Condition = "", "n > 0"
	mustDo(t, o.Set(ctx, replaced, deploymentHeader.Source))
	mustDo(t, o.Set(ctx, addedProcessNext, deploymentHeader.Source))
	probes, err := o.ProbesFor(ctx, kcm, deploymentHeader.Source)
	mustDo(t, err)
	got := map[domain.ProbeID]domain.Probe{}
	for _, p := range probes {
		got[p.ID] = p
	}
	if p := got["requester"]; p.CarryTo != "write" || p.Condition != "n > 0" {
		t.Errorf("replaced probe = %+v, want its new condition and CarryTo", p)
	}
	if got[addedProcessNext.ID].CarryTo != "" {
		t.Error("an added probe without a built-in one is carried")
	}
}

// まだビルドしていない（参照先のコミットがない）コンポーネントでも、組み込みにも足した定義にもない ID は外せず、一覧に行を
// 増やさない。置けるか分からない組み込みの ID、足した定義、前に付けた外したマークは外せる。
func TestProbeOverridesRemoveBeforeBuild(t *testing.T) {
	ctx := testContext(t)
	src, unbuilt := deploymentHeader.Source, domain.ResolvedSource{}
	lineOnly := domain.UnplacedProbe{
		Probe: domain.Probe{ID: "needs-source", Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "s"},
		Point: domain.ProbeLine, Reason: domain.UnplacedLineNotFound,
	}
	o := usecase.NewProbeOverrides(probefake.New(kcmProbes...).WithUnplaced(lineOnly))
	mustDo(t, o.Replace(domain.GoalProbes{Removed: []domain.ProbeRef{{Component: kcm, ID: "gone"}}}))
	mustDo(t, o.Set(ctx, addedProcessNext, src))
	before, err := o.List(ctx, kcm, src)
	mustDo(t, err)

	if err := o.Remove(ctx, kcm, "typo", unbuilt); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Remove(typo) before a build = %v, want ErrNotFound", err)
	}
	after, err := o.List(ctx, kcm, src)
	mustDo(t, err)
	if len(after) != len(before) {
		t.Errorf("%d rows after removing an unknown ID, want %d", len(after), len(before))
	}
	for _, id := range []domain.ProbeID{"gone", "needs-source", kcmProbes[0].ID, addedProcessNext.ID} {
		if err := o.Remove(ctx, kcm, id, unbuilt); err != nil {
			t.Errorf("Remove(%s) before a build = %v, want nil", id, err)
		}
	}
	// 足した定義は消えるだけで、組み込みにない外した ID としては残らない。
	var got []domain.ProbeID
	for _, r := range o.Overlay().Removed {
		got = append(got, r.ID)
	}
	slices.Sort(got)
	want := []domain.ProbeID{"gone", kcmProbes[0].ID, "needs-source"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("removed = %v, want %v", got, want)
	}
}

// 足した定義をソースに置けないと分かれば、記録する前の一覧に理由を付ける。記録には使うまま。今のビルドで使わない定義と、
// 書き換えのバージョンを重ねたビルドでは確かめない。
func TestProbeEditorTellsWhyAnAddedProbeIsNotPlaced(t *testing.T) {
	ctx := testContext(t)
	src := deploymentHeader.Source
	const missing = "k8s.io/kubernetes/pkg/controller/deployment.noSuchFunction"
	gone := domain.UnplacedProbe{
		Probe: domain.Probe{ID: "gone", Component: kcm, Function: missing, Detail: domain.DetailStep, StepKind: "s"},
		Point: domain.ProbeEntry, Reason: domain.UnplacedFunctionMissing,
	}
	o := usecase.NewProbeOverrides(probefake.New(kcmProbes...).WithUnplaced(gone))
	editor, err := usecase.NewProbeEditor(o, noReload{})
	mustDo(t, err)
	wrong, wrongLine := addedProcessNext, addedSyncLine
	wrong.Function, wrongLine.Function = missing, missing
	mustDo(t, o.Set(ctx, wrong, src))
	mustDo(t, o.Set(ctx, wrongLine, src))

	reasons := func(build domain.BuildSource) map[domain.ProbeID]domain.UnplacedReason {
		listed, err := editor.List(ctx, kcm, build)
		mustDo(t, err)
		out := map[domain.ProbeID]domain.UnplacedReason{}
		for _, l := range listed {
			if l.Origin == usecase.ProbeAdded {
				out[l.Probe.ID] = l.Unplaced
			}
		}
		return out
	}
	other := src
	other.Commit = "b137b137b137b137b137b137b137b137b137b137"
	for name, tc := range map[string]struct {
		build domain.BuildSource
		want  map[domain.ProbeID]domain.UnplacedReason
	}{
		"same commit": {domain.BuildSource{Resolved: src}, map[domain.ProbeID]domain.UnplacedReason{
			wrong.ID: domain.UnplacedFunctionMissing, wrongLine.ID: domain.UnplacedFunctionMissing}},
		"another commit": {domain.BuildSource{Resolved: other}, map[domain.ProbeID]domain.UnplacedReason{
			wrong.ID: domain.UnplacedFunctionMissing, wrongLine.ID: ""}},
		"with an edit": {domain.BuildSource{Resolved: src, Edit: "edit-1"}, map[domain.ProbeID]domain.UnplacedReason{
			wrong.ID: "", wrongLine.ID: ""}},
	} {
		if got := reasons(tc.build); !maps.Equal(got, tc.want) {
			t.Errorf("%s: reasons = %v, want %v", name, got, tc.want)
		}
	}
	if ids := probeIDs(t, o, src); !slices.Contains(ids, wrong.ID) {
		t.Errorf("ProbesFor = %v, want it to keep %s for the tracer to check", ids, wrong.ID)
	}
}

// TestProbeOverridesUnplaced は、置けなかった組み込みの定義のうち、外したものと、同じ ID の足した定義で置き換えた
// ものは UnplacedFor に出さないことを確かめる。書いたときのバージョンでない行の定義は置き換えにならない。
func TestProbeOverridesUnplaced(t *testing.T) {
	ctx := testContext(t)
	src := deploymentHeader.Source
	unplaced := func(id domain.ProbeID, point domain.ProbePoint) domain.UnplacedProbe {
		return domain.UnplacedProbe{
			Probe: domain.Probe{ID: id, Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "s"},
			Point: point, Reason: domain.UnplacedFunctionMissing,
		}
	}
	base := probefake.New(kcmProbes...).WithUnplaced(
		unplaced("gone-removed", domain.ProbeEntry), unplaced("gone-replaced", domain.ProbeEntry),
		unplaced(addedSyncLine.ID, domain.ProbeLine), unplaced("gone-kept", domain.ProbeEntry),
	)
	o := usecase.NewProbeOverrides(base)
	mustDo(t, o.Remove(ctx, kcm, "gone-removed", src))
	mustDo(t, o.Remove(ctx, kcm, "gone-removed", src)) // もう外してある ID を外してもエラーにしない
	replacement := addedProcessNext
	replacement.ID = "gone-replaced"
	mustDo(t, o.Set(ctx, replacement, src))
	mustDo(t, o.Set(ctx, addedSyncLine, src))

	ids := func(src domain.ResolvedSource) []domain.ProbeID {
		got, err := o.UnplacedFor(ctx, kcm, src)
		mustDo(t, err)
		var out []domain.ProbeID
		for _, u := range got {
			out = append(out, u.Probe.ID)
		}
		return out
	}
	if got, want := ids(src), []domain.ProbeID{"gone-kept"}; !equalIDs(got, want) {
		t.Errorf("UnplacedFor = %v, want %v", got, want)
	}
	other := src
	other.Commit = "b137b137b137b137b137b137b137b137b137b137"
	if got, want := ids(other), []domain.ProbeID{addedSyncLine.ID, "gone-kept"}; !equalIDs(got, want) {
		t.Errorf("UnplacedFor at another commit = %v, want %v", got, want)
	}

	// 一覧には、置けた組み込みのあとに、置けなかった組み込みを理由と一緒に出す。外したものは Removed で出し、
	// 置き換えたものは出さない。
	listed, err := o.List(ctx, kcm, src)
	mustDo(t, err)
	var rows []string
	for _, l := range listed {
		if l.Unplaced != "" {
			rows = append(rows, fmt.Sprintf("%s %s removed=%v", l.Probe.ID, l.Unplaced, l.Removed))
		}
	}
	want := []string{"gone-removed function-missing removed=true", "gone-kept function-missing removed=false"}
	if !slices.Equal(rows, want) {
		t.Errorf("unplaced rows = %v, want %v", rows, want)
	}
	for _, l := range listed {
		if l.Missing {
			t.Errorf("%s is listed as missing, though it is an unplaced builtin", l.Probe.ID)
		}
	}
}

// TestProbeOverridesList は、足す・外す・戻す・置き換えると、ProbesFor と List がそれに合うことを確かめる。
func TestProbeOverridesList(t *testing.T) {
	ctx := testContext(t)
	src := deploymentHeader.Source
	o := usecase.NewProbeOverrides(probefake.New(kcmProbes...))

	mustDo(t, o.Set(ctx, addedProcessNext, src))
	mustDo(t, o.Remove(ctx, kcm, "kcm-lease-renew", domain.ResolvedSource{}))
	replaced := kcmProbes[1]
	replaced.Condition = `key == "default/web"`
	mustDo(t, o.Set(ctx, replaced, src))
	mustDo(t, o.Set(ctx, addedSyncLine, src))

	got := probeIDs(t, o, src)
	want := []domain.ProbeID{builtin.ProbeKCMWorkqueueAdd, builtin.ProbeKCMDeploymentSync, "kcm-process-next", "kcm-sync-line"}
	if !equalIDs(got, want) {
		t.Errorf("ProbesFor = %v, want %v", got, want)
	}
	probes, err := o.ProbesFor(ctx, kcm, src)
	mustDo(t, err)
	if probes[1].Condition != replaced.Condition {
		t.Errorf("replaced probe condition = %q, want %q", probes[1].Condition, replaced.Condition)
	}

	listed, err := o.List(ctx, kcm, src)
	mustDo(t, err)
	wantListed := []usecase.ListedProbe{
		{Probe: kcmProbes[0], Origin: usecase.ProbeBuiltin},
		{Probe: kcmProbes[2], Origin: usecase.ProbeBuiltin, Removed: true},
		{Probe: replaced, Origin: usecase.ProbeAdded, Replaces: true},
		{Probe: addedProcessNext, Origin: usecase.ProbeAdded},
		{Probe: addedSyncLine, Origin: usecase.ProbeAdded},
	}
	if len(listed) != len(wantListed) {
		t.Fatalf("List = %d probes, want %d: %+v", len(listed), len(wantListed), listed)
	}
	for i, w := range wantListed {
		l := listed[i]
		if l.Probe.ID != w.Probe.ID || l.Origin != w.Origin || l.Removed != w.Removed || l.Replaces != w.Replaces || l.Inactive != w.Inactive {
			t.Errorf("List[%d] = %s %s removed=%v replaces=%v inactive=%v, want %s %s removed=%v replaces=%v inactive=%v",
				i, l.Probe.ID, l.Origin, l.Removed, l.Replaces, l.Inactive, w.Probe.ID, w.Origin, w.Removed, w.Replaces, w.Inactive)
		}
	}

	// 行の定義は、書いたときと違うバージョンでは使わず、一覧では Inactive にする。置き換えた入口の定義はバージョンによらない。
	other := src
	other.Commit = "b137b137b137b137b137b137b137b137b137b137"
	if got := probeIDs(t, o, other); containsID(got, "kcm-sync-line") || !containsID(got, builtin.ProbeKCMDeploymentSync) {
		t.Errorf("ProbesFor at another commit = %v, want the line probe left out", got)
	}
	listed, err = o.List(ctx, kcm, other)
	mustDo(t, err)
	if l := listed[len(listed)-1]; l.Probe.ID != "kcm-sync-line" || !l.Inactive {
		t.Errorf("last listed at another commit = %s inactive=%v, want kcm-sync-line inactive", l.Probe.ID, l.Inactive)
	}

	// 戻すと組み込みの定義が出てくる。組み込みの代わりに足した定義を外すと、足した定義だけが消えて、組み込みの定義に戻る。
	mustDo(t, o.Restore(ctx, kcm, "kcm-lease-renew"))
	mustDo(t, o.Remove(ctx, kcm, builtin.ProbeKCMDeploymentSync, domain.ResolvedSource{}))
	probes, err = o.ProbesFor(ctx, kcm, src)
	mustDo(t, err)
	if i := slices.IndexFunc(probes, func(p domain.Probe) bool { return p.ID == builtin.ProbeKCMDeploymentSync }); i < 0 || probes[i].Condition != "" {
		t.Errorf("ProbesFor after removing the replacement = %+v, want the builtin definition back", probes)
	}
	// もう一度外すと、組み込みの定義を外す。
	mustDo(t, o.Remove(ctx, kcm, builtin.ProbeKCMDeploymentSync, src))
	if got := probeIDs(t, o, src); containsID(got, builtin.ProbeKCMDeploymentSync) || !containsID(got, "kcm-lease-renew") {
		t.Errorf("ProbesFor after removing the builtin definition = %v", got)
	}

	// 外した組み込みの代わりに足した定義を外すと、足す前と同じく、組み込みは外れたまま。
	replacement := domain.Probe{ID: builtin.ProbeKCMDeploymentSync, Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "s"}
	mustDo(t, o.Set(ctx, replacement, src))
	mustDo(t, o.Remove(ctx, kcm, replacement.ID, src))
	if got := probeIDs(t, o, src); containsID(got, builtin.ProbeKCMDeploymentSync) {
		t.Errorf("ProbesFor after removing the replacement of a removed definition = %v, want it still removed", got)
	}

	// ほかのコンポーネントには効かない。
	if got := probeIDs(t, o, src, "etcd"); len(got) != 0 {
		t.Errorf("ProbesFor(etcd) = %v, want none", got)
	}
}

func TestProbeOverridesErrors(t *testing.T) {
	ctx := testContext(t)
	o := usecase.NewProbeOverrides(probefake.New(kcmProbes...))
	bad := []domain.Probe{
		{},
		{ID: "x", Component: kcm, Function: "main.f", Detail: domain.DetailStep},
		{ID: "x", Component: kcm, Function: "main.f", Detail: "everything", StepKind: "k"},
		{ID: "x", Component: kcm, Function: "main.f x", Detail: domain.DetailStep, StepKind: "k"},
		{ID: "x", Component: kcm, Function: "main.f", File: "../a.go", Line: 1, Detail: domain.DetailStep, StepKind: "k"},
		{ID: "x", Component: kcm, Function: "main.f", Condition: "a ==", Detail: domain.DetailStep, StepKind: "k"},
	}
	for _, p := range bad {
		if err := o.Set(ctx, p, deploymentHeader.Source); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Set(%+v) = %v, want ErrInvalidArgument", p, err)
		}
	}
	noCommit := deploymentHeader.Source
	noCommit.Commit = ""
	if err := o.Set(ctx, addedSyncLine, noCommit); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Set of a line probe without a commit = %v, want ErrInvalidArgument", err)
	}
	if err := o.Remove(ctx, "", "x", domain.ResolvedSource{}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Remove without a component = %v, want ErrInvalidArgument", err)
	}
	// 一覧にない ID は外せず、一覧にも残らない（空白でつないだ ID を渡したスクリプトのエラーなどに気づけるように）。
	if err := o.Remove(ctx, kcm, "kcm-lease-renew kcm-deployment-sync", deploymentHeader.Source); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Remove of an unknown probe = %v, want ErrNotFound", err)
	}
	listed, err := o.List(ctx, kcm, deploymentHeader.Source)
	mustDo(t, err)
	if len(listed) != len(kcmProbes) {
		t.Errorf("List after removing an unknown probe = %+v, want only the builtin probes", listed)
	}
	if err := o.Restore(ctx, kcm, "kcm-lease-renew"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Restore of a probe that is not removed = %v, want ErrNotFound", err)
	}
	if got := probeIDs(t, o, deploymentHeader.Source); len(got) != len(kcmProbes) {
		t.Errorf("ProbesFor after failed changes = %v, want the builtin probes unchanged", got)
	}
}

// TestProbeEditorAppliesWhileRecording は、記録の途中に足した定義と外した定義が、プロセスを止めずにすぐ効くこと、
// 定義のなかったコンポーネントにアタッチすること、記録していないときは次の記録から効くことを確かめる。
func TestProbeEditorAppliesWhileRecording(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess, etcdProcess)
	s := newEditorSetup(t, fake)

	if _, err := s.tracing.Start(ctx, domain.TraceHeader{Source: deploymentHeader.Source}); err != nil {
		t.Fatal(err)
	}
	fake.Run(kcmProcess, tracerfake.Call{Function: fnProcessNext, Goroutine: 21})
	mustDo(t, s.editor.Set(ctx, addedProcessNext, domain.BuildSource{Resolved: deploymentHeader.Source}))
	mustDo(t, s.editor.Remove(ctx, kcm, builtin.ProbeKCMDeploymentSync, domain.BuildSource{}))
	mustDo(t, s.editor.Set(ctx, addedTxn, domain.BuildSource{Resolved: deploymentHeader.Source}))
	fake.Run(kcmProcess, tracerfake.Call{Function: fnProcessNext, Goroutine: 21})
	fake.Run(kcmProcess, syncDeployment("default/web"))
	fake.Run(kcmProcess, workqueueAdd("default/web"))
	fake.Run(etcdProcess, tracerfake.Call{Function: addedTxn.Function, Goroutine: 7})

	tr, err := s.tracing.Stop(ctx)
	mustDo(t, err)
	for kind, want := range map[string]int{"process-next": 1, "controller-sync": 0, "workqueue-add": 1, "etcd-txn": 1} {
		if got := len(stepIDs(t, tr, kind)); got != want {
			t.Errorf("%s steps = %d, want %d (steps %+v)", kind, got, want, tr.Steps)
		}
	}

	// 記録していないときに戻すと、次の記録から効く。
	mustDo(t, s.editor.Restore(ctx, kcm, builtin.ProbeKCMDeploymentSync))
	if _, err := s.tracing.Start(ctx, domain.TraceHeader{Source: deploymentHeader.Source}); err != nil {
		t.Fatal(err)
	}
	fake.Run(kcmProcess, syncDeployment("default/web"))
	tr, err = s.tracing.Stop(ctx)
	mustDo(t, err)
	if got := len(stepIDs(t, tr, "controller-sync")); got != 1 {
		t.Errorf("controller-sync steps in the next recording = %d, want 1", got)
	}
}

// TestProbeEditorKeepsChangeWhenNotApplied は、記録の途中への反映に失敗しても、変更は持ったまま
// ErrProbesNotApplied を返すことと、定義のエラーでは何も変えないことを確かめる。
func TestProbeEditorKeepsChangeWhenNotApplied(t *testing.T) {
	ctx := testContext(t)
	fake := tracerfake.New(kcmProcess)
	failing := &failingSetProbes{Tracer: fake}
	s := newEditorSetup(t, failing)

	if _, err := s.tracing.Start(ctx, domain.TraceHeader{Source: deploymentHeader.Source}); err != nil {
		t.Fatal(err)
	}
	failing.setFailing(true)
	if err := s.editor.Set(ctx, addedProcessNext, domain.BuildSource{Resolved: deploymentHeader.Source}); !errors.Is(err, usecase.ErrProbesNotApplied) {
		t.Errorf("Set while SetProbes fails = %v, want ErrProbesNotApplied", err)
	}
	if got := probeIDs(t, s.overrides, deploymentHeader.Source); !containsID(got, "kcm-process-next") {
		t.Errorf("ProbesFor after a failed apply = %v, want the added probe kept", got)
	}
	if err := s.editor.Set(ctx, domain.Probe{ID: "x"}, domain.BuildSource{Resolved: deploymentHeader.Source}); !errors.Is(err, domain.ErrInvalidArgument) || errors.Is(err, usecase.ErrProbesNotApplied) {
		t.Errorf("Set of an invalid probe = %v, want only ErrInvalidArgument", err)
	}
	// 次の変更で反映できれば、前の変更も一緒に効く。
	failing.setFailing(false)
	mustDo(t, s.editor.Remove(ctx, kcm, "kcm-lease-renew", domain.BuildSource{}))
	fake.Run(kcmProcess, tracerfake.Call{Function: fnProcessNext, Goroutine: 21})
	tr, err := s.tracing.Stop(ctx)
	mustDo(t, err)
	if got := len(stepIDs(t, tr, "process-next")); got != 1 {
		t.Errorf("process-next steps = %d, want 1", got)
	}

	if _, err := usecase.NewProbeEditor(nil, s.tracing); err == nil {
		t.Error("NewProbeEditor without overrides = nil, want an error")
	}
	if _, err := usecase.NewProbeEditor(s.overrides, nil); err == nil {
		t.Error("NewProbeEditor without a reloader = nil, want an error")
	}
}

type editorSetup struct {
	overrides *usecase.ProbeOverrides
	tracing   *usecase.Tracing
	editor    *usecase.ProbeEditor
}

func newEditorSetup(t *testing.T, tracer port.Tracer) editorSetup {
	t.Helper()
	overrides := usecase.NewProbeOverrides(probefake.New(kcmProbes...))
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: overrides, Rules: builtinRules(t), Store: storefake.New()})
	tracing, err := usecase.NewTracing(usecase.TracingConfig{
		Recorder: rec,
		Targets: fixedTargets{
			{Process: kcmProcess, Source: deploymentHeader.Source},
			{Process: etcdProcess, Source: deploymentHeader.Source},
		},
		QuietPeriod: time.Hour, MaxDuration: time.Hour, RestartGrace: testRestartGrace,
		Now: func() time.Time { return deploymentHeader.StartedAt },
	})
	if err != nil {
		t.Fatal(err)
	}
	editor, err := usecase.NewProbeEditor(overrides, tracing)
	if err != nil {
		t.Fatal(err)
	}
	return editorSetup{overrides: overrides, tracing: tracing, editor: editor}
}

// failingSetProbes は、setFailing(true) のあいだ、アタッチしたセッションの SetProbes を失敗させる。アタッチは通す。
type failingSetProbes struct {
	port.Tracer
	mu      sync.Mutex
	failing bool
}

func (f *failingSetProbes) setFailing(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failing = v
}

func (f *failingSetProbes) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	s, err := f.Tracer.Attach(ctx, p)
	if err != nil {
		return nil, err
	}
	return failingSession{TraceSession: s, f: f}, nil
}

type failingSession struct {
	port.TraceSession
	f *failingSetProbes
}

func (s failingSession) SetProbes(ctx context.Context, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	s.f.mu.Lock()
	failing := s.f.failing
	s.f.mu.Unlock()
	if failing {
		return nil, errors.New("probes refused")
	}
	return s.TraceSession.SetProbes(ctx, probes)
}

func probeIDs(t *testing.T, c port.ProbeCatalog, src domain.ResolvedSource, component ...domain.ComponentName) []domain.ProbeID {
	t.Helper()
	comp := kcm
	if len(component) > 0 {
		comp = component[0]
	}
	probes, err := c.ProbesFor(testContext(t), comp, src)
	mustDo(t, err)
	out := make([]domain.ProbeID, 0, len(probes))
	for _, p := range probes {
		out = append(out, p.ID)
	}
	return out
}

func containsID(ids []domain.ProbeID, id domain.ProbeID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func equalIDs(a, b []domain.ProbeID) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
