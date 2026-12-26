//go:build linux && (amd64 || arm64)

package forksnap_test

import (
	"bufio"
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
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

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// builds は、スナップショットを取るプログラムのビルド。最適化したビルドと -N -l の両方で確かめる。
var builds = map[string][]string{"optimized": nil, "noopt": {"-gcflags=all=-N -l"}}

var binaries = map[string]string{}

func TestMain(m *testing.M) {
	if mode := os.Getenv(helperEnv); mode != "" {
		os.Exit(runTestHelper(mode))
	}
	dir, err := os.MkdirTemp("", "forksnap-target-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for name, flags := range builds {
		out := filepath.Join(dir, name)
		cmd := exec.Command("go", append(append([]string{"build", "-o", out}, flags...), ".")...)
		cmd.Dir = filepath.Join("testdata", "target")
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0")
		if o, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "build target %s: %v\n%s", name, err, o)
			os.Exit(1)
		}
		binaries[name] = out
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type target struct {
	cmd    *exec.Cmd
	bin    string
	entry  uint64 // main.handle の int3 を置くアドレス（入口のスタックの確かめの次の命令）
	uprobe uint64 // main.handle の eBPF の入口の uprobe のアドレス（確かめの直後）
	orig   byte   // そのアドレスの元の機械語の最初のバイト
	insn   []byte // そのアドレスの元の機械語（int3 で上書きする長さ）
	last   uint64 // main.last のアドレス
	ticks  uint64 // main.ticks のアドレス
	usr1   uint64 // main.usr1 のアドレス
}

func startTarget(t *testing.T, bin string) *target {
	t.Helper()
	cmd := exec.Command(bin)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait() // ptrace のループが先に終わりを受け取っていればエラーになる
	})
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("target: %q, %v", line, err)
	}
	tg := &target{cmd: cmd, bin: bin}
	b, err := binfo.Open(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	fs, err := b.Funcs("main.handle")
	if err != nil {
		t.Fatal(err)
	}
	if tg.uprobe, err = b.EntryAfterStackCheck(fs[0]); err != nil {
		t.Fatal(err)
	}
	if tg.entry, err = b.InsnAfter(fs[0], tg.uprobe); err != nil {
		t.Fatal(err)
	}
	ef, err := elf.Open(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer ef.Close()
	syms, err := ef.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range syms {
		switch s.Name {
		case "main.last":
			tg.last = s.Value
		case "main.ticks":
			tg.ticks = s.Value
		case "main.usr1":
			tg.usr1 = s.Value
		}
	}
	if tg.last == 0 || tg.ticks == 0 || tg.usr1 == 0 {
		t.Fatalf("symbols: last=%#x ticks=%#x usr1=%#x", tg.last, tg.ticks, tg.usr1)
	}
	tg.insn = readMem(t, cmd.Process.Pid, tg.entry, breakLen)
	tg.orig = tg.insn[0]
	return tg
}

func readMem(t *testing.T, pid int, addr uint64, n int) []byte {
	t.Helper()
	f, err := os.Open(fmt.Sprintf("/proc/%d/mem", pid))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, int64(addr)); err != nil {
		t.Fatalf("read %#x in %d: %v", addr, pid, err)
	}
	return buf
}

func readInt(t *testing.T, pid int, addr uint64) int64 {
	return int64(binary.LittleEndian.Uint64(readMem(t, pid, addr, 8)))
}

// procStat は /proc/<pid>/stat の状態と親の pid。
func procStat(t *testing.T, pid int) (state string, ppid int) {
	t.Helper()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+2:]))
	ppid, _ = strconv.Atoi(f[1])
	return f[0], ppid
}

// stoppedProcStat は、pid が止まる（状態が T になる）のを 2 秒まで待ち、procStat を返す。外すときに渡した SIGSTOP は、
// 子が動き出してから受け取って止まるので、外した直後は状態がまだ R のことがある（ユーザーの命令は実行しない）。
func stoppedProcStat(t *testing.T, pid int) (state string, ppid int) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
		state, ppid = procStat(t, pid)
		if state == "T" || time.Now().After(deadline) {
			return state, ppid
		}
	}
}

