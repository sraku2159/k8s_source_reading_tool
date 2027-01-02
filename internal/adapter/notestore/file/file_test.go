package file

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

func newStore(t *testing.T, root string) *Store {
	t.Helper()
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContract(t *testing.T) {
	contract.RunNoteStore(t, func(t *testing.T) contract.NoteStoreFixture {
		root := filepath.Join(t.TempDir(), "notes")
		s := newStore(t, root)
		return contract.NoteStoreFixture{
			Store:  s,
			Clock:  func(now time.Time) { s.now = func() time.Time { return now } },
			Reopen: func(t *testing.T) port.NoteStore { return newStore(t, root) },
			Break: func(t *testing.T, id domain.NoteID) {
				if err := os.WriteFile(s.notePath(id), []byte(`{"format": "kaidoku-dev/note", "ver`), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		}
	})
}

func TestNewNeedsAbsoluteRoot(t *testing.T) {
	if _, err := New("notes"); !errors.Is(err, domain.ErrInvalidPath) {
		t.Fatalf("New(relative) = %v, want ErrInvalidPath", err)
	}
}

func TestNewID(t *testing.T) {
	at := time.Date(2027, 1, 3, 9, 8, 7, 0, time.FixedZone("JST", 9*3600))
	id, err := newID(at, strings.NewReader("\x01\x02\x03\x04\x05\xff"))
	if err != nil || id != "note-20270103-000807-0102030405ff" || !id.Valid() {
		t.Errorf("newID = %s, %v, want note-20270103-000807-0102030405ff", id, err)
	}
	if _, err := newID(at, iotest.ErrReader(errors.New("no entropy"))); err == nil {
		t.Error("newID without random bytes = nil, want an error")
	}
}

// 読まないファイル。知らないバージョン、別のディレクトリに移したもの、知らない種類の先に付いたものは、中身を落として読むと、次の保存で
// 失うので、読まずにエラーにする。
func TestFilesThatAreNotRead(t *testing.T) {
	for name, content := range map[string]string{
		"newer version": `{"format": "kaidoku-dev/note", "version": 2, "id": "n", "body": "a"}`,
		"other format":  `{"format": "kaidoku-dev/goal", "version": 1, "id": "n", "body": "a"}`,
		"moved":         `{"format": "kaidoku-dev/note", "version": 1, "id": "m", "body": "a"}`,
		"unknown link":  `{"format": "kaidoku-dev/note", "version": 1, "id": "n", "body": "a", "links": [{"picture": {"id": "p"}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t, t.TempDir())
			if err := os.Mkdir(filepath.Join(s.root, "n"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(s.notePath("n"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Get(t.Context(), "n"); err == nil || errors.Is(err, domain.ErrNotFound) {
				t.Errorf("Get = %v, want an error other than ErrNotFound", err)
			}
			if err := s.Update(t.Context(), domain.Note{ID: "n", Body: "b"}); err == nil {
				t.Error("Update = nil, want an error")
			}
			_, unreadable, err := domain.SplitUnreadable(s.List(t.Context()))
			if err != nil || len(unreadable) != 1 || unreadable[0].Path != filepath.Join(s.root, "n") {
				t.Errorf("List = unreadable %+v, %v, want only n", unreadable, err)
			}
			if data, err := os.ReadFile(s.notePath("n")); err != nil || string(data) != content {
				t.Errorf("the file became %s (%v), want it untouched", data, err)
			}
		})
	}
}

// 保存の途中で落ちて、ディレクトリだけが残っていても、同じ ID で保存し直せる（引き継ぎのやり直し）。
func TestCreateAfterACrashLeftAnEmptyDirectory(t *testing.T) {
	s := newStore(t, t.TempDir())
	if err := os.Mkdir(filepath.Join(s.root, "from-goal-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if ns, err := s.List(t.Context()); err != nil || len(ns) != 0 {
		t.Fatalf("List = %v, %v, want no notes", ns, err)
	}
	if _, err := s.Create(t.Context(), domain.Note{ID: "from-goal-1", Body: "a"}); err != nil {
		t.Fatalf("Create = %v", err)
	}
	if n, err := s.Get(t.Context(), "from-goal-1"); err != nil || n.Body != "a" {
		t.Errorf("Get = %+v, %v, want the note", n, err)
	}
}

// 2つの Store（2つのプロセスの代わり）が同じ ID で同時に作っても、残るのは1つだけ。
func TestConcurrentCreatesWithOneID(t *testing.T) {
	root := t.TempDir()
	stores := []*Store{newStore(t, root), newStore(t, root)}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range cap(errs) {
		wg.Go(func() {
			_, err := stores[i%2].Create(t.Context(), domain.Note{ID: "one", Body: "a"})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	created := 0
	for err := range errs {
		switch {
		case err == nil:
			created++
		case !errors.Is(err, domain.ErrAlreadyExists):
			t.Errorf("Create = %v, want nil or ErrAlreadyExists", err)
		}
	}
	if created != 1 {
		t.Errorf("%d Creates with one ID succeeded, want 1", created)
	}
}
