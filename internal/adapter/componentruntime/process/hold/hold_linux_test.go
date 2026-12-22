//go:build linux && (amd64 || arm64)

package hold_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process/hold"
)

// target は testdata/target をビルドしたバイナリのパスを返す。KAIDOKU_HOLD_TARGET があれば、それを使う（go コマンドの
// ない環境で、ビルドしたテストを動かすため）。
func target(t *testing.T, flags ...string) string {
	t.Helper()
	if p := os.Getenv("KAIDOKU_HOLD_TARGET"); p != "" {
		return p
	}
	bin := filepath.Join(t.TempDir(), "target")
	if out, err := exec.Command("go", append(append([]string{"build"}, flags...), "-o", bin, "./testdata/target")...).CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

type held struct {
	*hold.Hold
	cmd  *exec.Cmd
	out  *output
	done chan struct{}
}

// output は、動いているあいだも読める出力。
type output struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

func start(t *testing.T, bin string, limit time.Duration) *held {
	t.Helper()
	return startWith(t, bin, limit)
}

func startWith(t *testing.T, bin string, limit time.Duration, env ...string) *held {
	t.Helper()
	h := &held{cmd: exec.Command(bin, "a", "b c"), out: &output{}, done: make(chan struct{})}
	h.cmd.Env = append(append(os.Environ(), "HOLD_TEST=env"), env...)
	h.cmd.Stdout, h.cmd.Stderr = h.out, h.out
	h.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var err error
	if h.Hold, err = hold.Start(h.cmd, limit); err != nil {
		t.Fatalf("Start: %v", err)
	}
	go func() {
		defer close(h.done)
		_ = h.cmd.Wait()
	}()
	t.Cleanup(func() {
		_ = h.cmd.Process.Kill()
		<-h.done
	})
	return h
}

// finished は、対象が最後まで正しく動いて終わったことを確かめる。
func (h *held) finished(t *testing.T) {
	t.Helper()
	select {
	case <-h.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the process did not run")
	}
	if got, want := h.cmd.ProcessState.ExitCode(), 3; got != want {
		t.Errorf("exit code = %d, want %d (output %q)", got, want, h.out)
	}
	if got, want := h.out.String(), "started\n[a b c] env\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

func (h *held) waiting(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case <-h.done:
		t.Fatalf("the process ran before Release (output %q)", h.out)
	case <-time.After(d):
	}
}

func TestHoldsUntilRelease(t *testing.T) {
	bin := target(t)
	for i := range 20 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			h := start(t, bin, time.Minute)
			exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", h.cmd.Process.Pid))
			if err != nil || exe != bin {
				t.Errorf("exe = %q, %v, want %q", exe, err, bin)
			}
			h.waiting(t, 100*time.Millisecond)
			if err := h.Release(); err != nil {
				t.Fatalf("Release: %v", err)
			}
			h.finished(t)
			if err := h.Release(); err != nil {
				t.Errorf("second Release: %v", err)
			}
		})
	}
}

// 待たせた側が Release を呼ばなくても、上限で動き出す。あとから Release を呼ぶと、待っていなかったことが分かる。
func TestRunsAfterTheLimit(t *testing.T) {
	h := start(t, target(t), 50*time.Millisecond)
	h.finished(t)
	if err := h.Release(); !errors.Is(err, hold.ErrNotHeld) {
		t.Errorf("Release after exit = %v, want %v", err, hold.ErrNotHeld)
	}
}

// 上限で動き出して、まだ動いているプロセスに Release を呼んでも、その動きは変わらず、待っていなかったことが分かる。
func TestReleaseAfterTheLimitWhileRunning(t *testing.T) {
	h := startWith(t, target(t), time.Millisecond, "HOLD_TEST_SLEEP=1s")
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(h.out.String(), "started"); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the process did not start running after the limit")
		}
	}
	if err := h.Release(); !errors.Is(err, hold.ErrNotHeld) {
		t.Errorf("Release of a running process = %v, want %v", err, hold.ErrNotHeld)
	}
	h.finished(t)
}

// 途中でジョブ制御の停止と再開があっても待ち続ける（Delve が付いて動かしたときと同じ道）。
func TestKeepsHoldingAcrossStopAndContinue(t *testing.T) {
	h := start(t, target(t), time.Minute)
	for _, s := range []syscall.Signal{unix.SIGSTOP, unix.SIGCONT, unix.SIGSTOP, unix.SIGCONT} {
		if err := unix.Kill(h.cmd.Process.Pid, s); err != nil {
			t.Fatal(err)
		}
		h.waiting(t, 30*time.Millisecond)
	}
	if err := h.Release(); err != nil {
		t.Fatal(err)
	}
	h.finished(t)
}

// 待たせているあいだに止めたら、ほかのプロセスと同じに終わる。
func TestCanBeKilledWhileHeld(t *testing.T) {
	h := start(t, target(t), time.Minute)
	if err := unix.Kill(-h.cmd.Process.Pid, unix.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		t.Fatal("SIGTERM did not end the held process")
	}
	if err := h.Release(); !errors.Is(err, hold.ErrNotHeld) {
		t.Errorf("Release after kill = %v, want %v", err, hold.ErrNotHeld)
	}
}

func TestStartReturnsTheErrorOfTheCommand(t *testing.T) {
	_, err := hold.Start(exec.Command(filepath.Join(t.TempDir(), "none")), time.Minute)
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Start = %v, want %v", err, os.ErrNotExist)
	}
}

// 位置独立の実行ファイルと、動的リンクの実行ファイル（最初の命令がリンカーのもの）でも待たせられる。
func TestHoldsOtherKindsOfExecutables(t *testing.T) {
	if os.Getenv("KAIDOKU_HOLD_TARGET") != "" {
		t.Skip("needs the go command")
	}
	for _, flags := range []string{"-buildmode=pie", "-buildmode=pie -ldflags=-linkmode=external"} {
		t.Run(flags, func(t *testing.T) {
			if strings.Contains(flags, "external") {
				if _, err := exec.LookPath("gcc"); err != nil {
					t.Skip("needs gcc")
				}
			}
			h := start(t, target(t, strings.Fields(flags)...), time.Minute)
			h.waiting(t, 50*time.Millisecond)
			if err := h.Release(); err != nil {
				t.Fatal(err)
			}
			h.finished(t)
		})
	}
}