// inspectAndRelease は、止まったままの子プロセスに付いてレジスタと、第1引数（RAX）が指す先の 8 バイトを読み、
// SIGKILL で捨てて回収する（子プロセスの親はこのテスト）。
func inspectAndRelease(t *testing.T, child int) (unix.PtraceRegs, int64) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var r unix.PtraceRegs
	defer func() {
		unix.Kill(child, unix.SIGKILL)
		var st unix.WaitStatus
		unix.Wait4(child, &st, unix.WALL, nil)
	}()
	if _, _, e := unix.Syscall6(unix.SYS_PTRACE, unix.PTRACE_SEIZE, uintptr(child), 0, 0, 0, 0); e != 0 {
		t.Fatalf("seize child %d: %v", child, e)
	}
	if err := unix.PtraceInterrupt(child); err != nil {
		t.Fatal(err)
	}
	var st unix.WaitStatus
	if _, err := unix.Wait4(child, &st, unix.WALL, nil); err != nil || !st.Stopped() {
		t.Fatalf("wait child %d: %v %#x", child, err, uint32(st))
	}
	if err := unix.PtraceGetRegs(child, &r); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 8)
	if _, err := unix.PtracePeekData(child, uintptr(arg0(&r)), buf); err != nil {
		t.Fatalf("read *arg0 %#x in child %d: %v", arg0(&r), child, err)
	}
	return r, int64(binary.LittleEndian.Uint64(buf))
}

func collect(t *testing.T, s *forksnap.Session, n int) []forksnap.Hit {
	t.Helper()
	var hits []forksnap.Hit
	timeout := time.After(10 * time.Second)
	for len(hits) < n {
		select {
		case h, ok := <-s.Hits():
			if !ok {
				t.Fatalf("hits closed after %d: %v", len(hits), s.Err())
			}
			hits = append(hits, h)
		case <-timeout:
			t.Fatalf("got %d hits, want %d", len(hits), n)
		}
	}
	return hits
}

// release は子プロセスを捨てて回収する（子プロセスの親はこのテスト）。
func release(child int) {
	unix.Kill(child, unix.SIGKILL)
	var st unix.WaitStatus
	unix.Wait4(child, &st, unix.WALL, nil)
}

// expectNoHit は、d のあいだ当たりが届かないことを確かめる。
func expectNoHit(t *testing.T, s *forksnap.Session, d time.Duration) {
	t.Helper()
	select {
	case h := <-s.Hits():
		release(h.Child)
		t.Errorf("unexpected hit: %+v", h)
	case <-time.After(d):
	}
}

func handleTarget(limit int) []forksnap.Target {
	return []forksnap.Target{{Function: "main.handle", Limit: limit}}
}

