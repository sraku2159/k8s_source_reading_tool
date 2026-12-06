package query

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRemapFollowsShiftedLines(t *testing.T) {
	oldRoot, newRoot := t.TempDir(), t.TempDir()
	write := func(root, body string) {
		if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(oldRoot, "package a\ntype I interface{}\ntype T struct {\n}\n")
	write(newRoot, "package a\n\n// added\ntype I interface{}\n\ntype T struct{}\n")
	qs := []Query{{Name: "q", File: "a.go", Line: 2, Col: 6, Want: []string{"a.go:3"}, Via: []string{"a.go:2"}, FollowUp: "r"}}
	got, err := Remap(qs, oldRoot, newRoot)
	if err != nil {
		t.Fatal(err)
	}
	want := []Query{{Name: "q", File: "a.go", Line: 4, Col: 6, Want: []string{"a.go:6"}, Via: []string{"a.go:4"}, FollowUp: "r"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}
