package recordscopy_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/recordscopy"
)

var names = []string{"goals", "traces", "edit-versions"}

// write は、path にファイルを書き、更新した時刻を1日前にする。
func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func children(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestCopy(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	write(t, filepath.Join(from, "goals", "g1", "goal.json"), `{"title":"読む"}`)
	write(t, filepath.Join(from, "goals", ".lock"), "")
	write(t, filepath.Join(from, "traces", "t1", "steps.jsonl"), "{}\n{}\n")
	write(t, filepath.Join(from, "traces", "t2", "steps.jsonl"), "{}\n")
	write(t, filepath.Join(from, "repositories", "big"), "not a record")
	// 前のコピーが途中で落ちて残したもの。
	write(t, filepath.Join(to, ".kaidoku-records-copying-1", "goals", "half"), "")
	write(t, filepath.Join(to, "my-notes.md"), "ほかのファイル")

	got, err := recordscopy.Copy(from, to, names)
	if err != nil {
		t.Fatal(err)
	}
	want := []recordscopy.Count{{Name: "goals", Entries: 1, Bytes: 18}, {Name: "traces", Entries: 2, Bytes: 9}, {Name: "edit-versions"}}
	if !slices.Equal(got, want) {
		t.Errorf("Copy = %+v, want %+v", got, want)
	}
	if got, want := children(t, to), []string{"kaidoku-records", "my-notes.md"}; !slices.Equal(got, want) {
		t.Errorf("the destination has %v, want %v", got, want)
	}
	if got, want := children(t, filepath.Join(to, recordscopy.Dir)), []string{"edit-versions", "goals", "traces"}; !slices.Equal(got, want) {
		t.Errorf("the records have %v, want %v", got, want)
	}
	for _, rel := range []string{"goals/g1/goal.json", "traces/t1/steps.jsonl", "traces/t2"} {
		a, errA := os.Stat(filepath.Join(from, rel))
		b, errB := os.Stat(filepath.Join(to, recordscopy.Dir, rel))
		if err := errors.Join(errA, errB); err != nil {
			t.Fatal(err)
		}
		if a.Mode() != b.Mode() || !a.ModTime().Equal(b.ModTime()) {
			t.Errorf("%s: mode and time = %v %v, want %v %v", rel, b.Mode(), b.ModTime(), a.Mode(), a.ModTime())
		}
	}
	if data, err := os.ReadFile(filepath.Join(to, recordscopy.Dir, "goals/g1/goal.json")); err != nil || string(data) != `{"title":"読む"}` {
		t.Errorf("goal.json = %q, %v", data, err)
	}

	// もうあるものには上書きしない。
	if _, err := recordscopy.Copy(from, to, names); !errors.Is(err, fs.ErrExist) {
		t.Errorf("second Copy = %v, want fs.ErrExist", err)
	}
}

// 途中で失敗したら、コピー先に何も残さず、元も変えない。
func TestCopyFailureLeavesNothing(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	write(t, filepath.Join(from, "goals", "g1", "goal.json"), "{}")
	if err := os.MkdirAll(filepath.Join(from, "traces"), 0o700); err != nil {
		t.Fatal(err)
	}
	// コピーしないもの（シンボリックリンク）があると、そこで失敗する。
	if err := os.Symlink("/etc/hosts", filepath.Join(from, "traces", "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := recordscopy.Copy(from, to, names); err == nil {
		t.Fatal("Copy succeeded, want an error")
	}
	if got := children(t, to); len(got) != 0 {
		t.Errorf("the destination has %v, want nothing", got)
	}
	if got, want := children(t, from), []string{"goals", "traces"}; !slices.Equal(got, want) {
		t.Errorf("the source has %v, want %v", got, want)
	}
}

func TestDiscardedCopyIsMadeAgain(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	if err := recordscopy.Discard(to); err != nil {
		t.Fatalf("Discard without a copy: %v", err)
	}
	for _, title := range []string{"old", "new"} {
		write(t, filepath.Join(from, "goals", "g1", "goal.json"), title)
		if _, err := recordscopy.Copy(from, to, names); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(filepath.Join(to, recordscopy.Dir, "goals", "g1", "goal.json")); err != nil || string(data) != title {
			t.Errorf("the copied goal = %q, %v, want %q", data, err, title)
		}
		if err := recordscopy.Discard(to); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(to, recordscopy.Dir)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Stat after Discard = %v, want it gone", err)
		}
	}
}
