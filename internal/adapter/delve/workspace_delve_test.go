//go:build delve_v1_26 || delve_v1_27 || delve_old

package delve_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// etcd と同じに、リポジトリの下の server/ を、隣の api/ のモジュールと一緒にビルドしたバイナリでも、リポジトリからの相対パスと行で
// ブレークポイントを置け、スタックのファイルもリポジトリからの相対パスになる（#1073）。api/ の読み方は、go.work のある Go 1.18
// からは etcd v3.7 と同じ go.work、その前は v3.6 以前と同じ replace にする。
func TestDelveBreakpointInMultiModuleBuild(t *testing.T) {
	minor, err := delve.GoMinor(testGoToolchain)
	if err != nil {
		t.Fatal(err)
	}
	// replace の相対パスは、Go 1.13 から入ったバイナリのビルドの情報から読む。server/ を別のモジュールにした etcd（v3.5 から）の
	// ビルドには Go 1.16 以上が要るので、それより古い Go では確かめることがない。
	if minor < 13 {
		t.Logf("%s cannot build etcd with server/ as its own module", testGoToolchain)
		return
	}
	goWork, replace := "go 1.18\n\nuse (\n\t./api\n\t./server\n)\n", ""
	if minor < 18 {
		goWork, replace = "", "\nreplace example.com/etcd/api => ../api\n"
	}
	repo := t.TempDir()
	for name, src := range map[string]string{
		"go.work":       goWork,
		"api/go.mod":    "module example.com/etcd/api\n\ngo 1.16\n",
		"server/go.mod": "module example.com/etcd/server\n\ngo 1.16\n\nrequire example.com/etcd/api v1.0.0\n" + replace,
		"api/api.go": `package api

func Call(f func(string) int, s string) int {
	return f(s)
}
`,
		"server/main.go": `package main

import (
	"bufio"
	"fmt"
	"os"

	"example.com/etcd/api"
	"example.com/etcd/server/txn"
)

func main() {
	for sc := bufio.NewScanner(os.Stdin); sc.Scan(); {
		fmt.Println(api.Call(txn.Txn, sc.Text()))
	}
}
`,
		"server/txn/txn.go": `package txn

func Txn(key string) int {
	n := len(key)
	return n
}
`,
	} {
		if src == "" {
			continue
		}
		file := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(t.TempDir(), "server")
	build := exec.Command("go", "build", "-gcflags=all=-N -l", "-o", bin, ".")
	build.Dir = filepath.Join(repo, "server")
	build.Env = append(os.Environ(), "GOTOOLCHAIN="+testGoToolchain, "GOWORK=", "GOFLAGS=")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	cmd := exec.Command(bin)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	s, err := newDebugger(t, t.TempDir()).Attach(ctx, domain.Process{Component: "etcd", PID: cmd.Process.Pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(ctx)
	if _, err := s.SetBreakpoint(ctx, domain.Location{File: "server/txn/txn.go", Line: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := stdin.Write([]byte("web\n")); err != nil {
		t.Fatal(err)
	}
	stack, _, err := s.Stack(ctx, waitStop(t, s).Goroutine, 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"server/txn/txn.go", "api/api.go", "server/main.go"}
	for i, file := range want {
		if i >= len(stack) || stack[i].File != file {
			t.Errorf("stack = %+v, want files %v", stack, want)
			break
		}
	}
	if err := s.Continue(ctx); err != nil {
		t.Fatal(err)
	}
}
