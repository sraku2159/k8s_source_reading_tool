package contract

import (
	"bytes"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// SourceEditsFixture は SourceEdits の契約テストの入力。
type SourceEditsFixture struct {
	Edits port.SourceEdits
	// Dir は、Export に渡す、まだないか空の絶対パスのディレクトリ。テストごとに別のもの。
	Dir string
	// Clock は、Save が使う時刻を決める（nil なら実装の時計のまま）。契約テストは同じ時刻を返して、同じ時刻のバージョンの並びを確かめる。
	Clock func(now time.Time)
	// ReadFile は、Export が返した File（ビルドを行うマシンの中の絶対パス）の中身を返す。
	ReadFile func(t *testing.T, file string) []byte
	// Break は、残してあるバージョン id を読めなくする（ファイルを壊すなど）。
	Break func(t *testing.T, id domain.EditVersionID)
}

const editCommit = "0123456789abcdef0123456789abcdef01234567"

func newEdit(source domain.SourceName, parent domain.EditVersionID, author domain.EditAuthorKind, contents ...string) domain.EditVersion {
	paths := []string{"pkg/scheduler/schedule_one.go", "pkg/scheduler/framework/plugins/noderesources/fit.go"}
	var files []domain.EditedFile
	for i, c := range contents {
		files = append(files, domain.EditedFile{Path: paths[i%len(paths)], Content: []byte(c)})
	}
	return domain.EditVersion{Source: source, Commit: editCommit, Parent: parent, Files: files, Author: author, Note: "note"}
}

func saveEdit(t *testing.T, f SourceEditsFixture, v domain.EditVersion) domain.EditVersionID {
	t.Helper()
	id, err := f.Edits.Save(testContext(t), v)
	must(t, err, "Save")
	return id
}

func listIDs(vs []domain.EditVersion) []domain.EditVersionID {
	ids := make([]domain.EditVersionID, len(vs))
	for i, v := range vs {
		ids[i] = v.ID
	}
	return ids
}

// sameFiles は、a と b が順を問わず同じパスと中身のファイルを持つかを返す。
func sameFiles(a, b []domain.EditedFile) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(x domain.EditedFile) bool {
		return !slices.ContainsFunc(b, func(y domain.EditedFile) bool { return x.Path == y.Path && bytes.Equal(x.Content, y.Content) })
	})
}

// cloneEdit は、バージョンのファイルの中身までコピーする。
func cloneEdit(v domain.EditVersion) domain.EditVersion {
	v.Files = slices.Clone(v.Files)
	for i := range v.Files {
		v.Files[i].Content = slices.Clone(v.Files[i].Content)
	}
	return v
}

