//go:build linux && (amd64 || arm64)

package process_test

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// exitingSource は、起動してすぐ、理由を書いて終了コード 3 で終わるプログラム。
const exitingSource = `package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "unknown flag")
	os.Exit(3)
}
`

// runtimeOf は、main をビルドした good を持つ Runtime を返す。
func runtimeOf(t *testing.T, main string, cfg process.Config) *process.Runtime {
	t.Helper()
	dir := t.TempDir()
	writeSource(t, dir, main)
	r := newRuntime(t, cfg, definition(t, good))
	must(t, r.Build(testContext(t), good, plan(good, source(t, dir, "c1")), domain.Settings{}), "Build")
	return r
}

// 待たせているあいだは1命令も動かず、起動してすぐ終わるプロセスにも、終わる前の PID が返る。動かしたあとの失敗は、
// Start と同じく、終了コードとログに残る。
func TestHeldProcessRunsOnlyAfterRelease(t *testing.T) {
	r := runtimeOf(t, exitingSource, process.Config{})
	ctx := testContext(t)
	states, err := r.States(ctx)
	must(t, err, "States")
	logs, err := r.Logs(ctx, good, domain.LogRun)
	must(t, err, "Logs")
	p, err := r.StartHeld(ctx, good)
	must(t, err, "StartHeld")
	time.Sleep(200 * time.Millisecond)
	if !alive(p.PID) {
		t.Fatal("the held process is not alive")
	}
	if st, err := r.State(ctx, good); err != nil || st != domain.StateInitializing {
		t.Errorf("state while held = %q, %v, want %q", st, err, domain.StateInitializing)
	}
	for drained := false; !drained; {
		select {
		case l := <-logs:
			if !strings.HasPrefix(l.Text, "$ ") {
				t.Errorf("the held process wrote %q", l.Text)
			}
		default:
			drained = true
		}
	}

	if err := r.Release(ctx, good); err == nil {
		t.Error("Release of a process that exits at once succeeded")
	}
	for {
		c := <-states
		if c.Exit == nil {
			continue
		}
		if c.State != domain.StateFailed || c.Exit.Code != 3 {
			t.Errorf("state change on exit = %+v (exit %+v), want failed with code 3", c, *c.Exit)
		}
		break
	}
	if st, err := r.State(ctx, good); err != nil || st != domain.StateFailed {
		t.Errorf("state after exit = %q, %v, want %q", st, err, domain.StateFailed)
	}
	for l := range logs {
		if l.Text == "unknown flag" {
			break
		}
	}
}

// Release を呼ばなくても、HoldLimit で動き出す。間に合わなかったことがログに残り、起動は続く。
func TestHeldProcessRunsAfterTheLimit(t *testing.T) {
	r := runtimeOf(t, componentSource, process.Config{HoldLimit: 10 * time.Millisecond})
	ctx := testContext(t)
	_, err := r.StartHeld(ctx, good)
	must(t, err, "StartHeld")
	logs, err := r.Logs(ctx, good, domain.LogRun)
	must(t, err, "Logs")
	waitLog := func(prefix string) {
		t.Helper()
		for l := range logs {
			if strings.HasPrefix(l.Text, prefix) {
				return
			}
		}
		t.Fatalf("no log line starts with %q", prefix)
	}
	waitLog("version")
	must(t, r.Release(ctx, good), "Release")
	waitLog("started before the attachments were ready")
	if st, err := r.State(ctx, good); err != nil || st != domain.StateRunning {
		t.Errorf("state = %q, %v, want %q", st, err, domain.StateRunning)
	}
}

// デバッガが止めているあいだは、準備の確認の上限（ReadyTimeout）に数えない。
func TestReadyTimeoutExcludesTimeStoppedByADebugger(t *testing.T) {
	const timeout = 500 * time.Millisecond
	r := runtimeOf(t, componentSource, process.Config{ReadyTimeout: timeout})
	ctx := testContext(t)
	p, err := r.StartHeld(ctx, good)
	must(t, err, "StartHeld")

	// 親が自分で ptrace を付けると、止まったことを Runtime の Wait が終わりと取り違えるので、Delve と同じく別のプロセスで付ける。
	debugger := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDebuggerProcess$")
	debugger.Env = append(os.Environ(), "KAIDOKU_DEBUG_PID="+strconv.Itoa(p.PID), "KAIDOKU_DEBUG_FOR="+(3*timeout).String())
	out, err := debugger.StdoutPipe()
	must(t, err, "StdoutPipe")
	must(t, debugger.Start(), "start the debugger")
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "stopped\n" {
		t.Fatalf("the debugger said %q, %v", line, err)
	}
	must(t, r.Release(ctx, good), "Release while a debugger stops the process")
	must(t, debugger.Wait(), "debugger")
}

// TestDebuggerProcess は、テストではなく、上のテストが別のプロセスとして動かすデバッガの役。
func TestDebuggerProcess(t *testing.T) {
	pid, err := strconv.Atoi(os.Getenv("KAIDOKU_DEBUG_PID"))
	if err != nil {
		t.Skip("runs only as the debugger of another test")
	}
	d, err := time.ParseDuration(os.Getenv("KAIDOKU_DEBUG_FOR"))
	must(t, err, "KAIDOKU_DEBUG_FOR")
	runtime.LockOSThread() // ptrace の要求は、取り付けたスレッドからしか出せない
	defer runtime.UnlockOSThread()
	must(t, unix.PtraceAttach(pid), "attach")
	_, err = unix.Wait4(pid, nil, unix.WALL, nil)
	must(t, err, "wait")
	fmt.Println("stopped")
	time.Sleep(d)
	must(t, unix.PtraceDetach(pid), "detach")
}
