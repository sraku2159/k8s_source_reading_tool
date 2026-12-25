//go:build linux

package process_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 書き換えたソースを重ねたビルドが失敗したとき、ログのコンパイルの誤りは、書き換えを置いたファイル（files/0.go）ではなく、
// もとのファイルの名前と行で出す。
func TestBuildLogNamesTheEditedSource(t *testing.T) {
	root := t.TempDir()
	dir, edits := filepath.Join(root, "source", "kubernetes", "0123"), filepath.Join(root, "edits", "abc")
	writeSource(t, dir, componentSource)
	must(t, os.MkdirAll(filepath.Join(edits, "files"), 0o755), "MkdirAll")
	edited := filepath.Join(edits, "files", "0.go")
	must(t, os.WriteFile(edited, []byte("package main\n\nfunc main() {\n\tcheckNoSuchFunction()\n}\n"), 0o644), "WriteFile")
	b, err := domain.GoOverlayJSON(dir, []domain.OverlayFile{{Path: "main.go", File: edited}})
	must(t, err, "GoOverlayJSON")
	overlay := filepath.Join(edits, "overlay.json")
	must(t, os.WriteFile(overlay, b, 0o644), "WriteFile")

	p := plan(good, source(t, dir, "1111111111111111111111111111111111111111"))
	p.Source.Edit, p.Source.Overlay = "abc", overlay
	p.Command.Env = append(p.Command.Env[:len(p.Command.Env)-1], "GOFLAGS=-overlay="+overlay)
	r := newRuntime(t, process.Config{}, definition(t, good))
	if err := r.Build(testContext(t), good, p, domain.Settings{}); err == nil {
		t.Fatal("Build succeeded though the edited source does not compile")
	}
	if want := "main.go:4:2: undefined: checkNoSuchFunction"; !hasLog(t, r, want) || hasLog(t, r, strings.TrimPrefix(edited, root)+":") {
		t.Errorf("the build log does not name the edited source: want %q", want)
	}
}
