package usecasetest_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourceeditsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const editorMainOriginal = "package main\n\nfunc main() {\n\tcommand.Run()\n}\n"

// sourceEditorSetup は newEditor の任意の設定。
type sourceEditorSetup struct {
	// wrapBrowser と wrapEdits は、SourceEditor に渡す SourceBrowser と SourceEdits を差し替える。
	wrapBrowser func(port.SourceBrowser) port.SourceBrowser
	wrapEdits   func(port.SourceEdits) port.SourceEdits
	// dirty は、kube-apiserver をコミットしていない変更のある作業ツリーからビルドしたことにする。
	dirty bool
}

// newEditor は、viewCommitA の参照先で kube-apiserver をビルドした行を持つ SourceEditor を返す。
func newEditor(t *testing.T, store *sourceeditsfake.Edits, s sourceEditorSetup) *usecase.SourceEditor {
	t.Helper()
	repo := sourcefetcherfake.New(viewRemote, viewRemote)
	repo.Commit(domain.Commit{Hash: viewCommitA, Subject: "a"}, map[string]string{
		viewMainFile:  editorMainOriginal,
		viewOtherFile: "package rest\n\ntype RESTCreateStrategy interface{}\n",
	}, "v1.0.0")
	sources := &sourceList{}
	sources.set(builtFrom("kube-apiserver", viewCommitA, viewDirA, s.dirty))
	var browser port.SourceBrowser = sourcebrowserfake.New(repo)
	if s.wrapBrowser != nil {
		browser = s.wrapBrowser(browser)
	}
	var edits port.SourceEdits = store
	if s.wrapEdits != nil {
		edits = s.wrapEdits(edits)
	}
	editor, err := usecase.NewSourceEditor(sources, browser, edits)
	if err != nil {
		t.Fatalf("NewSourceEditor: %v", err)
	}
	return editor
}

// filesOf は、バージョンのファイルをパスから中身への map にする。
func filesOf(v domain.EditVersion) map[string]string {
	out := map[string]string{}
	for _, f := range v.Files {
		out[f.Path] = string(f.Content)
	}
	return out
}

func saveEdit(t *testing.T, editor *usecase.SourceEditor, req usecase.EditRequest) domain.EditVersionID {
	t.Helper()
	id, err := editor.Save(t.Context(), req)
	if err != nil {
		t.Fatalf("Save(%s): %v", req.Path, err)
	}
	return id
}

// TestSourceEditorSavesVersions は、ファイル1つの書き換えごとに、もとのバージョンのファイルを引き継いだバージョンを残すことを確かめる。
func TestSourceEditorSavesVersions(t *testing.T) {
	ctx := t.Context()
	store := sourceeditsfake.New()
	editor := newEditor(t, store, sourceEditorSetup{})

	first := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Path: "./" + viewMainFile,
		Content: []byte(viewEditedMain), Author: domain.EditByHuman, Note: "log"})
	v, err := editor.Get(ctx, first)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if v.Source != "kubernetes" || v.Commit != viewCommitA || v.Parent != "" || v.Author != domain.EditByHuman || v.Note != "log" {
		t.Errorf("first version: got source %q commit %q parent %q author %q note %q", v.Source, v.Commit, v.Parent, v.Author, v.Note)
	}
	if want := map[string]string{viewMainFile: viewEditedMain}; !maps.Equal(filesOf(v), want) {
		t.Errorf("first version files: got %v, want %v", filesOf(v), want)
	}

	// バージョンで足すファイルは、中身が空でも残す（コミットにないので、元に戻したことにはならない）。
	second := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Base: first, Path: viewAddedFile,
		Content: nil, Author: domain.EditByAgent})
	v, err = editor.Get(ctx, second)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if v.Parent != first || v.Author != domain.EditByAgent {
		t.Errorf("second version: got parent %q author %q, want %q %q", v.Parent, v.Author, first, domain.EditByAgent)
	}
	if want := map[string]string{viewMainFile: viewEditedMain, viewAddedFile: ""}; !maps.Equal(filesOf(v), want) {
		t.Errorf("second version files: got %v, want %v", filesOf(v), want)
	}

	// バージョンにあるファイルを書き換え直すと、そのファイルだけを置き換える。
	rewritten := "package main\n\nfunc main() {}\n"
	third := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Base: second, Path: viewMainFile,
		Content: []byte(rewritten), Author: domain.EditByHuman})
	v, err = editor.Get(ctx, third)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if want := map[string]string{viewMainFile: rewritten, viewAddedFile: ""}; !maps.Equal(filesOf(v), want) {
		t.Errorf("third version files: got %v, want %v", filesOf(v), want)
	}

	list, err := editor.List(ctx, "kube-apiserver")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	ids := make([]domain.EditVersionID, len(list))
	for i, l := range list {
		ids[i] = l.ID
	}
	if want := []domain.EditVersionID{third, second, first}; !slices.Equal(ids, want) {
		t.Errorf("List: got %v, want %v", ids, want)
	}
}

