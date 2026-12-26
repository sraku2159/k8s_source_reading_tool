package etcd_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/misego"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// fakeGo は、呼ばれたディレクトリと引数を1行ずつ書き出す go を dir に置く。
const fakeGo = `#!/bin/sh
pwd > "$KAIDOKU_FAKE_GO_LOG"
for a in "$@"; do printf '%s\n' "$a" >> "$KAIDOKU_FAKE_GO_LOG"; done
`

// runPlan は、計画のコマンドから `mise exec go@<バージョン> --` を外し、フェイクの go で動かす。フェイクの go が書いた
// ディレクトリと引数、コマンドの出力とエラーを返す。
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

// vendor/ があるのに vendor/modules.txt がない etcd 3.4.16 以前では、Go 1.14 以降なら go.mod と go.sum のコピーで依存を取り、ソースの
// go.sum を変えない。それより前の Go なら vendor/ をそのまま使う。一覧がある vendor/（3.4.17 と 3.4.18）も、
// Go 1.13 以前では頼まないと使われない。vendor/ がないソースでは何も足さない。
func TestBuildScriptWithUnlistedVendor(t *testing.T) {
	const vendored = "vendor/go.uber.org/zap/logger.go"
	for _, tc := range []struct {
		name      string
		goVersion string
		files     []string
		copied    bool
		want      []string // copied でないときの、go build のすぐ後ろの引数
	}{
		{"Go 1.14 (etcd 3.4.13)", "1.14", []string{"go.mod", "go.sum", vendored}, true, nil},
		{"Go 1.12 (etcd 3.4.3)", "1.12.12", []string{"go.mod", "go.sum", vendored}, false, []string{"-mod=vendor"}},
		{"Go 1.12 with a listed vendor (etcd 3.4.18)", "1.12", []string{"go.mod", "go.sum", vendored, "vendor/modules.txt"}, false, []string{"-mod=vendor"}},
		{"Go 1.14 with a listed vendor", "1.14", []string{"go.mod", "go.sum", vendored, "vendor/modules.txt"}, false, nil},
		{"no vendor (etcd 3.4.19)", "1.16", []string{"go.mod", "go.sum"}, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := layout(t, tc.files...)
			src := source(dir)
			src.GoVersion = tc.goVersion
			p, err := etcd.Builder{}.Plan(src, etcd.Target)
			if err != nil {
				t.Fatal(err)
			}
			_, args, out, err := runPlan(t, p)
			if err != nil {
				t.Fatalf("run: %v\n%s", err, out)
			}
			copied := filepath.Join(dir, etcd.OutputDir, "build")
			want := slices.Clone(tc.want)
			if tc.copied {
				want = []string{"-mod=mod", "-modfile=" + copied + ".mod"}
			}
			want = slices.Concat([]string{"build", "-gcflags=all=-N -l"}, want,
				[]string{"-ldflags=-X=go.etcd.io/etcd/version.GitSHA=" + commit[:7], "-o", p.Binary, "."})
			if !slices.Equal(args, want) {
				t.Errorf("go args = %q, want %q", args, want)
			}
			for _, ext := range []string{".mod", ".sum"} {
				if _, err := os.Stat(copied + ext); (err == nil) != tc.copied {
					t.Errorf("stat %s: %v, want a copy: %v", copied+ext, err, tc.copied)
				}
			}
		})
	}
}

// Go 1.15 以前の go build は -overlay を受け取らないので、書き換えたソースのビルドは、始める前に理由を付けてエラーにする。
func TestPlanRejectsEditsBeforeOverlay(t *testing.T) {
	src := source(layout(t, "go.mod", "go.sum"))
	src.GoVersion, src.Edit, src.Overlay = "1.14", "e", "/edits/overlay.json"
	if _, err := (etcd.Builder{}).Plan(src, etcd.Target); !errors.Is(err, domain.ErrInvalidArgument) || !strings.Contains(err.Error(), "1.16") {
		t.Errorf("Plan with an edit and Go 1.14: error = %v, want ErrInvalidArgument with the Go version it needs", err)
	}
}

