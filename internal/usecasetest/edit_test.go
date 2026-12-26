package usecasetest_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	sourceeditsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// editedKCM は、kube-controller-manager のソースコードを模したファイルを書き換えた中身。
const editedKCM = "package app // kaidoku: edited in the reading screen\n"

// saveKCMEdit は、kubernetes のソースの commit で kcmSource を editedKCM に書き換えのバージョンを残し、その ID を返す。
func saveKCMEdit(t *testing.T, edits *sourceeditsfake.Edits, commit string) domain.EditVersionID {
	t.Helper()
	id, err := edits.Save(testContext(t), domain.EditVersion{
		Source: sourcecatalogfake.SourceKubernetes,
		Commit: commit,
		Files:  []domain.EditedFile{{Path: kcmSource, Content: []byte(editedKCM)}},
		Author: domain.EditByHuman,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	return id
}

// processOf は、Targets から name のプロセスを返す。なければ空。
func (h *harness) processOf(name domain.ComponentName) domain.Process {
	for _, tg := range h.cluster.Targets() {
		if tg.Process.Component == name {
			return tg.Process
		}
	}
	return domain.Process{}
}

// TestRebuildEditedOverlaysTheVersion は、書き換えのバージョンを重ねてビルドし直すと、バージョンを書き出したファイルを元の
// ファイルに重ねる -overlay の JSON がビルドに渡り、Sources がそのバージョンを示すことを確かめる
// （docs/decisions/0029-source-edit-versions.md）。バージョンはそのコンポーネントにだけ重ね、Rebuild と Start では外れる。
func TestRebuildEditedOverlaysTheVersion(t *testing.T) {
	edits := &sourceeditsfake.Edits{}
	h := newHarness(t, withEdits(edits))
	ctx := testContext(t)
	src, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	id := saveKCMEdit(t, edits, src.Resolved.Commit)

	stopRelay := h.relay(ctx)
	p, err := h.cluster.RebuildEdited(ctx, kcm, domain.Settings{}, id)
	if err != nil {
		t.Fatalf("RebuildEdited: %v", err)
	}
	if p.Component != kcm || p.PID <= 0 {
		t.Errorf("RebuildEdited returned %+v", p)
	}
	plans := h.observed.planList(kcm)
	got := plans[len(plans)-1].Source
	wantOverlay := filepath.Join(h.workDir, "edits", string(id), "overlay.json")
	if got.Edit != id || got.Overlay != wantOverlay || got.Dir != src.Dir {
		t.Errorf("built from edit %q, overlay %q, dir %q; want %q, %q, %q", got.Edit, got.Overlay, got.Dir, id, wantOverlay, src.Dir)
	}
	raw, err := os.ReadFile(wantOverlay)
	if err != nil {
		t.Fatalf("read the overlay: %v", err)
	}
	var overlay struct{ Replace map[string]string }
	if err := json.Unmarshal(raw, &overlay); err != nil {
		t.Fatalf("parse the overlay %s: %v", raw, err)
	}
	original := filepath.Join(src.Dir, filepath.FromSlash(kcmSource))
	if len(overlay.Replace) != 1 || overlay.Replace[original] == "" {
		t.Fatalf("overlay replaces %v, want only %s", overlay.Replace, original)
	}
	if b, err := os.ReadFile(overlay.Replace[original]); err != nil || string(b) != editedKCM {
		t.Errorf("overlay file has %q (%v), want %q", b, err, editedKCM)
	}
	// 元のファイルは書き換えない。
	if b, err := os.ReadFile(original); err != nil || string(b) == editedKCM {
		t.Errorf("the original file has %q (%v), want it unchanged", b, err)
	}
	h.expectAll(ctx, domain.StateRunning)
	if err := stopRelay(); err != nil {
		t.Fatalf("relay: %v", err)
	}
	// 起動し直したことを知らせる最後の状態の変化は、バージョンを載せる（全体図にバージョンを出すため）。
	if last := lastComponentState(h, kcm); last.Edit != string(id) {
		t.Errorf("the last component state of %q has edit %q, want %q", kcm, last.Edit, id)
	}

	// Sources は、kube-controller-manager の行にだけバージョンを示す。
	for _, s := range h.cluster.Sources() {
		want := domain.EditVersionID("")
		if s.Component == kcm {
			want = id
		}
		if s.Source.Build.Edit != want {
			t.Errorf("Sources shows edit %q for %q, want %q", s.Source.Build.Edit, s.Component, want)
		}
	}
	// Targets も、追跡するプロセスのビルドに重ねたバージョンを示す（トレースの見出しに残すため）。
	expectTargetEdit(t, h, id)
	// Status も示す（画面がビルドし直すときに今のバージョンを引き継ぐため）。
	expectStatusEdit(t, h, id)

	// Rebuild はバージョンを重ねない。
	stopRelay = h.relay(ctx)
	if _, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{}); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	h.expectAll(ctx, domain.StateRunning)
	if err := stopRelay(); err != nil {
		t.Fatalf("relay: %v", err)
	}
	if last := lastComponentState(h, kcm); last.Edit != "" {
		t.Errorf("after Rebuild, the last component state of %q has edit %q, want none", kcm, last.Edit)
	}
	plans = h.observed.planList(kcm)
	if last := plans[len(plans)-1].Source; last.Edit != "" || last.Overlay != "" {
		t.Errorf("Rebuild built from edit %q, overlay %q, want none", last.Edit, last.Overlay)
	}
	if got := h.view(kcm).Build; got.Edit != "" {
		t.Errorf("after Rebuild, Sources shows edit %q for %q, want none", got.Edit, kcm)
	}
	expectTargetEdit(t, h, "")
	expectStatusEdit(t, h, "")

	// Start もソースを用意し直し、バージョンを重ねずにビルドし直す。
	if _, err := h.cluster.RebuildEdited(ctx, kcm, domain.Settings{}, id); err != nil {
		t.Fatalf("RebuildEdited again: %v", err)
	}
	if err := h.cluster.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	before := h.observed.buildCount(kcm)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start again: %v", err)
	}
	plans = h.observed.planList(kcm)
	if len(plans) != before+1 {
		t.Fatalf("Start built %q %d times, want once", kcm, len(plans)-before)
	}
	if last := plans[len(plans)-1].Source; last.Edit != "" {
		t.Errorf("Start built from edit %q, want none", last.Edit)
	}
	if got := h.view(kcm).Build; got.Edit != "" {
		t.Errorf("after Start, Sources shows edit %q for %q, want none", got.Edit, kcm)
	}
}

