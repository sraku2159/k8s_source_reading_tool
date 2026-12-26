package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"

	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	publisherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourceeditsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	plFile  = "pkg/controller/deployment/sync.go"
	plOther = "pkg/controller/deployment/rollback.go"
	plFunc  = "k8s.io/kubernetes/pkg/controller/deployment.sync"
	// plCommit は、コミットの plFile の中身。4行目が a()、5行目が b()。
	plCommit = "package deployment\n\nfunc sync() {\n\ta()\n\tb()\n}\n"
	// plEdited は、3行目に1行足し、b() を c() に書き換えた中身。a() は5行目になり、b() の行はなくなる。
	plEdited = "package deployment\n\n// added in the reading screen\nfunc sync() {\n\ta()\n\tc()\n}\n"
)

var (
	plKCM = domain.Process{Component: kcm, PID: 300, BinaryPath: "/bin/kube-controller-manager"}
	// plProbes は、plFile の a() と b() の行（コミットの行）、ほかのファイルの行、関数の入口を観測する。
	plProbes = []domain.Probe{
		{ID: "line-a", Component: kcm, Function: plFunc, File: plFile, Line: 4, StepKind: "line-a"},
		{ID: "line-b", Component: kcm, Function: plFunc, File: plFile, Line: 5, StepKind: "line-b"},
		{ID: "line-other", Component: kcm, Function: plFunc, File: plOther, Line: 7, StepKind: "line-other"},
		{ID: "entry", Component: kcm, Function: plFunc, StepKind: "entry"},
	}
)

// editedTarget は、plFile を plEdited に書き換えのバージョンを保存先に残し、そのバージョンを重ねてビルドした kube-controller-manager
// の Target と、行を移す EditedProbeLines を返す。
func editedTarget(t *testing.T) (usecase.Target, *usecase.EditedProbeLines) {
	t.Helper()
	repo := sourcefetcherfake.New(viewRemote, viewRemote)
	repo.Commit(domain.Commit{Hash: viewCommitA, Subject: "a"}, map[string]string{plFile: plCommit, plOther: "package deployment\n"}, "v1.0.0")
	edits := sourceeditsfake.New()
	id, err := edits.Save(t.Context(), domain.EditVersion{
		Source: "kubernetes", Commit: viewCommitA,
		Files:  []domain.EditedFile{{Path: plFile, Content: []byte(plEdited)}},
		Author: domain.EditByHuman,
	})
	if err != nil {
		t.Fatal(err)
	}
	lines, err := usecase.NewEditedProbeLines(edits, sourcebrowserfake.New(repo))
	if err != nil {
		t.Fatal(err)
	}
	src := builtFrom(kcm, viewCommitA, viewDirA, false).Source.Build.Resolved
	return usecase.Target{Process: plKCM, Source: src, Edit: id}, lines
}

// TestRecordMovesProbeLinesToTheEditedVersion は、書き換えのバージョンを重ねてビルドしたプロセスで、行の観測をコミットの
// 行からバージョンの中身の行に移して付け、バージョンで書き換えた行の観測は付けないことを確かめる。
func TestRecordMovesProbeLinesToTheEditedVersion(t *testing.T) {
	ctx := t.Context()
	target, lines := editedTarget(t)
	tracer := tracerfake.New(plKCM)
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(plProbes...), Store: storefake.New(), EditedLines: lines})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{target})
	if err != nil {
		t.Fatal(err)
	}
	// バージョンのバイナリはバージョンの中身の行で動く: a() は5行目、c() は6行目。コミットの4行目と5行目は通らない。
	tracer.Run(plKCM, tracerfake.Call{Function: plFunc, Goroutine: 1, Lines: []tracerfake.Line{
		{File: plFile, Line: 5}, {File: plFile, Line: 6}, {File: plOther, Line: 7},
	}})
	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, s := range tr.Steps {
		kinds = append(kinds, s.Kind)
	}
	if want := []string{"entry", "line-a", "line-other"}; !slices.Equal(kinds, want) {
		t.Errorf("steps = %q, want %q", kinds, want)
	}
	for _, s := range tr.Steps {
		if s.Kind == "line-a" && (s.Stack[0].File != plFile || s.Stack[0].Line != 5) {
			t.Errorf("line-a at %s:%d, want %s:5 (the line in the edited version)", s.Stack[0].File, s.Stack[0].Line, plFile)
		}
	}
}

// TestRecordWithoutEditedLinesKeepsCommitLines は、EditedLines を渡さなければ、これまでどおりコミットの行で付けることを
// 確かめる（バージョンで行がずれたファイルでは違う行に付く）。
func TestRecordWithoutEditedLinesKeepsCommitLines(t *testing.T) {
	ctx := t.Context()
	target, _ := editedTarget(t)
	tracer := tracerfake.New(plKCM)
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(plProbes...), Store: storefake.New()})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{target})
	if err != nil {
		t.Fatal(err)
	}
	tracer.Run(plKCM, tracerfake.Call{Function: plFunc, Goroutine: 1, Lines: []tracerfake.Line{{File: plFile, Line: 5}}})
	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Steps) != 2 || tr.Steps[1].Kind != "line-b" {
		t.Errorf("steps = %+v, want entry and line-b", tr.Steps)
	}
}

// TestRecordFailsWhenTheEditCannotBeRead は、バージョンを保存先から読めないとき、違う行に観測を付けずに記録を始めないことを
// 確かめる。
func TestRecordFailsWhenTheEditCannotBeRead(t *testing.T) {
	target, lines := editedTarget(t)
	target.Edit = "missing"
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracerfake.New(plKCM), Probes: probefake.New(plProbes...), Store: storefake.New(), EditedLines: lines})
	if _, err := rec.Start(t.Context(), deploymentHeader, []usecase.Target{target}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Start: err = %v, want ErrNotFound", err)
	}
}

