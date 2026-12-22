package etcd_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// fakeGo は、呼ばれたディレクトリと引数を1行ずつ書き出す go を dir に置く。
const fakeGo = `#!/bin/sh
pwd > "$KAIDOKU_FAKE_GO_LOG"
for a in "$@"; do printf '%s\n' "$a" >> "$KAIDOKU_FAKE_GO_LOG"; done
`

// runPlan は、計画のコマンドから `mise exec go@<バージョン> --` を外し、偽の go で動かす。偽の go が書いた
// ディレクトリと引数、コマンドの出力と誤りを返す。
func runPlan(t *testing.T, p domain.BuildPlan) (dir string, args []string, out string, err error) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(fakeGo), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "go.log")
	i := slices.Index(p.Command.Args, "--")
	if i < 0 {
		t.Fatalf("args = %q, want mise exec ... --", p.Command.Args)
	}
	cmd := exec.Command(p.Command.Args[i+1], p.Command.Args[i+2:]...)
	cmd.Dir = p.Command.Dir
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "KAIDOKU_FAKE_GO_LOG="+log)
	cmd.Env = append(cmd.Env, p.Command.Env...)
	b, err := cmd.CombinedOutput()
	if err != nil {
		return "", nil, string(b), err
	}
	logged, rerr := os.ReadFile(log)
	if rerr != nil {
		t.Fatal(rerr)
	}
	lines := strings.Split(strings.TrimSuffix(string(logged), "\n"), "\n")
	return lines[0], lines[1:], string(b), nil
}

// layout は、etcd のバージョンごとのリポジトリの形を dir に作る。
func layout(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range files {
		path := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("module m\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// t.TempDir は記号リンクを含みうるので、pwd と比べられるように解決する。
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func TestBuildScriptLayouts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		files   []string
		subdir  string
		version string
	}{
		{name: "etcd 3.5 and later (server module)", files: []string{"go.mod", "server/go.mod"}, subdir: "server", version: "go.etcd.io/etcd/api/v3/version"},
		{name: "etcd 3.4 (main at the root)", files: []string{"go.mod"}, subdir: "", version: "go.etcd.io/etcd/version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := layout(t, tc.files...)
			src := source(dir)
			src.Edit, src.Overlay = "e", filepath.Join(dir, "_kaidoku", "edits", "e", "overlay.json")
			p, err := etcd.Builder{}.Plan(src, etcd.Target)
			if err != nil {
				t.Fatal(err)
			}
			ran, args, out, err := runPlan(t, p)
			if err != nil {
				t.Fatalf("run: %v\n%s", err, out)
			}
			if want := filepath.Join(dir, tc.subdir); ran != want {
				t.Errorf("go ran in %q, want %q", ran, want)
			}
			want := []string{
				"build", "-gcflags=all=-N -l",
				"-ldflags=-X=" + tc.version + ".GitSHA=" + commit[:7],
				"-overlay=" + src.Overlay,
				"-o", p.Binary, ".",
			}
			if !slices.Equal(args, want) {
				t.Errorf("go args = %q, want %q", args, want)
			}
		})
	}
}

func TestBuildScriptWithoutCommit(t *testing.T) {
	dir := layout(t, "go.mod", "server/go.mod")
	src := source(dir)
	src.Resolved.Commit = ""
	p, err := etcd.Builder{}.Plan(src, etcd.Target)
	if err != nil {
		t.Fatal(err)
	}
	_, args, out, err := runPlan(t, p)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if want := []string{"build", "-gcflags=all=-N -l", "-o", p.Binary, "."}; !slices.Equal(args, want) {
		t.Errorf("go args = %q, want %q", args, want)
	}
}

// etcd 3.3 以前（go.mod のない GOPATH の形）は、go を呼ばずに理由を出して終える。
func TestBuildScriptRejectsGopathLayout(t *testing.T) {
	dir := layout(t, "main.go")
	p, err := etcd.Builder{}.Plan(source(dir), etcd.Target)
	if err != nil {
		t.Fatal(err)
	}
	_, _, out, err := runPlan(t, p)
	if err == nil {
		t.Fatal("got no error for the GOPATH layout, want an error")
	}
	if !strings.Contains(out, "etcd 3.3 and older") {
		t.Errorf("output = %q, want the reason", out)
	}
}
