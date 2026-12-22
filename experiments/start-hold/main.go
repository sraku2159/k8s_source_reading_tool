//go:build linux && (amd64 || arm64)

// Command start-hold は、実験 0030 の道具。すぐ終わるプログラムに、eBPF の uprobe と Delve のブレークポイントを
// 起動の最初から付ける方法を比べる。使い方は README.md。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process/hold"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

type held struct {
	cmd     *exec.Cmd
	release func() error
}

// plain は、止めずに起動する（いまの動き）。
func plain(bin string) (*held, error) {
	cmd := exec.Command(bin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &held{cmd, func() error { return nil }}, cmd.Start()
}

// startTraced は、PTRACE_TRACEME で起動し、exec の直後（最初の命令の前）の停止で f を呼ぶ。f が外す。
func startTraced(bin string, f func(pid int) error) (*exec.Cmd, error) {
	runtime.LockOSThread() // ptrace の要求は、起動したスレッドからしか出せない
	defer runtime.UnlockOSThread()
	cmd := exec.Command(bin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Ptrace: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var st unix.WaitStatus
	if _, err := unix.Wait4(cmd.Process.Pid, &st, unix.WALL, nil); err != nil {
		return nil, err
	}
	if !st.Stopped() || st.StopSignal() != unix.SIGTRAP {
		return nil, fmt.Errorf("unexpected stop %#x", st)
	}
	return cmd, f(cmd.Process.Pid)
}

// sigstop は、最初の命令の前で SIGSTOP で止めておく。
func sigstop(bin string) (*held, error) {
	cmd, err := startTraced(bin, func(pid int) error {
		_, _, e := unix.Syscall6(unix.SYS_PTRACE, unix.PTRACE_DETACH, uintptr(pid), 0, uintptr(unix.SIGSTOP), 0, 0)
		if e != 0 {
			return e
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &held{cmd, func() error { return unix.Kill(cmd.Process.Pid, unix.SIGCONT) }}, nil
}

// waitCode は、最初の命令の前で「合図まで眠る命令」に待たせておく（選んだ方法。hold パッケージ）。
func waitCode(bin string) (*held, error) {
	cmd := exec.Command(bin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	h, err := hold.Start(cmd, time.Minute)
	if err != nil {
		return nil, err
	}
	return &held{cmd, h.Release}, nil
}

var methods = map[string]func(string) (*held, error){"plain": plain, "sigstop": sigstop, "waitcode": waitCode}

type outcome struct {
	probes []string
	stop   string
	exit   int
	hold   time.Duration
	err    error
}

func run(start func(string) (*held, error), bin, dlv string, useEBPF, useDelve bool, how uprobe.Method) (o outcome) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	h, err := start(bin)
	if err != nil {
		o.err = err
		return
	}
	exited := make(chan struct{})
	go func() { _ = h.cmd.Wait(); close(exited) }()
	defer func() {
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			o.err = errors.Join(o.err, errors.New("対象が終わらない（止まったまま）"))
			_ = h.cmd.Process.Kill()
			<-exited
		}
		o.exit = h.cmd.ProcessState.ExitCode()
	}()
	p := domain.Process{Component: "target", PID: h.cmd.Process.Pid, BinaryPath: bin}
	t0 := time.Now()
	if useEBPF {
		s, err := tracer.NewTracer(tracer.Config{Method: how}).Attach(ctx, p)
		if err != nil {
			o.err = errors.Join(o.err, err)
		} else {
			var ps []domain.Probe
			for _, f := range []string{"load", "setup", "main", "step"} {
				ps = append(ps, domain.Probe{ID: domain.ProbeID(f), Component: "target", Function: "main." + f, StepKind: "x"})
			}
			rejected, err := s.SetProbes(ctx, ps)
			if len(rejected) > 0 {
				err = errors.Join(err, fmt.Errorf("外れた観測: %v", rejected))
			}
			if err != nil {
				o.err = errors.Join(o.err, err)
			}
			defer func() {
				<-exited
				_ = s.Detach(context.Background())
				for e := range s.Events() {
					if e.Event != nil {
						o.probes = append(o.probes, string(e.Event.Probe))
					}
				}
			}()
		}
	}
	if useDelve {
		d := delve.NewDebugger(delve.Config{Launcher: func(string) []string { return []string{dlv} }})
		s, err := d.Attach(ctx, p)
		if err != nil {
			o.err = errors.Join(o.err, err)
		} else {
			defer func() {
				<-exited // 続きを実行した直後に外すと、Halt の SIGTRAP が対象に残って落ちることがある
				_ = s.Detach(context.Background())
			}()
			if _, err := s.SetBreakpoint(ctx, domain.Location{Function: "main.load"}); err != nil {
				o.err = errors.Join(o.err, err)
			}
			defer func() {
				select {
				case ev, ok := <-s.Stopped():
					if !ok {
						return
					}
					fr, _, err := s.Stack(ctx, ev.Goroutine, 2)
					if err != nil || len(fr) == 0 {
						o.err = errors.Join(o.err, fmt.Errorf("stack: %v", err))
					} else {
						o.stop = fr[0].Function
					}
					o.err = errors.Join(o.err, s.Continue(ctx))
				case <-time.After(3 * time.Second):
				}
			}()
		}
	}
	o.hold = time.Since(t0)
	if err := h.release(); err != nil {
		o.err = errors.Join(o.err, fmt.Errorf("release: %w", err))
	}
	return
}

func main() {
	bin, dlv := flag.String("target", "", "対象のバイナリ"), flag.String("dlv", "dlv", "dlv")
	n, only := flag.Int("n", 10, "回数"), flag.String("methods", "plain,sigstop,waitcode", "")
	what := flag.String("what", "ebpf,ebpf-tracefs,delve,both", "")
	flag.Parse()
	for _, m := range strings.Split(*only, ",") {
		for _, w := range strings.Split(*what, ",") {
			how := uprobe.PMU
			if w == "ebpf-tracefs" {
				how = uprobe.Tracefs
			}
			count := map[string]int{}
			var holds []time.Duration
			for range *n {
				o := run(methods[m], *bin, *dlv, w != "delve", w == "delve" || w == "both", how)
				e := ""
				if o.err != nil {
					e = strings.ReplaceAll(o.err.Error(), "\n", " / ")
					if len(e) > 160 {
						e = e[:160]
					}
				}
				count[fmt.Sprintf("probes=%v stop=%q exit=%d err=%q", o.probes, o.stop, o.exit, e)]++
				holds = append(holds, o.hold)
			}
			slices.Sort(holds)
			fmt.Printf("%s %s (n=%d, 付ける時間の中央値 %v)\n", m, w, *n, holds[len(holds)/2].Round(time.Millisecond))
			for k, v := range count {
				fmt.Printf("  %d× %s\n", v, k)
			}
		}
	}
}
