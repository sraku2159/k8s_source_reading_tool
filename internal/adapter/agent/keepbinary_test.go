package agent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// ハードリンクを張れないときは複製し、持ち主だけが読める権限にする。
func TestKeepBinaryCopiesWhenItCannotLink(t *testing.T) {
	src := filepath.Join(t.TempDir(), "etcd")
	if err := os.WriteFile(src, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "etcd.bin")
	crossDevice := func(string, string) error { return errors.New("invalid cross-device link") }
	if err := keepBinary(crossDevice, src, dst); err != nil {
		t.Fatalf("keepBinary: %v", err)
	}
	kept, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	started, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(kept, started) || kept.Mode().Perm() != 0o700 {
		t.Errorf("kept %v with mode %o, want a separate copy with mode 700", kept.Name(), kept.Mode().Perm())
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != "binary" {
		t.Errorf("copy = %q, %v", b, err)
	}
}

// 同じバイナリを2つのスナップショットに残しても、中身は1つ（同じファイル）。
func TestKeepBinaryLinksTheSameFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "etcd")
	if err := os.WriteFile(src, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	var kept []os.FileInfo
	for _, name := range []string{"snap1.bin", "snap2.bin"} {
		dst := filepath.Join(dir, name)
		if err := keepBinary(os.Link, src, dst); err != nil {
			t.Fatalf("keepBinary %s: %v", name, err)
		}
		info, err := os.Stat(dst)
		if err != nil {
			t.Fatal(err)
		}
		kept = append(kept, info)
	}
	if !os.SameFile(kept[0], kept[1]) {
		t.Error("two snapshots keep two copies of the same binary")
	}
	if err := keepBinary(os.Link, src, filepath.Join(dir, "snap1.bin")); err == nil {
		t.Error("keepBinary over an existing file succeeded")
	}
}
