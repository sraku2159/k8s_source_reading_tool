package file

import (
	"os"
	"path/filepath"
	"testing"
)

// ロックと番号のファイルを扱えないときのエラーの文と、番号のファイルの中身。
func TestLockAndSeqFiles(t *testing.T) {
	dir := t.TempDir()
	seq := filepath.Join(dir, ".seq")
	for want := int64(1); want <= 2; want++ {
		if got, err := newStore(t, dir).nextSeq(); err != nil || got != want {
			t.Fatalf("nextSeq = %d, %v, want %d", got, err, want)
		}
	}
	if b, err := os.ReadFile(seq); err != nil || string(b) != "2\n" {
		t.Errorf(".seq = %q, %v, want %q", b, err, "2\n")
	}

	dirs := t.TempDir() // ファイルの代わりにディレクトリがある
	for _, name := range []string{".seq", ".lock"} {
		if err := os.Mkdir(filepath.Join(dirs, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_, unreadable := newStore(t, dirs).nextSeq()
	_, unlockable := lock(dirs)
	missing := filepath.Join(t.TempDir(), "missing")
	_, unlisted := (&Store{root: missing}).nextSeq()
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"unreadable", unreadable, "file goal store: read " + filepath.Join(dirs, ".seq") + ": is a directory"},
		{"no root", unlisted, "file goal store: open " + missing + ": no such file or directory"},
		{"lock", unlockable, "file goal store: open lock: open " + filepath.Join(dirs, ".lock") + ": is a directory"},
	} {
		if c.err == nil || c.err.Error() != c.want {
			t.Errorf("%s: err = %v, want %s", c.name, c.err, c.want)
		}
	}
}
