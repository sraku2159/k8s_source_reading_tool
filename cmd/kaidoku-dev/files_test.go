package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFileMakesTheDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	name := filepath.Join(dir, "overlay.json")
	if dirExists(dir) {
		t.Fatalf("dirExists(%s) = true before writeFile, want false", dir)
	}
	for _, want := range []string{"first", "2nd"} {
		if err := writeFile(name, []byte(want)); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(name); err != nil || string(got) != want {
			t.Errorf("content = %q, %v, want %q", got, err, want)
		}
	}
	if !dirExists(dir) || dirExists(name) {
		t.Errorf("dirExists = %t for the directory and %t for the file, want true and false", dirExists(dir), dirExists(name))
	}
}
