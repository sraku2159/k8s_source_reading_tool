package file

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := New(filepath.Join(t.TempDir(), "edits"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContract(t *testing.T) {
	contract.RunSourceEdits(t, func(t *testing.T) contract.SourceEditsFixture {
		s := newStore(t)
		return contract.SourceEditsFixture{
			Edits: s,
			Clock: func(now time.Time) { s.now = func() time.Time { return now } },
			Break: func(t *testing.T, id domain.EditVersionID) {
				if err := os.WriteFile(versionPath(s.sourceDir("kubernetes"), id), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			},
			Dir: filepath.Join(t.TempDir(), "export"),
			ReadFile: func(t *testing.T, file string) []byte {
				t.Helper()
				b, err := os.ReadFile(file)
				if err != nil {
					t.Fatalf("read %s: %v", file, err)
				}
				return b
			},
		}
	})
}

const commit = "0123456789abcdef0123456789abcdef01234567"

func edit(parent domain.EditVersionID, contents ...string) domain.EditVersion {
	v := domain.EditVersion{Source: "kubernetes", Commit: commit, Parent: parent, Author: domain.EditByHuman}
	for i, c := range contents {
		v.Files = append(v.Files, domain.EditedFile{Path: "pkg/f" + string(rune('a'+i)) + ".go", Content: []byte(c)})
	}
	return v
}

func save(t *testing.T, s *Store, v domain.EditVersion) domain.EditVersionID {
	t.Helper()
	id, err := s.Save(context.Background(), v)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	return id
}

func blobs(t *testing.T, s *Store) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(s.root, "kubernetes", blobsDir))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestNewRejectsRelativeRoot(t *testing.T) {
	if _, err := New("edits"); err == nil {
		t.Fatal("New with a relative root succeeded")
	}
}

// 同じ中身のファイルはバージョンをまたいで1つだけ置き、Delete はほかのバージョンが使う中身を残す。
func TestBlobsAreSharedAndCollected(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	a := save(t, s, edit("", "shared\n", "only a\n"))
	b := save(t, s, edit(a, "shared\n", "only b\n"))
	if got := len(blobs(t, s)); got != 3 {
		t.Fatalf("%d content files after two versions, want 3 (one shared)", got)
	}
	if err := s.Delete(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got := len(blobs(t, s)); got != 2 {
		t.Errorf("%d content files after deleting a, want 2", got)
	}
	got, err := s.Get(ctx, b)
	if err != nil {
		t.Fatalf("Get b after deleting a: %v", err)
	}
	if string(got.Files[0].Content) != "shared\n" {
		t.Errorf("b's shared file = %q", got.Files[0].Content)
	}
	if err := s.Delete(ctx, b); err != nil {
		t.Fatal(err)
	}
	if got := blobs(t, s); len(got) != 0 {
		t.Errorf("content files %v remain after deleting every version", got)
	}
}

func TestGetDetectsChangedContent(t *testing.T) {
	s := newStore(t)
	id := save(t, s, edit("", "original\n"))
	name := blobs(t, s)[0]
	if err := os.WriteFile(filepath.Join(s.root, "kubernetes", blobsDir, name), []byte("tampered\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(context.Background(), id); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Errorf("Get of a changed content file = %v, want a mismatch error", err)
	}
}

func TestRejectsUnknownFormatVersion(t *testing.T) {
	s := newStore(t)
	id := save(t, s, edit("", "x\n"))
	dir := s.sourceDir("kubernetes")
	path := versionPath(dir, id)
	m, err := readMetaFile(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	m.Version = 2
	data, err := protojson.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(context.Background(), id); err == nil || !strings.Contains(err.Error(), "version 2") {
		t.Errorf("Get of version 2 = %v, want an unknown version error", err)
	}
	_, unreadable, err := domain.SplitUnreadable(s.List(context.Background(), "kubernetes"))
	if err != nil || len(unreadable) != 1 || unreadable[0].ID != string(id) || unreadable[0].Path != path {
		t.Errorf("List with a version 2 file = unreadable %+v, %v, want %s at %s", unreadable, err, id, path)
	}
}

// バージョンの情報の source がディレクトリの名前と違えば読まず、Delete もほかの参照先のファイルに触らない。
func TestRejectsVersionWhoseSourceDiffersFromItsDirectory(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := save(t, s, edit("", "x\n"))
	moved := filepath.Join(s.root, "other")
	if err := os.Rename(s.sourceDir("kubernetes"), moved); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, id); err == nil || !strings.Contains(err.Error(), "has source") {
		t.Errorf("Get of a moved version = %v, want a source mismatch error", err)
	}
	if _, err := s.List(ctx, "other"); err == nil {
		t.Error("List of a directory holding another source's version succeeded")
	}
	if err := s.Delete(ctx, id); err == nil {
		t.Error("Delete of a moved version succeeded")
	}
	if _, err := os.Stat(versionPath(moved, id)); err != nil {
		t.Errorf("Delete removed the moved version: %v", err)
	}
}

func TestRejectsSourceNamesThatAreNotDirectories(t *testing.T) {
	s := newStore(t)
	for _, name := range []domain.SourceName{".hidden", "a/b", `a\b`, domain.SourceName(strings.Repeat("x", maxSourceLen+1))} {
		v := edit("", "x\n")
		v.Source = name
		if _, err := s.Save(context.Background(), v); err == nil {
			t.Errorf("Save with source %q succeeded", name)
		}
		if list, err := s.List(context.Background(), name); err != nil || len(list) != 0 {
			t.Errorf("List(%q) = %v, %v; want empty", name, list, err)
		}
	}
}

// 同じ root を指す別の Store が同時に残しても、どのバージョンも読め、seq は重ならない。
func TestConcurrentStoresOnOneRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "edits")
	var stores [4]*Store
	for i := range stores {
		s, err := New(root)
		if err != nil {
			t.Fatal(err)
		}
		stores[i] = s
	}
	var wg sync.WaitGroup
	ids := make([]domain.EditVersionID, 20)
	errs := make([]error, len(ids))
	for i := range ids {
		wg.Go(func() {
			ids[i], errs[i] = stores[i%len(stores)].Save(context.Background(), edit("", "content "+string(rune('a'+i))+"\n"))
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Save %d: %v", i, err)
		}
	}
	metas, err := readMetas(stores[0].sourceDir("kubernetes"))
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[int64]bool)
	for _, m := range metas {
		if seen[m.GetSeq()] {
			t.Errorf("seq %d is used twice", m.GetSeq())
		}
		seen[m.GetSeq()] = true
	}
	if len(metas) != len(ids) {
		t.Errorf("%d versions saved, want %d", len(metas), len(ids))
	}
}

// 壊れたバージョンと同じ中身を残すと、壊れたファイルを書き直し、残したあとは読める。壊れた中身を使うほかのバージョンも、読めるように
// なる。壊れていないバージョンのファイルは書き直さない（残した時刻とメモを変えない）。
func TestSaveRepairsABrokenVersion(t *testing.T) {
	emptyBlobs := func(t *testing.T, s *Store, _ domain.EditVersionID) {
		for _, b := range blobs(t, s) {
			if err := os.WriteFile(filepath.Join(s.sourceDir("kubernetes"), blobsDir, b), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeVersion := func(data string) func(t *testing.T, s *Store, id domain.EditVersionID) {
		return func(t *testing.T, s *Store, id domain.EditVersionID) {
			if err := os.WriteFile(versionPath(s.sourceDir("kubernetes"), id), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, damage := range map[string]func(t *testing.T, s *Store, id domain.EditVersionID){
		"empty version file":  writeVersion(""),
		"broken version file": writeVersion("{"),
		"another object":      writeVersion("{}"),
		"empty contents":      emptyBlobs,
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			id := save(t, s, edit("", "a\n", "b\n"))
			damage(t, s, id)
			if _, err := s.Get(t.Context(), id); err == nil {
				t.Fatal("Get of the broken version succeeded")
			}
			if again := save(t, s, edit("", "a\n", "b\n")); again != id {
				t.Errorf("Save = %s, want the same version %s", again, id)
			}
			if v, err := s.Get(t.Context(), id); err != nil || string(v.Files[0].Content) != "a\n" {
				t.Errorf("Get after Save = %+v, %v, want the saved contents", v, err)
			}
			if list, err := s.List(t.Context(), "kubernetes"); err != nil || len(list) != 1 {
				t.Errorf("List after Save = %v, %v, want one version", list, err)
			}
		})
	}

	t.Run("the content used by another version", func(t *testing.T) {
		s := newStore(t)
		emptyBlobs(t, s, save(t, s, edit("", "a\n")))
		other := edit("", "a\n")
		other.Commit = "othercommit"
		if _, err := s.Get(t.Context(), save(t, s, other)); err != nil {
			t.Errorf("Get of another version with the same content = %v", err)
		}
	})

	t.Run("a readable version stays as it is", func(t *testing.T) {
		s := newStore(t)
		first := edit("", "a\n")
		first.Note = "最初のメモ"
		id := save(t, s, first)
		save(t, s, edit("", "a\n"))
		if v, err := s.Get(t.Context(), id); err != nil || v.Note != first.Note {
			t.Errorf("note = %q, %v, want %q", v.Note, err, first.Note)
		}
	})
}

// いまより新しい形式で残したバージョンは、同じ中身を残しても書き直さず、エラーを返す。
func TestSaveKeepsAVersionInANewerFormat(t *testing.T) {
	s := newStore(t)
	id := save(t, s, edit("", "a\n"))
	path := versionPath(s.sourceDir("kubernetes"), id)
	newer := []byte(`{"format":"kaidoku-dev/source-edit","version":2}`)
	if err := os.WriteFile(path, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Save(t.Context(), edit("", "a\n")); err == nil || got != "" {
		t.Errorf("Save = %q, %v, want an error", got, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != string(newer) {
		t.Errorf("the newer file = %q, %v, want it untouched", data, err)
	}
}
