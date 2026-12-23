package goroot_test

import (
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/internal/goroot"
)

// fakeGo は、go コマンドの代わり。go env は環境変数か、インストール先を答える。go install は、使った GOROOT の pkg に、渡された引数を
// 書いたファイルを置く。FAIL_INSTALL があれば、置いたあとに失敗する。
const fakeGo = `#!/bin/sh
case "$1 $2" in
"env GOROOT") echo "${GOROOT:-@shared@}" ;;
"version ") echo "go version go1.8.7 linux/arm64" ;;
"env GOOS") echo linux ;;
"env GOARCH") echo arm64 ;;
"install -installsuffix") mkdir -p "$GOROOT/pkg/linux_arm64_$3" && echo "cgo=$CGO_ENABLED $*" >"$GOROOT/pkg/linux_arm64_$3/fmt.a" ;;
"install std")
  mkdir -p "$GOROOT/pkg/linux_arm64" && echo "cgo=$CGO_ENABLED $*" >"$GOROOT/pkg/linux_arm64/fmt.a"
  [ -z "$FAIL_INSTALL" ] || exit 1 ;;
*) echo "unexpected: $*" >&2; exit 2 ;;
esac
`

// newShared は、共有の Go のインストール先を作る。前に書き換えられた標準ライブラリ（pkg/linux_arm64_cgo）もある。
func newShared(t *testing.T) string {
	t.Helper()
	shared := filepath.Join(t.TempDir(), "shared go")
	for name, content := range map[string]string{
		"bin/go":                  strings.ReplaceAll(fakeGo, "@shared@", shared),
		"VERSION":                 "go1.8.7", // 改行はない。
		"src/fmt/print.go":        "package fmt\n",
		"pkg/tool/compile":        "tool\n",
		"pkg/include/funcdata.h":  "include\n",
		"pkg/linux_arm64/fmt.a":   "shared\n",
		"pkg/linux_arm64_cgo/a.a": "broken by another build\n",
	} {
		path := filepath.Join(shared, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return shared
}

// run は、共有の Go を PATH に置いて、goroot.Command のコマンドを動かす。
func run(t *testing.T, shared, dir, suffix string, env []string, command ...string) (string, error) {
	t.Helper()
	args := goroot.Command(dir, suffix, command...)
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append([]string{"PATH=" + filepath.Join(shared, "bin") + ":" + os.Getenv("PATH")}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// contents は、dir の下のファイルの中身を、相対パスで引けるようにして返す。
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(path)
		out[strings.TrimPrefix(path, dir+"/")] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// コマンドは専用の GOROOT の Go で動き、標準ライブラリはそこに用意したものだけになる。共有の Go は変わらない。
func TestCommandPreparesAnIsolatedGoroot(t *testing.T) {
	shared := newShared(t)
	before := contents(t, shared)
	dir := filepath.Join(t.TempDir(), "source dir", "goroot")
	const script = `echo "GOROOT=$GOROOT go=$(command -v go) arg=$1"; cat "$GOROOT/src/fmt/print.go" "$GOROOT/pkg/tool/compile"`
	out, err := run(t, shared, dir, "cgo", nil, "sh", "-c", script, "sh", "-N -l")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if want := "GOROOT=" + dir + " go=" + dir + "/bin/go arg=-N -l\npackage fmt\ntool\n"; !strings.HasSuffix(out, want) {
		t.Errorf("output = %q, want it to end with %q", out, want)
	}
	got := contents(t, dir)
	delete(got, "kaidoku-ready")
	want := map[string]string{
		"pkg/linux_arm64/fmt.a":     "cgo=0 install std\n",
		"pkg/linux_arm64_cgo/fmt.a": "cgo=0 install -installsuffix cgo std\n",
	}
	if !maps.Equal(got, want) {
		t.Errorf("isolated GOROOT = %q, want %q", got, want)
	}
	if after := contents(t, shared); !maps.Equal(after, before) {
		t.Errorf("shared Go = %q, want it unchanged: %q", after, before)
	}
}

// 用意できていれば使い回し、途中で失敗したものと、違う Go で用意したものは作り直す。
func TestCommandReusesOnlyACompleteGoroot(t *testing.T) {
	shared := newShared(t)
	dir := filepath.Join(t.TempDir(), "goroot")
	if out, err := run(t, shared, dir, "", []string{"FAIL_INSTALL=1"}, "true"); err == nil {
		t.Fatalf("the command ran although the standard library was not prepared: %s", out)
	}
	const preparing = "preparing the standard library"
	for _, step := range []struct {
		name, suffix string
		shared       string
		prepares     bool
	}{
		{"after a failure", "", shared, true},
		{"again", "", shared, false},
		{"with an install suffix", "cgo", shared, true},
		{"with another Go", "cgo", newShared(t), true},
	} {
		out, err := run(t, step.shared, dir, step.suffix, nil, "true")
		if err != nil {
			t.Fatalf("%s: %v\n%s", step.name, err, out)
		}
		if got := strings.Contains(out, preparing); got != step.prepares {
			t.Errorf("%s: prepared = %v, want %v (%s)", step.name, got, step.prepares, out)
		}
	}
}

// 環境変数 GOROOT が別の Go を指していても、PATH の Go のインストール先を使う。
func TestCommandIgnoresGOROOT(t *testing.T) {
	shared, other, dir := newShared(t), newShared(t), filepath.Join(t.TempDir(), "goroot")
	if out, err := run(t, shared, dir, "", []string{"GOROOT=" + other}, "true"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, err := os.Readlink(filepath.Join(dir, "src")); err != nil || got != filepath.Join(shared, "src") {
		t.Errorf("src -> %q, %v, want the Go in PATH: %s", got, err, shared)
	}
}

// go コマンドが別の場所にある（包んだもの）ときは、go の答える GOROOT を使う。それが違うバージョンなら、混ぜずに止める。
func TestCommandRejectsAnotherGo(t *testing.T) {
	shared, other, dir := newShared(t), newShared(t), filepath.Join(t.TempDir(), "goroot")
	wrapper := filepath.Join(t.TempDir(), "wrapper")
	if err := os.CopyFS(filepath.Join(wrapper, "bin"), os.DirFS(filepath.Join(shared, "bin"))); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, wrapper, dir, "", []string{"GOROOT=" + other}, "true"); err != nil {
		t.Fatalf("with a Go of the same version: %v\n%s", err, out)
	}
	dir += "-other"
	if err := os.WriteFile(filepath.Join(other, "VERSION"), []byte("go1.27.4\ntime 2026-01-01T00:00:00Z\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, wrapper, dir, "", []string{"GOROOT=" + other}, "true")
	if err == nil || !strings.Contains(out, "is not the Go in PATH") {
		t.Errorf("err = %v, output = %q, want an error about the version", err, out)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("%s was prepared (err = %v)", dir, err)
	}
}

// 用意したあとのコマンドの失敗は、そのまま返す。
func TestCommandReturnsTheExitStatus(t *testing.T) {
	out, err := run(t, newShared(t), filepath.Join(t.TempDir(), "goroot"), "", nil, "sh", "-c", "exit 7")
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 7 {
		t.Errorf("err = %v, want exit status 7\n%s", err, out)
	}
}