// etcd 3.0 から 3.3 は、cmd/vendor を src に見せた GOPATH でビルドする。リンクの先は、参照先を別の場所に移しても変わらない。
func TestBuildScriptGopathLayout(t *testing.T) {
	dir := layout(t, "main.go", "cmd/vendor/example.com/dep/dep.go")
	src := source(dir)
	src.GoVersion = "1.10.4"
	p, err := etcd.Builder{}.Plan(src, etcd.Target)
	if err != nil {
		t.Fatal(err)
	}
	// 2回目は、前に作ったリンクを作り直す。
	for range 2 {
		ran, args, out, err := runPlan(t, p)
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		if ran != dir {
			t.Errorf("go ran in %q, want %q", ran, dir)
		}
		want := []string{
			"build", "-gcflags=all=-N -l", "-gcflags=runtime=",
			"-ldflags=-X=github.com/coreos/etcd/version.GitSHA=" + commit[:7],
			"-o", p.Binary, "github.com/coreos/etcd",
		}
		if !slices.Equal(args, want) {
			t.Errorf("go args = %q, want %q", args, want)
		}
	}
	gopath := filepath.Join(dir, "_kaidoku", "gopath")
	for _, want := range []string{"GOPATH=" + gopath, "GO111MODULE=off", "CGO_ENABLED=0"} {
		if !slices.Contains(p.Command.Env, want) {
			t.Errorf("env = %q, want it to contain %q", p.Command.Env, want)
		}
	}
	if link, err := os.Readlink(filepath.Join(gopath, "src")); err != nil || link != "../../cmd/vendor" {
		t.Errorf("GOPATH src -> %q (err = %v), want ../../cmd/vendor", link, err)
	}
	if _, err := os.Stat(filepath.Join(gopath, "src", "example.com", "dep", "dep.go")); err != nil {
		t.Errorf("the vendored dependency is not in GOPATH: %v", err)
	}
}

// Go 1.9 以前では、専用の GOROOT に標準ライブラリを用意してから、対象のパッケージを絞らない -gcflags でビルドする。
func TestPlanGopathLayoutBeforePatternFlags(t *testing.T) {
	dir := layout(t, "main.go", "cmd/vendor/example.com/dep/dep.go")
	src := source(dir)
	src.GoVersion = "1.8.7"
	p, err := etcd.Builder{}.Plan(src, etcd.Target)
	if err != nil {
		t.Fatal(err)
	}
	args := p.Command.Args
	if want := misego.Exec(src.GoVersion, "sh", "-c"); !slices.Equal(args[:len(want)], want) {
		t.Errorf("args = %q, want them to start with %q", args, want)
	}
	if !slices.Contains(args, filepath.Join(dir, "_kaidoku", "goroot")) {
		t.Errorf("args = %q, want the isolated GOROOT", args)
	}
	want := []string{
		"go", "build", "-gcflags=-N -l", "-ldflags=-X=github.com/coreos/etcd/version.GitSHA=" + commit[:7],
		"-o", p.Binary, "github.com/coreos/etcd",
	}
	if got := args[len(args)-len(want):]; !slices.Equal(got, want) {
		t.Errorf("args end with %q, want %q", got, want)
	}
}

// どの形にも合わないソース（etcd 2 以前など）は、go を呼ばずに理由を出して終える。
func TestBuildScriptRejectsUnknownLayout(t *testing.T) {
	dir := layout(t, "main.go")
	p, err := etcd.Builder{}.Plan(source(dir), etcd.Target)
	if err != nil {
		t.Fatal(err)
	}
	_, _, out, err := runPlan(t, p)
	if err == nil {
		t.Fatal("got no error for an unknown layout, want an error")
	}
	if !strings.Contains(out, "etcd 2 and older") {
		t.Errorf("output = %q, want the reason", out)
	}
}
