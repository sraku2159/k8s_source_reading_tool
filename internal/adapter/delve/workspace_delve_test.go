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

// etcd の v3.7 と同じに、リポジトリの下の server/ を go.work でビルドしたバイナリでも、リポジトリからの相対パスと行で
// ブレークポイントを置け、スタックのファイルもリポジトリからの相対パスになる（#1073）。
func TestDelveBreakpointInWorkspaceBuild(t *testing.T) {
	if minor, err := delve.GoMinor(testGoToolchain); err != nil {
		t.Fatal(err)
	} else if minor < 18 {
		t.Skipf("%s has no go.work (Go 1.18 added it)", testGoToolchain)
	}
	repo := t.TempDir()
	for name, src := range map[string]string{
		"go.work":       "go 1.18\n\nuse (\n\t./api\n\t./server\n)\n",
		"api/go.mod":    "module example.com/etcd/api\n\ngo 1.18\n",
		"server/go.mod": "module example.com/etcd/server\n\ngo 1.18\n\nrequire example.com/etcd/api v1.0.0\n",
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