func TestSnapshotAtHit(t *testing.T) {
	for name, bin := range binaries {
		t.Run(name, func(t *testing.T) {
			tg := startTarget(t, bin)
			pid := tg.cmd.Process.Pid
			ctx := context.Background()
			s, err := forksnap.Start(ctx, pid, bin, forksnap.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close(ctx)
			if err := s.SetFunctions(ctx, handleTarget(3)); err != nil {
				t.Fatal(err)
			}
			ticks0, start := readInt(t, pid, tg.ticks), time.Now()
			hits := collect(t, s, 3)
			// 対象は ticks を約 1ms ごとに進める。眠りが延びる分を見込んで、経った時間の 1/4 以上進んでいれば、
			// スナップショットを取っているあいだもほかの goroutine は動いている（プロセス全体を止めていれば、ほとんど進まない）。
			elapsed := time.Since(start)
			if ticks, want := readInt(t, pid, tg.ticks)-ticks0, max(1, int64(elapsed/(4*time.Millisecond))); ticks < want {
				t.Errorf("ticks advanced %d in %v while tracing, want at least %d (the other goroutine keeps running)", ticks, elapsed, want)
			}
			for i, h := range hits {
				if h.Function != "main.handle" || h.Err != nil || h.Goroutine != 1 || h.Child == 0 {
					t.Fatalf("hit %d = %+v, want a child of main.handle on goroutine 1 without error", i, h)
				}
				if h.Paused <= 0 || h.Paused > 100*time.Millisecond {
					t.Errorf("hit %d paused %v", i, h.Paused)
				}
				state, ppid := stoppedProcStat(t, h.Child)
				if state != "T" || ppid != os.Getpid() {
					t.Errorf("child %d: state %s ppid %d, want T and the target's parent %d", h.Child, state, ppid, os.Getpid())
				}
				if b := readMem(t, h.Child, tg.entry, 1)[0]; b != tg.orig {
					t.Errorf("child %d has %#x at the breakpoint, want the original %#x", h.Child, b, tg.orig)
				}
				last := readInt(t, h.Child, tg.last)
				r, n := inspectAndRelease(t, h.Child)
				if pcOf(&r) != tg.entry {
					t.Errorf("child %d pc %#x, want %#x", h.Child, pcOf(&r), tg.entry)
				}
				// ABIInternal では、handle の引数 p は最初の整数レジスタにある（フレームを作る命令は動かさない）。
				// p.N は handle を呼ぶ直前に last に入れた値なので、スナップショットのレジスタとメモリが同じ瞬間なら一致する。
				if n != last {
					t.Errorf("child %d: p.N = %d, last = %d, want the same", h.Child, n, last)
				}
			}
			// 上限に達したら、Close を待たずに int3 を外し、それからは当たらない。
			if b := readMem(t, pid, tg.entry, 1)[0]; b != tg.orig {
				t.Errorf("after the limit the target has %#x at the breakpoint, want %#x", b, tg.orig)
			}
			expectNoHit(t, s, 100*time.Millisecond)
			// 上限を上げると、作った数を引いた分だけスナップショットを取る。
			if err := s.SetFunctions(ctx, handleTarget(4)); err != nil {
				t.Fatal(err)
			}
			release(collect(t, s, 1)[0].Child)
			expectNoHit(t, s, 100*time.Millisecond)
			if err := s.Close(ctx); err != nil {
				t.Fatal(err)
			}
			if b := readMem(t, pid, tg.entry, 1)[0]; b != tg.orig {
				t.Errorf("after Close the target has %#x at the breakpoint, want %#x", b, tg.orig)
			}
			before := readInt(t, pid, tg.last)
			time.Sleep(50 * time.Millisecond)
			if after := readInt(t, pid, tg.last); after <= before {
				t.Errorf("target stopped calling handle after Close: last %d -> %d", before, after)
			}
			if _, ok := <-s.Hits(); ok {
				t.Error("Hits not closed after Close")
			}
		})
	}
}

// TestSnapshotWithSignalsDuringClone は、clone のあいだにスレッドへシグナルが続けて届いても、スナップショットを作れることを
// 確かめる（#556）。clone を呼ぶたびに、別のスレッドから対象のスレッドへ SIGURG を続けて送る。届く時機は決まらない（決めて
// 確かめるのは TestSnapshotWithSignalInEveryClone）。Go のプロセスは SIGURG を割り込みの合図に使うので、送っても動き続ける。
func TestSnapshotWithSignalsDuringClone(t *testing.T) {
	const hits = 50
	for name, bin := range binaries {
		t.Run(name, func(t *testing.T) {
			tg := startTarget(t, bin)
			pid := tg.cmd.Process.Pid
			ctx := context.Background()
			defer forksnap.SetBeforeClone(func(pid, tid int) {
				go func() {
					for range 2000 {
						if unix.Tgkill(pid, tid, unix.SIGURG) != nil {
							return
						}
					}
				}()
			})()
			s, err := forksnap.Start(ctx, pid, bin, forksnap.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close(ctx)
			if err := s.SetFunctions(ctx, handleTarget(hits)); err != nil {
				t.Fatal(err)
			}
			for i, h := range collect(t, s, hits) {
				if h.Err != nil || h.Child == 0 {
					t.Errorf("hit %d = %+v, want a child without error", i, h)
				}
				if h.Child != 0 {
					release(h.Child)
				}
			}
			if err := s.Close(ctx); err != nil {
				t.Fatal(err)
			}
			before := readInt(t, pid, tg.last)
			time.Sleep(50 * time.Millisecond)
			if after := readInt(t, pid, tg.last); after <= before {
				t.Errorf("target stopped calling handle after the signals: last %d -> %d", before, after)
			}
		})
	}
}

// signalInsideSyscall は、clone を実行する直前のスレッド tid を、clone の入口まで進めて止め、そこで sig を送る。カーネルは
// clone の始めに届いているシグナルを見るので、sig がブロックされていなければ、clone は必ず ERESTARTNOINTR を返す。ptrace の
// 要求なので、beforeClone の中（ptrace を付けたスレッド）で呼ぶ。
func signalInsideSyscall(pid, tid int, sig unix.Signal) error {
	for {
		if err := unix.PtraceSyscall(tid, 0); err != nil {
			return fmt.Errorf("run to the syscall: %w", err)
		}
		var st unix.WaitStatus
		if _, err := unix.Wait4(tid, &st, unix.WALL, nil); err != nil {
			return fmt.Errorf("wait for the syscall: %w", err)
		}
		if !st.Stopped() {
			return fmt.Errorf("wait for the syscall: status %#x", uint32(st))
		}
		if st.StopSignal() == unix.SIGTRAP {
			return unix.Tgkill(pid, tid, sig)
		}
		// 前の回に送ったシグナルを渡す停止。渡さずに進める（この回にまた送る）。
	}
}

// TestSnapshotWithSignalInEveryClone は、clone を呼ぶたびに必ずシグナルが届いても、スナップショットを作れること、届いた
// シグナルをあとで対象に渡すこと、シグナルのマスクを対象にも子プロセスにも残さないことを確かめる（#956）。
func TestSnapshotWithSignalInEveryClone(t *testing.T) {
	const hits = 5
	for name, bin := range binaries {
		t.Run(name, func(t *testing.T) {
			tg := startTarget(t, bin)
			pid := tg.cmd.Process.Pid
			ctx := context.Background()
			sent := make(chan error, 100)
			defer forksnap.SetBeforeClone(func(pid, tid int) { sent <- signalInsideSyscall(pid, tid, unix.SIGUSR1) })()
			s, err := forksnap.Start(ctx, pid, bin, forksnap.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close(ctx)
			if err := s.SetFunctions(ctx, handleTarget(hits)); err != nil {
				t.Fatal(err)
			}
			got := collect(t, s, hits)
			for i, h := range got {
				if h.Err != nil || h.Child == 0 {
					t.Errorf("hit %d = %+v, want a child without error", i, h)
					continue
				}
				if mask := blockedSignals(t, h.Child); mask != noSignals {
					t.Errorf("child %d blocks signals %s, want none", h.Child, mask)
				}
				release(h.Child)
			}
			if err := s.Close(ctx); err != nil {
				t.Fatal(err)
			}
			for len(sent) > 0 {
				if err := <-sent; err != nil {
					t.Errorf("signal inside clone: %v", err)
				}
			}
			// 当たったスレッドは goroutine を動かしているので、ふだんはどのシグナルもブロックしない（Go のランタイムが、シグナルの
			// 処理やスレッドを作るあいだだけブロックする）。
			for _, h := range got {
				waitFor(t, fmt.Sprintf("thread %d to block no signals", h.TID), func() bool {
					return blockedSignals(t, h.TID) == noSignals
				})
			}
			// 同じシグナルは、受け取る前に続けて届くと1つにまとまるので、数は当たりの数より少ないことがある。
			waitFor(t, "the target to receive the signals", func() bool { return readInt(t, pid, tg.usr1) > 0 })
		})
	}
}

// 割り込みで失敗した clone だけを、決めた回数まで呼び直す。
func TestRetryClone(t *testing.T) {
	interrupted := fmt.Errorf("clone: %w", forksnap.ErrRestartNoIntr)
	for _, c := range []struct {
		name      string
		failures  int   // 成功するまでに失敗する回数
		err       error // そのエラー
		wantCalls int
		wantErr   error
	}{
		{"succeeds at once", 0, nil, 1, nil},
		{"succeeds on the last attempt", forksnap.CloneAttempts - 1, interrupted, forksnap.CloneAttempts, nil},
		{"gives up after the last attempt", forksnap.CloneAttempts, interrupted, forksnap.CloneAttempts, forksnap.ErrRestartNoIntr},
		{"does not retry other errors", 1, unix.ENOMEM, 1, unix.ENOMEM},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := 0
			child, err := forksnap.RetryClone(func() (int, error) {
				if calls++; calls <= c.failures {
					return 0, c.err
				}
				return 42, nil
			})
			if !errors.Is(err, c.wantErr) || (err == nil) != (child == 42) || calls != c.wantCalls {
				t.Errorf("RetryClone = %d, %v after %d calls, want the error %v after %d calls", child, err, calls, c.wantErr, c.wantCalls)
			}
		})
	}
}

// clone が失敗しても、ブロックしたシグナルを元に戻し、対象は動き続ける。
func TestFailedCloneReleasesSignals(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	pid := tg.cmd.Process.Pid
	ctx := context.Background()
	before := blockingThreads(pid)
	sent := make(chan error, 1)
	defer forksnap.SetBeforeClone(func(pid, tid int) {
		var r unix.PtraceRegs
		err := unix.PtraceGetRegs(tid, &r)
		setCloneFlags(&r, unix.CLONE_THREAD) // CLONE_SIGHAND がないので EINVAL になる
		err = errors.Join(err, unix.PtraceSetRegs(tid, &r), unix.Tgkill(pid, tid, unix.SIGUSR1))
		select {
		case sent <- err:
		default:
		}
	})()
	s, err := forksnap.Start(ctx, pid, bin, forksnap.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	if err := s.SetFunctions(ctx, handleTarget(1)); err != nil {
		t.Fatal(err)
	}
	if h := collect(t, s, 1)[0]; !errors.Is(h.Err, unix.EINVAL) || h.Child != 0 {
		t.Errorf("hit = %+v, want EINVAL without a child", h)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the target to unblock the signals", func() bool { return blockingThreads(pid) <= before })
	waitFor(t, "the target to receive the signal", func() bool { return readInt(t, pid, tg.usr1) > 0 })
	last := readInt(t, pid, tg.last)
	waitFor(t, "the target to call handle again", func() bool { return readInt(t, pid, tg.last) > last })
}

// 関数を置き換えるためにスレッドを止めるのと、int3 に当たるのが重なっても、スナップショットを取り損ねない。
func TestSetFunctionsWhileHit(t *testing.T) {
	ctx := context.Background()
	bin := binaries["optimized"]
	s, err := forksnap.Start(ctx, startTarget(t, bin).cmd.Process.Pid, bin, forksnap.Options{})
	if err != nil {
		t.Fatal(err)
	}
	const want = 100
	stop, stopped := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				stopped <- s.Close(ctx)
				return
			default:
			}
			if err := s.SetFunctions(ctx, handleTarget(want)); err != nil {
				stopped <- err
				return
			}
		}
	}()
	for _, h := range collect(t, s, want) {
		if h.Err != nil {
			t.Errorf("hit: %v", h.Err)
		}
		if h.Child != 0 {
			release(h.Child)
		}
	}
	close(stop)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
}

