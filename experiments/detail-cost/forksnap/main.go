// forksnap は、動いているプロセスの1つの番地に int3 を置き、当たったスレッドだけを止めて
// fork をそのスレッドに差し込み、すぐに元のプロセスを再開する（実験 0019 の「fork で写す」）。
//
// 写し（子）は、当たった瞬間のレジスタに戻し、止まったまま切り離す。子は後で Delve や gcore で読む。
// 元のプロセスで止まるのは当たったスレッドだけで、ほかのスレッドは動き続ける（シグナルはそのまま渡す）。
// 当たるたびに1行の JSON（止まっていた時間、子の pid）を標準出力に書く。
//
// 使い方: forksnap -pid <pid> -addr <ブレークポイントの番地> -syscall <syscall 命令の番地> [-max 3]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"
)

const (
	ptraceSeize     = 0x4206
	ptraceInterrupt = 0x4207
	optTraceClone   = 1 << 3
	optTraceFork    = 1 << 1
	eventFork       = 1
	eventClone      = 3
	eventStop       = 128
	sysFork         = 57
)

type hit struct {
	T       float64 `json:"t"`
	Tid     int     `json:"tid"`
	Child   int     `json:"child,omitempty"`
	PauseUs int64   `json:"pause_us"`
	ForkUs  int64   `json:"fork_us,omitempty"`
	Skipped bool    `json:"skipped,omitempty"`
	Err     string  `json:"err,omitempty"`
}

type tracer struct {
	pid, max, forks int
	addr, sc        uintptr
	orig            uint64
	threads         map[int]bool
	out             *json.Encoder
	signals         int
}

func ptrace(req, pid int, addr, data uintptr) error {
	_, _, e := syscall.Syscall6(syscall.SYS_PTRACE, uintptr(req), uintptr(pid), addr, data, 0, 0)
	if e != 0 {
		return e
	}
	return nil
}

func wait(pid int) (int, syscall.WaitStatus, error) {
	var st syscall.WaitStatus
	for {
		p, err := syscall.Wait4(pid, &st, syscall.WALL, nil)
		if err == syscall.EINTR {
			continue
		}
		return p, st, err
	}
}

func event(st syscall.WaitStatus) int { return int(st) >> 16 }

func (t *tracer) seizeAll() error {
	for {
		ents, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", t.pid))
		if err != nil {
			return err
		}
		added := 0
		for _, e := range ents {
			tid, _ := strconv.Atoi(e.Name())
			if t.threads[tid] {
				continue
			}
			if err := ptrace(ptraceSeize, tid, 0, optTraceClone|optTraceFork); err != nil {
				return fmt.Errorf("seize %d: %w", tid, err)
			}
			t.threads[tid] = true
			added++
		}
		if added == 0 {
			return nil
		}
	}
}

// stopOne は1つのスレッドを止める（ほかのスレッドから来た停止は、その場で続けさせる）。
func (t *tracer) stopOne(tid int) error {
	if err := ptrace(ptraceInterrupt, tid, 0, 0); err != nil {
		return err
	}
	for {
		p, st, err := wait(-1)
		if err != nil {
			return err
		}
		if p == tid && st.Stopped() && event(st) == eventStop {
			return nil
		}
		t.handleOther(p, st)
	}
}

func (t *tracer) poke(pid int, addr uintptr, word uint64) error {
	_, err := syscall.PtracePokeText(pid, addr, le(word))
	return err
}

func le(w uint64) []byte {
	b := make([]byte, 8)
	for i := range b {
		b[i] = byte(w >> (8 * i))
	}
	return b
}

func (t *tracer) peek(pid int, addr uintptr) (uint64, error) {
	b := make([]byte, 8)
	if _, err := syscall.PtracePeekText(pid, addr, b); err != nil {
		return 0, err
	}
	var w uint64
	for i := 7; i >= 0; i-- {
		w = w<<8 | uint64(b[i])
	}
	return w, nil
}

func (t *tracer) arm(pid int) error { return t.poke(pid, t.addr, t.orig&^0xff|0xcc) }

// handleOther は、ブレークポイント以外の停止を処理して続けさせる。
func (t *tracer) handleOther(p int, st syscall.WaitStatus) {
	switch {
	case st.Exited() || st.Signaled():
		delete(t.threads, p)
	case st.Stopped():
		sig := 0
		switch event(st) {
		case eventClone:
			if msg, err := syscall.PtraceGetEventMsg(p); err == nil {
				t.threads[int(msg)] = true
			}
		case eventStop:
		case 0:
			if st.StopSignal() != syscall.SIGTRAP && st.StopSignal() != syscall.SIGSTOP {
				sig = int(st.StopSignal())
				t.signals++
			}
		}
		ptrace(syscall.PTRACE_CONT, p, 0, uintptr(sig))
	}
}

// step は1命令進め、そのスレッドの SIGTRAP（または fork のイベント）まで待つ。途中のシグナルは捨てる（SIGURG など）。
func step(tid int) (syscall.WaitStatus, error) {
	if err := syscall.PtraceSingleStep(tid); err != nil {
		return 0, err
	}
	for {
		_, st, err := wait(tid)
		if err != nil {
			return st, err
		}
		if st.Stopped() && (st.StopSignal() == syscall.SIGTRAP || event(st) != 0) {
			return st, nil
		}
		if err := syscall.PtraceSingleStep(tid); err != nil {
			return st, err
		}
	}
}