// TestRebuildEditedRejects は、書き換えのバージョンでビルドし直せないときに、ビルドせず、前のプロセスと Sources を
// そのまま残すことを確かめる。
func TestRebuildEditedRejects(t *testing.T) {
	ctx := testContext(t)

	t.Run("without a store", func(t *testing.T) {
		h := newHarness(t)
		if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
			t.Fatalf("Start: %v", err)
		}
		id := domain.NewEditVersionID(sourcecatalogfake.SourceKubernetes, commit137, nil)
		if _, err := h.cluster.RebuildEdited(ctx, kcm, domain.Settings{}, id); !errors.Is(err, domain.ErrNotReady) {
			t.Errorf("got %v, want ErrNotReady", err)
		}
	})

	edits := &sourceeditsfake.Edits{}
	h := newHarness(t, withEdits(edits))
	if _, err := h.cluster.RebuildEdited(ctx, kcm, domain.Settings{}, saveKCMEdit(t, edits, commit137)); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("before Start: got %v, want ErrNotReady", err)
	}
	src, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	otherCommit := saveKCMEdit(t, edits, src.Resolved.Commit+"0")
	otherSource, err := edits.Save(ctx, domain.EditVersion{
		Source: sourcecatalogfake.SourceEtcd,
		Commit: src.Resolved.Commit,
		Files:  []domain.EditedFile{{Path: etcdSource, Content: []byte("edited")}},
		Author: domain.EditByAgent,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	before := h.processOf(kcm)
	builds := h.observed.buildCount(kcm)
	for _, c := range []struct {
		name string
		edit domain.EditVersionID
		want error
	}{
		{"no version", "", domain.ErrInvalidArgument},
		{"unknown version", domain.NewEditVersionID(sourcecatalogfake.SourceKubernetes, src.Resolved.Commit, nil), domain.ErrNotFound},
		{"version of another commit", otherCommit, domain.ErrInvalidArgument},
		{"version of another source", otherSource, domain.ErrInvalidArgument},
	} {
		if _, err := h.cluster.RebuildEdited(ctx, kcm, domain.Settings{}, c.edit); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
	if n := h.observed.buildCount(kcm); n != builds {
		t.Errorf("%q was built %d more times, want none", kcm, n-builds)
	}
	if after := h.processOf(kcm); after != before {
		t.Errorf("%q is %+v, want the previous process %+v", kcm, after, before)
	}
	if got := h.view(kcm).Build; got.Edit != "" {
		t.Errorf("Sources shows edit %q for %q, want none", got.Edit, kcm)
	}
}

// TestRebuildEditedBuildFailureKeepsTheRunningProcess は、バージョンを重ねたビルドに失敗したら、前のプロセスと Sources と
// settings をそのまま残し、そのあとの Rebuild はバージョンを重ねずにビルドすることを確かめる。知らないコンポーネントには
// domain.ErrNotFound を返す。
func TestRebuildEditedBuildFailureKeepsTheRunningProcess(t *testing.T) {
	edits := &sourceeditsfake.Edits{}
	h := newHarness(t, withEdits(edits), failBuildWhen(kcm, func(src domain.BuildSource) bool { return src.Edit != "" }))
	ctx := testContext(t)
	src, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	id := saveKCMEdit(t, edits, src.Resolved.Commit)
	if _, err := h.cluster.RebuildEdited(ctx, "kaidoku-unknown", domain.Settings{}, id); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown component: got %v, want ErrNotFound", err)
	}
	before := h.processOf(kcm)
	settings := domain.Settings{Flags: map[string]string{"concurrent-deployment-syncs": "10"}}
	if _, err := h.cluster.RebuildEdited(ctx, kcm, settings, id); err == nil {
		t.Fatal("RebuildEdited succeeded, want the build to fail")
	}
	if after := h.processOf(kcm); after != before {
		t.Errorf("%q is %+v, want the previous process %+v", kcm, after, before)
	}
	if got := h.view(kcm).Build; got.Edit != "" {
		t.Errorf("Sources shows edit %q for %q, want none", got.Edit, kcm)
	}
	if got := h.cluster.ComponentSettings(kcm); !noFlags(got) {
		t.Errorf("%q keeps settings %+v, want the default settings", kcm, got)
	}
	expectStatusEdit(t, h, "")
	if _, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{}); err != nil {
		t.Fatalf("Rebuild after the failure: %v", err)
	}
	plans := h.observed.planList(kcm)
	if last := plans[len(plans)-1].Source; last.Edit != "" {
		t.Errorf("Rebuild built from edit %q, want none", last.Edit)
	}
}