// 外すために止めたスレッドに SIGTRAP が残っていても、外し終わり、対象は動き続ける（int3 に当たった SIGTRAP を渡すと、Go の
// プロセスは落ちる）。
func TestCloseWithPendingTrap(t *testing.T) {
	for name, block := range map[string]bool{"unblocked": false, "blocked": true} {
		t.Run(name, func(t *testing.T) {
			var errs []error
			sent := 0
			defer forksnap.SetBeforeDetach(func(pid, tid int) {
				if block && sent > 0 {
					return
				}
				sent++
				if block {
					errs = append(errs, forksnap.BlockSignals(tid, unix.SIGTRAP))
				}
				errs = append(errs, unix.Tgkill(pid, tid, unix.SIGTRAP))
			})()
			bin := binaries["optimized"]
			tg := startTarget(t, bin)
			pid := tg.cmd.Process.Pid
			s, err := forksnap.Start(context.Background(), pid, bin, forksnap.Options{})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.Close(ctx); err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(errs...); err != nil || sent == 0 {
				t.Fatalf("sent %d signals: %v", sent, err)
			}
			last := readInt(t, pid, tg.last)
			waitFor(t, "the target to keep running", func() bool { return readInt(t, pid, tg.last) > last })
		})
	}
}

// スレッドが増えたり減ったりしているあいだに外しても、終わり、どのスレッドも付けたままにしない。
func TestCloseWhileThreadsStart(t *testing.T) {
	t.Setenv("THREADS", "1")
	bin := binaries["optimized"]
	pid := startTarget(t, bin).cmd.Process.Pid
	for i := range 10 {
		s, err := forksnap.Start(context.Background(), pid, bin, forksnap.Options{})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = s.Close(ctx)
		cancel()
		if err != nil {
			t.Fatalf("close %d: %v", i, err)
		}
		if tids := tracedThreads(t, pid); len(tids) > 0 {
			t.Fatalf("close %d: threads %v are still traced", i, tids)
		}
	}
}