func (t *tracer) onHit(tid int) hit {
	t0 := time.Now()
	h := hit{T: float64(t0.UnixNano()) / 1e9, Tid: tid}
	var saved syscall.PtraceRegs
	if err := syscall.PtraceGetRegs(tid, &saved); err != nil {
		h.Err = err.Error()
		return h
	}
	saved.Rip = uint64(t.addr)
	if t.forks < t.max {
		child, err := t.inject(tid, saved)
		h.ForkUs = time.Since(t0).Microseconds()
		if err != nil {
			h.Err = err.Error()
		} else {
			h.Child = child
			t.forks++
		}
	} else {
		h.Skipped = true
	}
	// 元のプロセスを戻す: 元の命令を1つ進めてから int3 を置き直す
	syscall.PtraceSetRegs(tid, &saved)
	t.poke(tid, t.addr, t.orig)
	if _, err := step(tid); err != nil && h.Err == "" {
		h.Err = "step: " + err.Error()
	}
	if t.forks < t.max {
		t.arm(tid)
	}
	ptrace(syscall.PTRACE_CONT, tid, 0, 0)
	h.PauseUs = time.Since(t0).Microseconds()
	return h
}

// inject は、止まっているスレッドに fork を実行させ、子を当たった瞬間の状態に戻して止めたまま切り離す。
func (t *tracer) inject(tid int, saved syscall.PtraceRegs) (int, error) {
	r := saved
	r.Rax, r.Orig_rax, r.Rip = sysFork, ^uint64(0), uint64(t.sc)
	if err := syscall.PtraceSetRegs(tid, &r); err != nil {
		return 0, err
	}
	st, err := step(tid)
	if err != nil {
		return 0, err
	}
	if event(st) != eventFork {
		return 0, fmt.Errorf("no fork event (status %#x)", int(st))
	}
	msg, err := syscall.PtraceGetEventMsg(tid)
	if err != nil {
		return 0, err
	}
	child := int(msg)
	if _, err := step(tid); err != nil { // syscall を終わらせる
		return child, err
	}
	// 子: 最初の停止を待ち、レジスタと命令を当たった瞬間に戻して、止めたまま切り離す
	if _, _, err := wait(child); err != nil {
		return child, err
	}
	cr := saved
	if err := syscall.PtraceSetRegs(child, &cr); err != nil {
		return child, err
	}
	if err := t.poke(child, t.addr, t.orig); err != nil {
		return child, err
	}
	return child, detachStopped(child)
}

// detachStopped は、子を止めたまま（group-stop のまま）切り離す。最初の停止は ptrace-event-stop で、
// そこで PTRACE_DETACH にシグナルを渡しても無視される（子は動き出す）。そこで先に SIGSTOP を送っておき、
// 続けさせて（ユーザーの命令を1つも実行する前に）シグナル配送の停止を受け、そこで SIGSTOP を渡して切り離す。
func detachStopped(child int) error {
	if err := syscall.Tgkill(child, child, syscall.SIGSTOP); err != nil {
		return err
	}
	if err := ptrace(syscall.PTRACE_CONT, child, 0, 0); err != nil {
		return err
	}
	for {
		_, st, err := wait(child)
		if err != nil {
			return err
		}
		if st.Stopped() && event(st) == 0 && st.StopSignal() == syscall.SIGSTOP {
			return ptrace(syscall.PTRACE_DETACH, child, 0, uintptr(syscall.SIGSTOP))
		}
		if err := ptrace(syscall.PTRACE_CONT, child, 0, 0); err != nil {
			return err
		}
	}
}

func main() {
	runtime.LockOSThread()
	pid := flag.Int("pid", 0, "対象のプロセス")
	addr := flag.String("addr", "", "ブレークポイントの番地（16進）")
	sc := flag.String("syscall", "", "syscall 命令の番地（16進）")
	max := flag.Int("max", 3, "fork する回数（超えたら当たっても数えるだけ）")
	flag.Parse()
	a, _ := strconv.ParseUint(*addr, 0, 64)
	s, _ := strconv.ParseUint(*sc, 0, 64)
	t := &tracer{pid: *pid, max: *max, addr: uintptr(a), sc: uintptr(s), threads: map[int]bool{}, out: json.NewEncoder(os.Stdout)}
	if err := t.seizeAll(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := t.stopOne(t.pid); err != nil {
		fmt.Fprintln(os.Stderr, "interrupt:", err)
		os.Exit(1)
	}
	w, err := t.peek(t.pid, t.addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "peek:", err)
		os.Exit(1)
	}
	t.orig = w
	t.arm(t.pid)
	ptrace(syscall.PTRACE_CONT, t.pid, 0, 0)
	fmt.Fprintf(os.Stderr, "armed at %#x on %d threads\n", t.addr, len(t.threads))
	done := make(chan os.Signal, 1)
	signal.Notify(done, syscall.SIGTERM, syscall.SIGINT)
	for {
		select {
		case <-done:
			fmt.Fprintf(os.Stderr, "signals passed: %d\n", t.signals)
			// int3 を残したまま外れると対象が SIGTRAP で落ちるので、元の命令に戻してから終わる
			// （終わると、カーネルがすべてのスレッドを ptrace から外す）
			if t.stopOne(t.pid) == nil {
				t.poke(t.pid, t.addr, t.orig)
			}
			return
		default:
		}
		p, st, err := wait(-1)
		if err != nil {
			fmt.Fprintln(os.Stderr, "wait:", err)
			return
		}
		if p == t.pid && (st.Exited() || st.Signaled()) {
			fmt.Fprintln(os.Stderr, "target exited")
			return
		}
		if st.Stopped() && event(st) == 0 && st.StopSignal() == syscall.SIGTRAP && t.threads[p] {
			var r syscall.PtraceRegs
			if syscall.PtraceGetRegs(p, &r) == nil && uintptr(r.Rip-1) == t.addr {
				t.out.Encode(t.onHit(p))
				continue
			}
		}
		t.handleOther(p, st)
	}
}
