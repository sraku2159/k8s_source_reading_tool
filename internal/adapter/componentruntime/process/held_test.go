//go:build linux && (amd64 || arm64)

package process_test

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// Release を呼ぶ前にプロセスが終わっていても、Release は起動の失敗を返し、終了コードの変化のあとに失敗の理由を流す。
func TestReleaseReportsAnExitBeforeIt(t *testing.T) {
	r := runtimeOf(t, exitingSource, process.Config{HoldLimit: time.Millisecond})
	ctx := testContext(t)
	states, err := r.States(ctx)
	must(t, err, "States")
	startAndExit := func() {
		t.Helper()
		_, err := r.StartHeld(ctx, good)
		must(t, err, "StartHeld")
		if c := <-states; c.State != domain.StateInitializing {
			t.Fatalf("got first change %+v, want initializing", c)
		}
		if c := <-states; c.State != domain.StateFailed || c.Exit == nil || c.Exit.Code != 3 {
			t.Fatalf("got second change %+v, want failed with exit code 3", c)
		}
	}

	startAndExit()
	const reason = "exited before it became ready"
	if err := r.Release(ctx, good); err == nil || errors.Is(err, domain.ErrNotReady) || !strings.Contains(err.Error(), reason) {
		t.Errorf("Release after the exit = %v, want %q", err, reason)
	}
	select {
	case c := <-states:
		if c.State != domain.StateFailed || c.Exit != nil || c.Reason != "start: "+reason {
			t.Errorf("got third change %+v, want failed with the reason %q", c, "start: "+reason)
		}
	default:
		t.Error("Release did not report the failed start")
	}
	// 失敗は1回だけ流す。
	if err := r.Release(ctx, good); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("second Release = %v, want ErrNotReady", err)
	}

	// 止めたあとは、動かすものがない。
	startAndExit()
	must(t, r.Stop(ctx, good), "Stop")
	if err := r.Release(ctx, good); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("Release after Stop = %v, want ErrNotReady", err)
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

// waitingSource は、gate のファイルができるまで準備をしない componentSource を返す。Yama の ptrace_scope が 1 のマシン（GitHub の
// ランナーなど）でも、祖先でないデバッガの役がアタッチできるようにしてから待つ（PR_SET_PTRACER_ANY）。本番のコンテナでは
// CAP_SYS_PTRACE でアタッチするので要らない。Yama がなければ EINVAL になるが、そのときは何もしなくてよい。
func waitingSource(gate string) string {
	src := strings.Replace(componentSource, `"syscall"`, "\"syscall\"\n\t\"time\"", 1)
	return strings.Replace(src, "func main() {\n", fmt.Sprintf(`func main() {
	syscall.RawSyscall(syscall.SYS_PRCTL, 0x59616d61, ^uintptr(0), 0)
	fmt.Println("waiting for the gate")
	for {
		if _, err := os.Stat(%q); err == nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
`, gate), 1)
}

// デバッガが止めているあいだは、準備の確認の上限（ReadyTimeout）に数えない。
func TestReadyTimeoutExcludesTimeStoppedByADebugger(t *testing.T) {
	const timeout = 2 * time.Second
	gate := filepath.Join(t.TempDir(), "gate")
	r := runtimeOf(t, waitingSource(gate), process.Config{ReadyTimeout: timeout})
	ctx := testContext(t)
	logs, err := r.Logs(ctx, good, domain.LogRun)
	must(t, err, "Logs")
	p, err := r.StartHeld(ctx, good)
	must(t, err, "StartHeld")
	released := make(chan error, 1)
	go func() { released <- r.Release(ctx, good) }()
	for l := range logs {
		if l.Text == "waiting for the gate" {
			break
		}
	}

	// 親が自分で ptrace を付けると、止まったことを Runtime の Wait が終わりと取り違えるので、Delve と同じく別のプロセスで付ける。
	debugger := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDebuggerProcess$")
	debugger.Env = append(os.Environ(), "KAIDOKU_DEBUG_PID="+strconv.Itoa(p.PID), "KAIDOKU_DEBUG_FOR="+(timeout+500*time.Millisecond).String())
	out, err := debugger.StdoutPipe()
	must(t, err, "StdoutPipe")
	must(t, debugger.Start(), "start the debugger")
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "stopped\n" {
		t.Fatalf("the debugger said %q, %v", line, err)
	}
	must(t, os.WriteFile(gate, nil, 0o600), "open the gate")
	must(t, <-released, "Release while a debugger stops the process")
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
	runtime.LockOSThread() // ptrace の要求は、アタッチしたスレッドからしか出せない
	defer runtime.UnlockOSThread()
	threads := map[int]bool{}
	for added := true; added; { // 止めるあいだに増えたスレッドも止める
		added = false
		tasks, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", pid))
		must(t, err, "list the threads")
		for _, task := range tasks {
			tid, err := strconv.Atoi(task.Name())
			must(t, err, "thread ID")
			if threads[tid] {
				continue
			}
			must(t, unix.PtraceAttach(tid), "attach")
			_, err = unix.Wait4(tid, nil, unix.WALL, nil)
			must(t, err, "wait")
			threads[tid], added = true, true
		}
	}
	fmt.Println("stopped")
	time.Sleep(d)
	for tid := range threads {
		must(t, unix.PtraceDetach(tid), "detach")
	}
}