// tracedThreads は、プロセス pid のスレッドのうち、ptrace が付いているものを返す。
func tracedThreads(t *testing.T, pid int) []string {
	t.Helper()
	files, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/status", pid))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue // 読むあいだに終わったスレッド
		}
		if !bytes.Contains(b, []byte("\nTracerPid:\t0\n")) {
			out = append(out, filepath.Base(filepath.Dir(f)))
		}
	}
	return out
}

// waitFor は、cond が true になるのを 2 秒まで待つ。
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// noSignals は、blockedSignals の、何もブロックしていないときの値。
const noSignals = "0000000000000000"

// blockedSignals は、スレッド tid がブロックしているシグナルの集合（/proc/<tid>/status の SigBlk）を返す。
func blockedSignals(t *testing.T, tid int) string {
	t.Helper()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", tid))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(line, "SigBlk:"); ok {
			return strings.TrimSpace(v)
		}
	}
	t.Fatalf("no SigBlk in the status of %d", tid)
	return ""
}

func TestSetFunctionsInvalidLimit(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	ctx := context.Background()
	s, err := forksnap.Start(ctx, tg.cmd.Process.Pid, bin, forksnap.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	for _, limit := range []int{0, -1} {
		if err := s.SetFunctions(ctx, handleTarget(limit)); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("SetFunctions with limit %d = %v, want ErrInvalidArgument", limit, err)
		}
	}
}