// TestSourceEditorRevertsToTheCommit は、コミットと同じ中身に戻したファイルをバージョンから外し、どのファイルも書き換えて
// いなければバージョンを残さずに空の ID を返すことを確かめる。
func TestSourceEditorRevertsToTheCommit(t *testing.T) {
	ctx := t.Context()
	store := sourceeditsfake.New()
	editor := newEditor(t, store, sourceEditorSetup{})

	only := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Path: viewMainFile,
		Content: []byte(viewEditedMain), Author: domain.EditByHuman})
	reverted := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Base: only, Path: viewMainFile,
		Content: []byte(editorMainOriginal), Author: domain.EditByHuman})
	if reverted != "" {
		t.Errorf("reverting the only file: got %q, want an empty ID", reverted)
	}
	if list, err := editor.List(ctx, "kube-apiserver"); err != nil || len(list) != 1 {
		t.Errorf("List after reverting the only file: got %d versions, %v; want only the first", len(list), err)
	}
	if id := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Path: viewMainFile,
		Content: []byte(editorMainOriginal), Author: domain.EditByHuman}); id != "" {
		t.Errorf("saving the commit's content without a base: got %q, want an empty ID", id)
	}

	both := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Base: only, Path: viewAddedFile,
		Content: []byte(viewAddedBody), Author: domain.EditByHuman})
	left := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Base: both, Path: viewMainFile,
		Content: []byte(editorMainOriginal), Author: domain.EditByHuman})
	v, err := editor.Get(ctx, left)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if want := map[string]string{viewAddedFile: viewAddedBody}; !maps.Equal(filesOf(v), want) || v.Parent != both {
		t.Errorf("reverting one of two files: got files %v parent %q, want %v %q", filesOf(v), v.Parent, want, both)
	}
}

// TestSourceEditorErrors は、書き換えを受けられないときのエラーを確かめる。
func TestSourceEditorErrors(t *testing.T) {
	ctx := t.Context()
	store := sourceeditsfake.New()
	editor := newEditor(t, store, sourceEditorSetup{wrapBrowser: func(b port.SourceBrowser) port.SourceBrowser {
		return brokenBrowser{SourceBrowser: b, path: viewOtherFile}
	}})
	other, err := store.Save(ctx, domain.EditVersion{Source: "kubernetes", Commit: viewCommitB, Author: domain.EditByHuman,
		Files: []domain.EditedFile{{Path: viewMainFile, Content: []byte("package main\n")}}})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	otherSource, err := store.Save(ctx, domain.EditVersion{Source: "etcd", Commit: viewCommitA, Author: domain.EditByHuman,
		Files: []domain.EditedFile{{Path: viewMainFile, Content: []byte("package main\n")}}})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	ok := usecase.EditRequest{Component: "kube-apiserver", Path: viewMainFile, Content: []byte(viewEditedMain), Author: domain.EditByHuman}
	with := func(change func(*usecase.EditRequest)) usecase.EditRequest {
		r := ok
		change(&r)
		return r
	}
	tests := []struct {
		name string
		req  usecase.EditRequest
		want error
	}{
		{"component not built", with(func(r *usecase.EditRequest) { r.Component = "kube-scheduler" }), domain.ErrNotFound},
		{"path outside the repository", with(func(r *usecase.EditRequest) { r.Path = "../etc/passwd" }), domain.ErrInvalidPath},
		{"absolute path", with(func(r *usecase.EditRequest) { r.Path = viewDirA + "/" + viewMainFile }), domain.ErrInvalidPath},
		{"no author", with(func(r *usecase.EditRequest) { r.Author = "" }), domain.ErrInvalidArgument},
		{"unknown base", with(func(r *usecase.EditRequest) { r.Base = "0000" }), domain.ErrNotFound},
		{"base for another commit", with(func(r *usecase.EditRequest) { r.Base = other }), domain.ErrInvalidArgument},
		{"base for another source", with(func(r *usecase.EditRequest) { r.Base = otherSource }), domain.ErrInvalidArgument},
		{"cannot read the original", with(func(r *usecase.EditRequest) { r.Path = viewOtherFile }), errBroken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if id, err := editor.Save(ctx, tt.req); !errors.Is(err, tt.want) || id != "" {
				t.Errorf("Save: got %q, %v; want %v", id, err, tt.want)
			}
		})
	}
	failing := newEditor(t, store, sourceEditorSetup{wrapEdits: func(e port.SourceEdits) port.SourceEdits { return failingSave{e} }})
	if id, err := failing.Save(ctx, ok); !errors.Is(err, errBroken) || id != "" {
		t.Errorf("Save when the store fails: got %q, %v; want errBroken", id, err)
	}
	if list, err := store.List(ctx, "kubernetes"); err != nil || len(list) != 1 {
		t.Errorf("store after the errors: got %d versions, %v; want only the one for another commit", len(list), err)
	}
	if _, err := editor.List(ctx, "kube-scheduler"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("List of a component not built: got %v, want ErrNotFound", err)
	}
	if _, err := editor.Get(ctx, "0000"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Get of an unknown version: got %v, want ErrNotFound", err)
	}
	if _, err := usecase.NewSourceEditor(&sourceList{}, nil, store); err == nil {
		t.Error("NewSourceEditor without a browser: got no error")
	}
}

