//go:build delve_v1_26 || delve_v1_27 || delve_old

package delve_test

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// targetGo は、testGoToolchain の go コマンドのパスを返す。GO111MODULE=off では GOTOOLCHAIN による切り替えが効かないので、
// go コマンドそのものを使う。
func targetGo(t *testing.T) string {
	t.Helper()
	cmd := exec.Command("go", "env", "GOROOT")
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN="+testGoToolchain)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("find %s: %v", testGoToolchain, err)
	}
	return filepath.Join(strings.TrimSpace(string(out)), "bin", "go")
}

// GOPATH の形でビルドしたバイナリでは、vendor の下のパッケージの関数の名前に example.com/app/vendor/ が付く
// （Kubernetes の v1.24 以前と同じ）。リポジトリでの名前のまま、ブレークポイントを置ける。
func TestDelveBreakpointInVendoredPackage(t *testing.T) {
	gopath := t.TempDir()
	app := filepath.Join(gopath, "src", "example.com", "app")
	for name, src := range map[string]string{
		"main.go": `package main

import (
	"bufio"
	"fmt"
	"os"

	"example.com/lib/queue"
)

func main() {
	for sc := bufio.NewScanner(os.Stdin); sc.Scan(); {
		fmt.Println((&queue.Type{}).Add(sc.Text()))
	}
}
`,
		"vendor/example.com/lib/queue/queue.go": `package queue

type Type struct{ items []string }

func (q *Type) Add(item string) int {
	q.items = append(q.items, item)
	return len(q.items)
}
`,
	} {
		path := filepath.Join(app, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(gopath, "app")
	build := exec.Command(targetGo(t), "build", "-gcflags=all=-N -l", "-o", bin, ".")
	build.Dir = app
	build.Env = append(os.Environ(), "GO111MODULE=off", "GOWORK=off", "GOFLAGS=", "GOPATH="+gopath)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	cmd := exec.Command(bin)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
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
	s, err := newDebugger(t, t.TempDir()).Attach(ctx, domain.Process{Component: "app", PID: cmd.Process.Pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(ctx)
	bp, err := s.SetBreakpoint(ctx, domain.Location{Function: "example.com/lib/queue.(*Type).Add"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stdin.Write([]byte("web\n")); err != nil {
		t.Fatal(err)
	}
	if stop := waitStop(t, s); stop.Breakpoint != bp.ID {
		t.Errorf("stop = %+v, want breakpoint %q", stop, bp.ID)
	}
	if err := s.Continue(ctx); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "1\n" {
		t.Errorf("the app answered %q, %v after Continue, want 1", line, err)
	}
}
