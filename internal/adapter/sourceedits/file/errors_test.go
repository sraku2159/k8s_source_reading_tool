package file

import (
	"os"
	"path/filepath"
	"testing"
)

// ロックのファイルを扱えないときのエラーの文。
func TestLockFile(t *testing.T) {
	dir := t.TempDir() // ファイルの代わりにディレクトリがある
	if err := os.Mkdir(filepath.Join(dir, ".lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	want := "file source edits: open lock: open " + filepath.Join(dir, ".lock") + ": is a directory"
	if _, err := lock(dir); err == nil || err.Error() != want {
		t.Errorf("lock = %v, want %s", err, want)
	}
}

// 並びの番号は、残っているバージョンのどれよりも大きい。前のバージョンのツールが残した .seq が壊れていても、読めないバージョンが
// あっても、バージョンを残せる。
func TestSaveWithABrokenSeqFile(t *testing.T) {
	s := newStore(t)
	broken := save(t, s, edit("", "a\n"))
	save(t, s, edit("", "b\n"))
	dir := s.sourceDir("kubernetes")
	for path, data := range map[string]string{filepath.Join(dir, ".seq"): "", versionPath(dir, broken): "{"} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	id := save(t, s, edit("", "c\n"))
	if m, err := readMetaFile(dir, versionPath(dir, id)); err != nil || m.GetSeq() != 3 {
		t.Errorf("seq of the new version = %d, %v, want 3", m.GetSeq(), err)
	}
}
