package file

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ロックと番号のファイルを扱えないときのエラーの文と、番号のファイルの中身。
func TestLockAndSeqFiles(t *testing.T) {
	dir := t.TempDir()
	seq := filepath.Join(dir, ".seq")
	for want := int64(1); want <= 2; want++ {
		if got, err := nextSeq(dir); err != nil || got != want {
			t.Fatalf("nextSeq = %d, %v, want %d", got, err, want)
		}
	}
	if b, err := os.ReadFile(seq); err != nil || string(b) != "2\n" {
		t.Errorf(".seq = %q, %v, want %q", b, err, "2\n")
	}
	if err := os.WriteFile(seq, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, broken := nextSeq(dir)

	dirs := t.TempDir() // ファイルの代わりにディレクトリがある
	for _, name := range []string{".seq", ".lock"} {
		if err := os.Mkdir(filepath.Join(dirs, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_, unreadable := nextSeq(dirs)
	_, unlockable := lock(dirs)
	missing := filepath.Join(t.TempDir(), "missing")
	_, unwritable := nextSeq(missing)
	for _, c := range []struct {
		name string
		err  error
		want string // * の前まで比べる（一時ファイルの名前は毎回変わる）
	}{
		{"broken number", broken, "file goal store: " + seq + `: strconv.ParseInt: parsing "x": invalid syntax`},
		{"unreadable", unreadable, "file goal store: read " + filepath.Join(dirs, ".seq") + ": is a directory"},
		{"unwritable", unwritable, "file goal store: write " + filepath.Join(missing, ".seq") + ": open " + missing + "/..seq.tmp-*"},
		{"lock", unlockable, "file goal store: open lock: open " + filepath.Join(dirs, ".lock") + ": is a directory"},
	} {
		want, prefix := strings.CutSuffix(c.want, "*")
		if c.err == nil || c.err.Error() != want && !(prefix && strings.HasPrefix(c.err.Error(), want)) {
			t.Errorf("%s: err = %v, want %s", c.name, c.err, c.want)
		}
	}
}