// TestBreakpointsOverlapInTheEditedVersion は、書き換えのバージョンを重ねてビルドしたプロセスで、ブレークポイントの行（バージョンの
// 中身の行）と観測する箇所の行を、バージョンの中身の行で比べることを確かめる。
func TestBreakpointsOverlapInTheEditedVersion(t *testing.T) {
	ctx := t.Context()
	target, lines := editedTarget(t)
	target.Process = bpKCM
	publisher := publisherfake.New()
	b, err := usecase.NewBreakpoints(usecase.BreakpointsConfig{
		Debugger: debuggerfake.New(bpKCM), Targets: fixedTargets{target}, Events: publisher,
		Probes: probefake.New(plProbes...), EditedLines: lines,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close(context.Background()) })
	for _, c := range []struct {
		line int
		want []domain.ProbeID
	}{
		{5, []domain.ProbeID{"line-a"}}, // コミットの4行目の観測が、バージョンでは5行目にある
		{4, nil},                        // バージョンの4行目は func sync() の行
		{6, nil},                        // c() の行。b() の観測は外れる
	} {
		info, err := b.Set(ctx, kcm, domain.Location{File: plFile, Line: c.line})
		if err != nil {
			t.Fatalf("Set line %d: %v", c.line, err)
		}
		if !slices.Equal(info.Overlaps, c.want) {
			t.Errorf("Set line %d: Overlaps = %v, want %v", c.line, info.Overlaps, c.want)
		}
	}
}

// noReload は、記録の途中への反映をしない usecase.ProbeReloader。
type noReload struct{}

func (noReload) ReloadProbes(context.Context) error { return nil }

// TestProbeEditorTakesLinesOfTheEditedVersion は、書き換えのバージョンを重ねてビルドしたコンポーネントで、読む画面（バージョンの中身の
// 行）から足した行の観測を、コミットの行に戻して持ち、記録では同じバージョンの中身の行に付けることを確かめる。一覧も
// バージョンの中身の行で返す。
func TestProbeEditorTakesLinesOfTheEditedVersion(t *testing.T) {
	ctx := t.Context()
	target, lines := editedTarget(t)
	overrides := usecase.NewProbeOverrides(probefake.New(plProbes[0], plProbes[1]))
	editor, err := usecase.NewProbeEditor(overrides, noReload{}, usecase.WithProbeEditorEditedLines(lines))
	if err != nil {
		t.Fatal(err)
	}
	build := domain.BuildSource{Resolved: target.Source, Edit: target.Edit}
	// バージョンの7行目（}）。コミットでは6行目。
	added := domain.Probe{ID: "added-close", Component: kcm, Function: plFunc, File: plFile, Line: 7, Detail: domain.DetailStep, StepKind: "added-close"}
	if err := editor.Set(ctx, added, build); err != nil {
		t.Fatal(err)
	}
	// バージョンで書き換えた行（c()）と足した行（コメント）には足せない。
	for _, line := range []int{6, 3} {
		p := added
		p.ID, p.Line = domain.ProbeID("rewritten-"+string(rune('0'+line))), line
		if err := editor.Set(ctx, p, build); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Set on version line %d: err = %v, want ErrInvalidArgument", line, err)
		}
	}

	listed, err := editor.List(ctx, kcm, build)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range listed {
		got = append(got, string(l.Probe.ID)+":"+strconv.Itoa(l.Probe.Line)+":"+strconv.FormatBool(l.NotInEdit))
	}
	// line-b はバージョンで書き換えた行にあるので、行を 0 にし、NotInEdit を付けて返す。
	if want := []string{"line-a:5:false", "line-b:0:true", "added-close:7:false"}; !slices.Equal(got, want) {
		t.Errorf("List = %q, want %q (lines of the edited version)", got, want)
	}
	// 一覧の line-b を直して送り返しても、別の行に付かない。
	for _, l := range listed {
		if l.Probe.ID == "line-b" {
			if err := editor.Set(ctx, l.Probe, build); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Set of line-b from the list: err = %v, want ErrInvalidArgument", err)
			}
		}
	}
	// バージョンを重ねずにビルドしたときは、コミットの行で返す。
	listed, err = editor.List(ctx, kcm, domain.BuildSource{Resolved: target.Source})
	if err != nil {
		t.Fatal(err)
	}
	got = got[:0]
	for _, l := range listed {
		got = append(got, string(l.Probe.ID)+":"+strconv.Itoa(l.Probe.Line)+":"+strconv.FormatBool(l.NotInEdit))
	}
	if want := []string{"line-a:4:false", "line-b:5:false", "added-close:6:false"}; !slices.Equal(got, want) {
		t.Errorf("List without the edit = %q, want %q (lines of the commit)", got, want)
	}

	tracer := tracerfake.New(plKCM)
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: overrides, Store: storefake.New(), EditedLines: lines})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{target})
	if err != nil {
		t.Fatal(err)
	}
	tracer.Run(plKCM, tracerfake.Call{Function: plFunc, Goroutine: 1, Lines: []tracerfake.Line{{File: plFile, Line: 7}}})
	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Steps) != 1 || tr.Steps[0].Kind != "added-close" || tr.Steps[0].Stack[0].Line != 7 {
		t.Errorf("steps = %+v, want one added-close step on version line 7", tr.Steps)
	}
}