// failingSave は、Save だけが失敗する SourceEdits。
type failingSave struct{ port.SourceEdits }

func (failingSave) Save(context.Context, domain.EditVersion) (domain.EditVersionID, error) {
	return "", errBroken
}

// TestSourceEditorSameContent は、同じ中身のバージョンを残し直すと、新しいバージョンを残さずに前のバージョンの ID を返し、Author と Note は
// 前のバージョンのままになることを確かめる。
func TestSourceEditorSameContent(t *testing.T) {
	ctx := t.Context()
	store := sourceeditsfake.New()
	editor := newEditor(t, store, sourceEditorSetup{})

	base := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Path: viewMainFile,
		Content: []byte(viewEditedMain), Author: domain.EditByHuman, Note: "first"})
	again := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Base: base, Path: viewMainFile,
		Content: []byte(viewEditedMain), Author: domain.EditByAgent, Note: "second"})
	if again != base {
		t.Errorf("saving the base's content: got %q, want the base %q", again, base)
	}
	// Base にないファイルをコミットと同じ中身で残しても、バージョンの中身は Base と同じ。
	unchanged := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Base: base, Path: viewOtherFile,
		Content: []byte("package rest\n\ntype RESTCreateStrategy interface{}\n"), Author: domain.EditByAgent})
	if unchanged != base {
		t.Errorf("saving the commit's content of a file outside the base: got %q, want the base %q", unchanged, base)
	}
	v, err := editor.Get(ctx, base)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if v.Author != domain.EditByHuman || v.Note != "first" {
		t.Errorf("base after saving the same content: got author %q note %q, want %q %q", v.Author, v.Note, domain.EditByHuman, "first")
	}
	if list, err := editor.List(ctx, "kube-apiserver"); err != nil || len(list) != 1 {
		t.Errorf("List: got %d versions, %v; want 1", len(list), err)
	}
}

// TestSourceEditorKeepsRevertedFilesOfADirtyWorkTree は、コミットしていない変更のある作業ツリーからビルドしたとき、
// コミットと同じ中身に戻したファイルもバージョンに残すことを確かめる（外すと作業ツリーの中身でビルドしてしまう）。
func TestSourceEditorKeepsRevertedFilesOfADirtyWorkTree(t *testing.T) {
	ctx := t.Context()
	store := sourceeditsfake.New()
	editor := newEditor(t, store, sourceEditorSetup{dirty: true})

	id := saveEdit(t, editor, usecase.EditRequest{Component: "kube-apiserver", Path: viewMainFile,
		Content: []byte(editorMainOriginal), Author: domain.EditByHuman})
	if id == "" {
		t.Fatal("Save: got an empty ID, want a version that keeps the file")
	}
	v, err := editor.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if want := map[string]string{viewMainFile: editorMainOriginal}; !maps.Equal(filesOf(v), want) {
		t.Errorf("files: got %v, want %v", filesOf(v), want)
	}
}
