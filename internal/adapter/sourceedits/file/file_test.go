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
