//go:build linux

package process_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// tracerEnv があると、このテストのバイナリは、その PID に ptrace で取り付き、出来事を受け取らずに待つだけのプロセスになる
// （止まったままの Delve の代わり）。
const tracerEnv = "KAIDOKU_TEST_TRACE_PID"

func TestMain(m *testing.M) {
	if pid := os.Getenv(tracerEnv); pid != "" {
		traceAndIgnore(pid)
		return
	}
	os.Exit(m.Run())
}

func traceAndIgnore(s string) {
	runtime.LockOSThread() // ptrace は、アタッチしたスレッドのもの
	pid, err := strconv.Atoi(s)
	if err == nil {
		err = syscall.PtraceAttach(pid)
	}
	if errors.Is(err, syscall.EPERM) {
		fmt.Println("denied")
		return
	}
	if err != nil {
		fmt.Println("failed:", err)
		return
	}
	fmt.Println("attached")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n') // 標準入力が閉じるか、kill されるまで待つ
}

// attachTracer は、pid にアタッチしたまま何もしないプロセスを始めて返す。ptrace が許されていなければテストを飛ばす。
func attachTracer(t *testing.T, pid int) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	must(t, err, "executable")
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), tracerEnv+"="+strconv.Itoa(pid))
	_, err = cmd.StdinPipe()
	must(t, err, "stdin")
	out, err := cmd.StdoutPipe()
	must(t, err, "stdout")
	must(t, cmd.Start(), "start the tracer")
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	line, _ := bufio.NewReader(out).ReadString('\n')
	switch strings.TrimSpace(line) {
	case "attached":
		return cmd
	case "denied":
		t.Skip("ptrace of another process is not permitted here")
	}
	t.Fatalf("tracer: %q", line)
	return nil
}

// TestStopOfATracedProcess は、ほかのプロセスが ptrace でアタッチしたままのプロセスを止めると、いつまでも待たずに、だれが
// アタッチしているかを知らせることと、アタッチしたプロセスがいなくなれば、止め直さなくても停止になり、また起動できることを確かめる。
func TestStopOfATracedProcess(t *testing.T) {
	ctx := testContext(t)
	r := newRuntime(t, process.Config{StopTimeout: 200 * time.Millisecond, KillTimeout: 200 * time.Millisecond}, definition(t, good))
	must(t, r.Build(ctx, good, plan(good, goodSource(t)), domain.Settings{}), "Build")
	p, err := r.Start(ctx, good)
	must(t, err, "Start")
	tracer := attachTracer(t, p.PID)
	changes, err := r.States(ctx)
	must(t, err, "States")

	stopped := make(chan error, 1)
	go func() { stopped <- r.Stop(ctx, good) }()
	select {
	case err = <-stopped:
	case <-time.After(20 * time.Second):
		t.Fatal("Stop did not return while another process traced the component")
	}
	who := fmt.Sprintf("process %d (", tracer.Process.Pid)
	if err == nil || !strings.Contains(err.Error(), who) {
		t.Fatalf("Stop = %v, want an error that names %q", err, who)
	}
	if st, _ := r.State(ctx, good); st != domain.StateShuttingDown {
		t.Errorf("State = %q, want %q", st, domain.StateShuttingDown)
	}
	waitChange(t, changes, func(c domain.StateChange) bool {
		return c.State == domain.StateShuttingDown && strings.Contains(c.Reason, who)
	})

	if p, err := r.Start(ctx, good); err == nil || !strings.Contains(err.Error(), who) {
		t.Errorf("Start before it has stopped = %+v, %v, want an error that names %q", p, err, who)
	}

	must(t, tracer.Process.Kill(), "kill the tracer")
	waitChange(t, changes, func(c domain.StateChange) bool { return c.State == domain.StateStopped })
	must(t, r.Stop(ctx, good), "Stop again")
	if _, err := r.Start(ctx, good); err != nil {
		t.Errorf("Start after the tracer went away: %v", err)
	}
}

// TestAbortedStartOfATracedProcess は、起動の途中のプロセスに、ほかのプロセスが ptrace でアタッチしていて、起動をやめても止め終えられない
// ときも、残っていることを覚えていて、止めたことにしたり、2つ目を起動したりしないことを確かめる。
func TestAbortedStartOfATracedProcess(t *testing.T) {
	ctx := testContext(t)
	r := newRuntime(t, process.Config{StopTimeout: 200 * time.Millisecond, KillTimeout: 200 * time.Millisecond}, definition(t, good))
	must(t, r.Build(ctx, good, plan(good, goodSource(t)), domain.Settings{}), "Build")
	p, err := r.StartHeld(ctx, good)
	must(t, err, "StartHeld")
	tracer := attachTracer(t, p.PID)
	changes, err := r.States(ctx)
	must(t, err, "States")
	who := fmt.Sprintf("process %d (", tracer.Process.Pid)

	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if err := r.Release(short, good); err == nil || !strings.Contains(err.Error(), who) {
		t.Fatalf("Release = %v, want an error that names %q", err, who)
	}
	if st, _ := r.State(ctx, good); st != domain.StateShuttingDown {
		t.Errorf("State = %q, want %q", st, domain.StateShuttingDown)
	}
	if err := r.Stop(ctx, good); err == nil {
		t.Error("Stop succeeded while the process remained")
	}
	if p, err := r.Start(ctx, good); err == nil {
		t.Errorf("Start = %+v while the previous process remained", p)
	}

	must(t, tracer.Process.Kill(), "kill the tracer")
	waitChange(t, changes, func(c domain.StateChange) bool { return c.State == domain.StateStopped })
	if _, err := r.Start(ctx, good); err != nil {
		t.Errorf("Start after the tracer went away: %v", err)
	}
}

// waitChange は、want を満たす変化が流れてくるまで待つ。
func waitChange(t *testing.T, changes <-chan domain.StateChange, want func(domain.StateChange) bool) {
	t.Helper()
	limit := time.After(20 * time.Second)
	for {
		select {
		case c, ok := <-changes:
			if !ok {
				t.Fatal("the stream of state changes ended")
			}
			if want(c) {
				return
			}
		case <-limit:
			t.Fatal("the expected state change did not come")
		}
	}
}
