//go:build linux

package procdump

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func startSleep(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd.Process.Pid
}

func expectState(t *testing.T, pid int, stopped bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s, err := procState(pid)
		if err != nil {
			t.Fatal(err)
		}
		if (s == 'T') == stopped {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process %d is in state %c, want stopped=%t", pid, s, stopped)
		}
		time.Sleep(time.Millisecond)
	}
}

// Freeze はすべてを止め、止まってから返す。Thaw で動く。もうないプロセスは Thaw で飛ばす。
func TestFreezeAndThaw(t *testing.T) {
	a, b := startSleep(t), startSleep(t)
	d := New(Config{})
	ctx := context.Background()
	if err := d.Freeze(ctx, []int{a, b}); err != nil {
		t.Fatalf("Freeze: %v", err)
	}
	for _, pid := range []int{a, b} {
		if s, _ := procState(pid); s != 'T' {
			t.Errorf("process %d is in state %c right after Freeze, want T", pid, s)
		}
	}
	if err := d.Thaw(ctx, []int{a, b}); err != nil {
		t.Fatalf("Thaw: %v", err)
	}
	expectState(t, a, false)
	expectState(t, b, false)
	if err := d.Thaw(ctx, []int{1 << 30}); err != nil {
		t.Errorf("Thaw of a missing process: %v", err)
	}
	if err := d.Freeze(ctx, []int{1 << 30}); err == nil {
		t.Error("Freeze of a missing process succeeded")
	}
}

// Dump は止めたプロセスのダンプを 0600 で書き、プロセスは止めたまま残す。
func TestDump(t *testing.T) {
	if _, err := exec.LookPath(DefaultGcore); err != nil {
		t.Skip("gcore is not installed")
	}
	pid := startSleep(t)
	d := New(Config{})
	ctx := context.Background()
	if err := d.Freeze(ctx, []int{pid}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Thaw(ctx, []int{pid}) })
	core := filepath.Join(t.TempDir(), "sleep.core")
	if err := d.Dump(ctx, pid, core); err != nil {
		t.Fatalf("Dump: %v", err)
	}
	info, err := os.Stat(core)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() == 0 || info.Mode().Perm() != 0o600 {
		t.Errorf("core is %d bytes with mode %o, want a non-empty file with mode 600", info.Size(), info.Mode().Perm())
	}
	if entries, _ := os.ReadDir(filepath.Dir(core)); len(entries) != 1 {
		t.Errorf("the directory has %d entries, want only the core", len(entries))
	}
	expectState(t, pid, true)
}

// gcore が失敗したら、半端なファイルを残さずエラーを返す。
func TestDumpFailure(t *testing.T) {
	d := New(Config{Gcore: "false"})
	core := filepath.Join(t.TempDir(), "x.core")
	if err := d.Dump(context.Background(), os.Getpid(), core); err == nil {
		t.Fatal("Dump succeeded")
	}
	if entries, _ := os.ReadDir(filepath.Dir(core)); len(entries) != 0 {
		t.Errorf("a failed dump left %d files", len(entries))
	}
}

func TestProcStateReadsAfterTheCommandName(t *testing.T) {
	if s, err := procState(os.Getpid()); err != nil || (s != 'R' && s != 'S') {
		t.Errorf("procState(self) = %c, %v", s, err)
	}
}

// gcore が書いているあいだも、ダンプは所有者だけが入れるディレクトリの中にある（umask が 022 でも）。
func TestDumpWritesInsideAPrivateDirectory(t *testing.T) {
	dir := t.TempDir()
	seen := filepath.Join(dir, "seen")
	// フェイクの gcore: 書く先のディレクトリの権限を seen に残し、ファイルを書く。
	gcore := filepath.Join(dir, "gcore")
	script := "#!/bin/sh\nset -e\nprefix=$2\nstat -c %a \"$(dirname \"$prefix\")\" > " + seen + "\necho core > \"$prefix.$3\"\n"
	if err := os.WriteFile(gcore, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "snap")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	core := filepath.Join(out, "x.core")
	if err := New(Config{Gcore: gcore}).Dump(context.Background(), os.Getpid(), core); err != nil {
		t.Fatalf("Dump: %v", err)
	}
	b, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(b)); got != "700" {
		t.Errorf("gcore wrote into a directory with mode %s, want 700", got)
	}
	if info, err := os.Stat(core); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("core: %v, %v", info, err)
	}
	if entries, _ := os.ReadDir(out); len(entries) != 1 {
		t.Errorf("the directory has %d entries, want only the core", len(entries))
	}
}

// 0 以下の PID には何も送らない（kill はプロセスグループやすべてのプロセスに届く）。
func TestRejectsNonPositivePIDs(t *testing.T) {
	d := New(Config{Gcore: "false"})
	ctx := context.Background()
	for _, pid := range []int{0, -1} {
		if err := d.Freeze(ctx, []int{pid}); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Freeze(%d): got %v, want ErrInvalidArgument", pid, err)
		}
		if err := d.Thaw(ctx, []int{pid}); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Thaw(%d): got %v, want ErrInvalidArgument", pid, err)
		}
		if err := d.Dump(ctx, pid, filepath.Join(t.TempDir(), "x.core")); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Dump(%d): got %v, want ErrInvalidArgument", pid, err)
		}
	}
}