// RunSourceEdits は SourceEdits の契約テスト。
func RunSourceEdits(t *testing.T, newFixture func(t *testing.T) SourceEditsFixture) {
	t.Run("SaveThenGet", func(t *testing.T) {
		f := newFixture(t)
		v := newEdit("kubernetes", "", domain.EditByAgent, "package scheduler // a\n", "package noderesources // a\n")
		v.ID, v.CreatedAt = "given", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		before := cloneEdit(v)
		id := saveEdit(t, f, v)
		if !slices.EqualFunc(v.Files, before.Files, func(x, y domain.EditedFile) bool {
			return x.Path == y.Path && bytes.Equal(x.Content, y.Content)
		}) || v.ID != before.ID || !v.CreatedAt.Equal(before.CreatedAt) {
			t.Errorf("Save changed its argument to %+v, want %+v", v, before)
		}
		if want := domain.NewEditVersionID(v.Source, v.Commit, v.Files); id != want {
			t.Errorf("Save returned %s, want %s", id, want)
		}
		got, err := f.Edits.Get(testContext(t), id)
		must(t, err, "Get")
		must(t, got.Validate(), "Validate the saved version")
		if got.ID != id || got.Source != v.Source || got.Commit != v.Commit || got.Parent != "" ||
			got.Author != domain.EditByAgent || got.Note != v.Note || !sameFiles(got.Files, v.Files) {
			t.Errorf("Get = %+v, want the saved %+v", got, v)
		}
		if got.CreatedAt.Equal(v.CreatedAt) {
			t.Error("Save kept the given CreatedAt, want the time it saved")
		}
	})

	t.Run("SameContentSameID", func(t *testing.T) {
		f := newFixture(t)
		first := newEdit("kubernetes", "", domain.EditByHuman, "package scheduler // b\n")
		id := saveEdit(t, f, first)
		second := newEdit("kubernetes", "", domain.EditByAgent, "package scheduler // b\n")
		second.Note = "other"
		if again := saveEdit(t, f, second); again != id {
			t.Errorf("saving the same content again returned %s, want %s", again, id)
		}
		got, err := f.Edits.Get(testContext(t), id)
		must(t, err, "Get")
		if got.Author != domain.EditByHuman || got.Note != first.Note {
			t.Errorf("the second Save changed the version to %+v, want the first author and note", got)
		}
		list, err := f.Edits.List(testContext(t), "kubernetes")
		must(t, err, "List")
		if len(list) != 1 {
			t.Errorf("List has %d versions, want 1", len(list))
		}
	})

	t.Run("SaveRejectsInvalid", func(t *testing.T) {
		f := newFixture(t)
		for name, c := range map[string]struct {
			v    domain.EditVersion
			want error
		}{
			"no files":  {newEdit("kubernetes", "", domain.EditByHuman), domain.ErrInvalidArgument},
			"no author": {newEdit("kubernetes", "", "", "x"), domain.ErrInvalidArgument},
			"outside": {domain.EditVersion{Source: "kubernetes", Commit: editCommit, Author: domain.EditByHuman,
				Files: []domain.EditedFile{{Path: "../../etc/passwd", Content: []byte("x")}}}, domain.ErrInvalidPath},
			"unknown parent": {newEdit("kubernetes", "unknown", domain.EditByHuman, "x"), domain.ErrNotFound},
		} {
			_, err := f.Edits.Save(testContext(t), c.v)
			expectErrorIs(t, err, c.want, "Save with "+name)
		}
		parent := saveEdit(t, f, newEdit("etcd", "", domain.EditByHuman, "package etcd\n"))
		_, err := f.Edits.Save(testContext(t), newEdit("kubernetes", parent, domain.EditByHuman, "y"))
		expectErrorIs(t, err, domain.ErrInvalidArgument, "Save with a parent of another source")
		list, err := f.Edits.List(testContext(t), "kubernetes")
		must(t, err, "List")
		if len(list) != 0 {
			t.Errorf("rejected versions are listed: %v", listIDs(list))
		}
	})

	t.Run("SaveAndGetDoNotShareMemory", func(t *testing.T) {
		f := newFixture(t)
		v := newEdit("kubernetes", "", domain.EditByHuman, "package scheduler // c\n")
		id := saveEdit(t, f, v)
		v.Files[0].Content[0] = 'X'
		got, err := f.Edits.Get(testContext(t), id)
		must(t, err, "Get")
		if string(got.Files[0].Content) != "package scheduler // c\n" {
			t.Fatalf("changing the saved argument changed the version to %q", got.Files[0].Content)
		}
		got.Files[0].Content[0] = 'Y'
		again, err := f.Edits.Get(testContext(t), id)
		must(t, err, "Get")
		if string(again.Files[0].Content) != "package scheduler // c\n" {
			t.Errorf("changing a returned version changed the stored one to %q", again.Files[0].Content)
		}
	})

	t.Run("ListNewestFirstWithoutContent", func(t *testing.T) {
		f := newFixture(t)
		if f.Clock != nil {
			// 同じ時刻のバージョンは、後に残したものが先に並ぶ。
			f.Clock(time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
		}
		a := saveEdit(t, f, newEdit("kubernetes", "", domain.EditByHuman, "package scheduler // 1\n"))
		b := saveEdit(t, f, newEdit("kubernetes", a, domain.EditByAgent, "package scheduler // 2\n", "package noderesources // 2\n"))
		saveEdit(t, f, newEdit("etcd", "", domain.EditByHuman, "package etcd\n"))
		list, err := f.Edits.List(testContext(t), "kubernetes")
		must(t, err, "List")
		if got, want := listIDs(list), []domain.EditVersionID{b, a}; !slices.Equal(got, want) {
			t.Fatalf("List = %v, want %v (newest first, only kubernetes)", got, want)
		}
		if list[0].Parent != a || len(list[0].Files) != 2 || list[0].Author != domain.EditByAgent {
			t.Errorf("List[0] = %+v, want the second version with its parent, author and two paths", list[0])
		}
		for _, v := range list {
			for _, file := range v.Files {
				if file.Path == "" || len(file.Content) != 0 {
					t.Errorf("List has file %q with %d bytes, want the path without content", file.Path, len(file.Content))
				}
			}
		}
		empty, err := f.Edits.List(testContext(t), "standalone")
		must(t, err, "List of a source without versions")
		if len(empty) != 0 {
			t.Errorf("List of a source without versions = %v, want empty", listIDs(empty))
		}
	})

	t.Run("ListWithAnUnreadableVersion", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		broken := saveEdit(t, f, newEdit("kubernetes", "", domain.EditByHuman, "package scheduler // 1\n"))
		kept := saveEdit(t, f, newEdit("kubernetes", "", domain.EditByHuman, "package scheduler // 2\n"))
		f.Break(t, broken)
		list, err := f.Edits.List(ctx, "kubernetes")
		expectUnreadable(t, err, domain.UnreadableEdit, broken, "List")
		if got, want := listIDs(list), []domain.EditVersionID{kept}; !slices.Equal(got, want) {
			t.Errorf("List = %v, want the readable version %v", got, want)
		}
		if _, err := f.Edits.Get(ctx, broken); err == nil || errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Get(unreadable) = %v, want an error other than ErrNotFound", err)
		}
		// 読めないバージョンがあっても、新しいバージョンは残せる。
		saveEdit(t, f, newEdit("kubernetes", kept, domain.EditByHuman, "package scheduler // 3\n"))
	})

	t.Run("DeleteKeepsChildren", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		parent := saveEdit(t, f, newEdit("kubernetes", "", domain.EditByHuman, "package scheduler // p\n"))
		child := saveEdit(t, f, newEdit("kubernetes", parent, domain.EditByHuman, "package scheduler // q\n"))
		must(t, f.Edits.Delete(ctx, parent), "Delete")
		_, err := f.Edits.Get(ctx, parent)
		expectErrorIs(t, err, domain.ErrNotFound, "Get a deleted version")
		got, err := f.Edits.Get(ctx, child)
		must(t, err, "Get the child of a deleted version")
		if got.Parent != parent {
			t.Errorf("the child's parent became %q, want %q", got.Parent, parent)
		}
		list, err := f.Edits.List(ctx, "kubernetes")
		must(t, err, "List")
		if got, want := listIDs(list), []domain.EditVersionID{child}; !slices.Equal(got, want) {
			t.Errorf("List after Delete = %v, want %v", got, want)
		}
		expectErrorIs(t, f.Edits.Delete(ctx, parent), domain.ErrNotFound, "Delete twice")
	})

	t.Run("Export", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		v := newEdit("kubernetes", "", domain.EditByHuman, "package scheduler // e\n", "package noderesources // e\n")
		id := saveEdit(t, f, v)
		overlay, err := f.Edits.Export(ctx, id, f.Dir)
		must(t, err, "Export")
		if len(overlay) != len(v.Files) {
			t.Fatalf("Export returned %d files, want %d", len(overlay), len(v.Files))
		}
		seen := map[string]bool{}
		for _, o := range overlay {
			rel, err := filepath.Rel(f.Dir, o.File)
			if !filepath.IsAbs(o.File) || err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
				t.Errorf("Export wrote %s to %q, want an absolute path inside %s", o.Path, o.File, f.Dir)
			}
			if seen[o.File] {
				t.Errorf("Export wrote two files to %s", o.File)
			}
			seen[o.File] = true
		}
		for _, file := range v.Files {
			i := slices.IndexFunc(overlay, func(o domain.OverlayFile) bool { return o.Path == file.Path })
			if i < 0 {
				t.Errorf("Export did not return %s", file.Path)
				continue
			}
			if got := f.ReadFile(t, overlay[i].File); !bytes.Equal(got, file.Content) {
				t.Errorf("exported %s has %q, want %q", file.Path, got, file.Content)
			}
		}
		if _, err := domain.GoOverlayJSON("/build", overlay); err != nil {
			t.Errorf("the exported files do not make an overlay: %v", err)
		}
		_, err = f.Edits.Export(ctx, "unknown", f.Dir)
		expectErrorIs(t, err, domain.ErrNotFound, "Export an unknown version")
		_, err = f.Edits.Export(ctx, id, "relative/dir")
		expectErrorIs(t, err, domain.ErrInvalidPath, "Export to a relative directory")
	})

	t.Run("UnknownID", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Edits.Get(testContext(t), "unknown")
		expectErrorIs(t, err, domain.ErrNotFound, "Get an unknown version")
		expectErrorIs(t, f.Edits.Delete(testContext(t), "unknown"), domain.ErrNotFound, "Delete an unknown version")
	})
}