// lastComponentState は、name の最後の状態の変化のイベントを返す。
func lastComponentState(h *harness, name domain.ComponentName) usecase.ComponentStateEvent {
	h.t.Helper()
	var last usecase.ComponentStateEvent
	found := false
	for _, e := range h.componentStates() {
		if e.Component == string(name) {
			last, found = e, true
		}
	}
	if !found {
		h.t.Fatalf("no component state event of %q", name)
	}
	return last
}

// expectStatusEdit は、Status が kube-controller-manager の状態にだけバージョン want を示すことを確かめる。
func expectStatusEdit(t *testing.T, h *harness, want domain.EditVersionID) {
	t.Helper()
	states, err := h.cluster.Status(t.Context())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	found := false
	for _, s := range states {
		w := ""
		if s.Component == string(kcm) {
			w, found = string(want), true
		}
		if s.Edit != w {
			t.Errorf("Status: got edit %q for %q, want %q", s.Edit, s.Component, w)
		}
	}
	if !found {
		t.Errorf("Status has no %q", kcm)
	}
}

// expectTargetEdit は、Targets が kube-controller-manager のプロセスにだけバージョン want を示すことを確かめる。
func expectTargetEdit(t *testing.T, h *harness, want domain.EditVersionID) {
	t.Helper()
	found := false
	for _, target := range h.cluster.Targets() {
		w := domain.EditVersionID("")
		if target.Process.Component == kcm {
			w, found = want, true
		}
		if target.Edit != w {
			t.Errorf("Targets: got edit %q for %q, want %q", target.Edit, target.Process.Component, w)
		}
	}
	if !found {
		t.Errorf("Targets has no %q", kcm)
	}
}