// BeforePatch は書く前に呼ばれ、eBPF の入口の uprobe のアドレスは書き換えない。エラーを返すと何も書かない。
func TestBeforePatch(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	pid := tg.cmd.Process.Pid
	ctx := context.Background()
	var got []forksnap.Patch
	fail := true
	s, err := forksnap.Start(ctx, pid, bin, forksnap.Options{BeforePatch: func(ps []forksnap.Patch) error {
		got = append(got, ps...)
		if fail {
			return errors.New("refused")
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	uprobeOrig := readMem(t, pid, tg.uprobe, 1)[0]
	if err := s.SetFunctions(ctx, handleTarget(1)); err == nil {
		t.Fatal("SetFunctions succeeded although BeforePatch refused")
	}
	if b := readMem(t, pid, tg.entry, 1)[0]; b != tg.orig {
		t.Errorf("a refused patch wrote %#x", b)
	}
	fail = false
	got = nil
	if err := s.SetFunctions(ctx, handleTarget(1)); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Addr != tg.entry || !bytes.Equal(got[0].Orig, tg.insn) {
		t.Errorf("patches = %+v, want one at %#x with the original % x", got, tg.entry, tg.insn)
	}
	if b := readMem(t, pid, tg.uprobe, 1)[0]; b != uprobeOrig {
		t.Errorf("the uprobe address %#x was changed to %#x", tg.uprobe, b)
	}
	release(collect(t, s, 1)[0].Child)
}

// Restore は、ptrace で付かずに機械語を書き戻す（ヘルパーが int3 を残して終わったときに親が使う）。
func TestRestore(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	pid := tg.cmd.Process.Pid
	// int3 が残った状態を作る。当たって落ちないよう、止めてから書き、戻してから続ける。
	if err := tg.cmd.Process.Signal(unix.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	for state, _ := procStat(t, pid); state != "T"; state, _ = procStat(t, pid) {
		time.Sleep(time.Millisecond)
	}
	if err := forksnap.Restore(pid, []forksnap.Patch{{Addr: tg.entry, Orig: []byte{0xcc}}}); err != nil {
		t.Fatal(err)
	}
	if b := readMem(t, pid, tg.entry, 1)[0]; b != 0xcc {
		t.Fatalf("setup: %#x at the entry", b)
	}
	if err := forksnap.Restore(pid, []forksnap.Patch{{Addr: tg.entry, Orig: []byte{tg.orig}}}); err != nil {
		t.Fatal(err)
	}
	if err := tg.cmd.Process.Signal(unix.SIGCONT); err != nil {
		t.Fatal(err)
	}
	before := readInt(t, pid, tg.last)
	time.Sleep(50 * time.Millisecond)
	if after := readInt(t, pid, tg.last); after <= before {
		t.Errorf("target did not keep calling handle after Restore: last %d -> %d", before, after)
	}
}

func TestSetFunctionsUnknown(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	ctx := context.Background()
	s, err := forksnap.Start(ctx, tg.cmd.Process.Pid, bin, forksnap.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	if err := s.SetFunctions(ctx, []forksnap.Target{{Function: "main.handle", Limit: 1}, {Function: "main.nosuch", Limit: 1}}); !errors.Is(err, binfo.ErrNotFound) {
		t.Fatalf("SetFunctions with an unknown function = %v, want ErrNotFound", err)
	}
	if b := readMem(t, tg.cmd.Process.Pid, tg.entry, 1)[0]; b != tg.orig {
		t.Errorf("a failed SetFunctions placed %#x at main.handle", b)
	}
}

func TestSetFunctionsRemove(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	pid := tg.cmd.Process.Pid
	ctx := context.Background()
	s, err := forksnap.Start(ctx, pid, bin, forksnap.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	if err := s.SetFunctions(ctx, handleTarget(100)); err != nil {
		t.Fatal(err)
	}
	for _, h := range collect(t, s, 2) {
		release(h.Child)
	}
	if err := s.SetFunctions(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if b := readMem(t, pid, tg.entry, 1)[0]; b != tg.orig {
		t.Errorf("after removing, %#x at main.handle, want %#x", b, tg.orig)
	}
	// 外す前に当たって届いていた分を読み捨ててから、もう届かないことを確かめる。
	drain := time.After(30 * time.Millisecond)
	for done := false; !done; {
		select {
		case h := <-s.Hits():
			release(h.Child)
		case <-drain:
			done = true
		}
	}
	expectNoHit(t, s, 100*time.Millisecond)
}

func TestTargetExit(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	ctx := context.Background()
	s, err := forksnap.Start(ctx, tg.cmd.Process.Pid, bin, forksnap.Options{})
	if err != nil {
		t.Fatal(err)
	}
	tg.cmd.Process.Kill()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("session did not end after the target exited")
	}
	if s.Err() == nil {
		t.Error("Err() = nil after the target exited")
	}
	if err := s.SetFunctions(ctx, handleTarget(1)); err == nil {
		t.Error("SetFunctions after exit succeeded")
	}
}
