package seqfile_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/seqfile"
)

func TestReadAndWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seq")
	if got, err := seqfile.Read(path); err != nil || got != 0 {
		t.Errorf("Read before Write = %d, %v, want 0", got, err)
	}
	for _, want := range []int64{1, 42} {
		if err := seqfile.Write(path, want); err != nil {
			t.Fatal(err)
		}
		if got, err := seqfile.Read(path); err != nil || got != want {
			t.Errorf("Read = %d, %v, want %d", got, err, want)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "42\n" {
		t.Errorf("content = %q, %v, want %q", b, err, "42\n")
	}
}

func TestErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seq")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := seqfile.Read(path); !errors.Is(err, strconv.ErrSyntax) {
		t.Errorf("Read of a broken file = %v, want ErrSyntax", err)
	}
	if _, err := seqfile.Read(filepath.Dir(path)); err == nil {
		t.Error("Read of a directory succeeded")
	}
	if err := seqfile.Write(filepath.Join(path, "seq"), 1); err == nil {
		t.Error("Write under a file succeeded")
	}
}
