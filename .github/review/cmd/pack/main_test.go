package main

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const portFile = `package port

// Store は保存先。
type Store interface {
	// Save は、保存できなければエラーを返す。
	Save(string) error
}
`

const fileFile = `package file

import "example.com/m/internal/lib"

type Store struct{}

func (Store) Save(s string) error {
	return lib.Write(s)
}
`

var module = map[string]string{
	"go.mod":                     "module example.com/m\n\ngo 1.27\n",
	"cmd/m/main.go":              "package main\n\nfunc main() {}\n",
	"internal/core/port/port.go": portFile,
	"internal/lib/lib.go":        "package lib\n\nfunc Write(s string) error { return nil }\n",
	"internal/file/file.go":      fileFile,
	"internal/file/open.go":      "package file\n\nfunc Open() error { return Store{}.Save(\"\") }\n",
	"internal/core/usecase/u.go": "package usecase\n\nimport \"example.com/m/internal/core/port\"\n\nfunc Use(s port.Store) error { return s.Save(\"x\") }\n",
}

// tree は、files を一時的なディレクトリに書き、その場所を返す。
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(body), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoad(t *testing.T) {
	ix, err := load(tree(t, module), map[string][]int{"internal/file/file.go": {8}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		fill func(*index, *sheet)
		want []string
	}{
		{"約束", (*index).contracts, []string{"約束 Store.Save internal/core/port/port.go:6"}},
		{"呼び出し元", (*index).callersOf, []string{"呼び出し元 internal/file/open.go:3 → Save"}},
		{"port 越し", func(ix *index, s *sheet) { ix.contracts(s); ix.usersThroughPort(s) }, []string{
			"port 越しに使う側 internal/core/usecase/u.go:5 → Save", "約束 Store.Save internal/core/port/port.go:6"}},
		{"使っているもの", (*index).callees, []string{"使っているもの example.com/m/internal/lib.Write internal/lib/lib.go:3"}},
	} {
		out := &sheet{limit: 10_000, seen: map[string]bool{}}
		tt.fill(ix, out)
		if got := slices.Sorted(maps.Keys(out.seen)); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q、期待は %q", tt.name, got, tt.want)
		}
	}
	small := &sheet{limit: 5, seen: map[string]bool{}}
	if ix.contracts(small); small.b.Len() != 0 {
		t.Error("上限を超えています")
	}
}

func TestChangedLines(t *testing.T) {
	// 次のファイルの見出しと、-- で始まる行を消した行を、取り違えない。
	diff := strings.Join([]string{
		"diff --git a/x.go b/x.go", "--- a/x.go", "+++ b/x.go", "@@ -3,3 +5,3 @@ func", " a", "-b", "+c", "+d", " e", "--- f",
		"diff --git a/y.go b/y.go", "index 1..2 100644", "--- a/y.go", "+++ b/y.go", "@@ -1 +1 @@", "-a", "+b", "@@ -5 +4,0 @@", "-消しただけ",
	}, "\n")
	got := changedLines(diff)
	if !slices.Equal(got["x.go"], []int{6, 6, 7, 9}) || !slices.Equal(got["y.go"], []int{1, 1, 5}) || len(got) != 2 {
		t.Errorf("changedLines = %v", got)
	}
}
