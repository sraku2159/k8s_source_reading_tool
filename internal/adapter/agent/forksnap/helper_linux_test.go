//go:build linux && (amd64 || arm64)

package forksnap_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forkcapture"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"golang.org/x/sys/unix"
)

// HelperSession は、エージェントのスナップショットのinterface（forkcapture.ForkSession）をそのまま満たす。
var _ forkcapture.ForkSession = (*forksnap.HelperSession)(nil)

// テストのバイナリ自身を、環境変数で切り替えてヘルパーにする。
const (
	helperEnv     = "FORKSNAP_TEST_HELPER"
	fakePatchEnv  = "FORKSNAP_TEST_FAKE_PATCH" // fake-exit のときに知らせる箇所（"0xアドレス:元の機械語の16進"）
	helperReal    = "real"
	helperFakeEnd = "fake-exit" // int3 を書くと知らせ、ack を受けたら何もせずに異常終了する
	helperDieHold = "die-hold"  // 当たったスレッドのシグナルをブロックした直後に、SIGKILL で終わる
	helperStall   = "stall"     // 当たりを知らせた直後に、何もしなくなる

	helperKillTarget = "kill-target" // 子プロセスを作り終えた直後に、対象を SIGKILL で終わらせる
	helperDieForked  = "die-forked"  // 子プロセスを作ったと知らせた直後（ptrace を外す前）に、SIGKILL で終わる
	helperKillChild  = "kill-child"  // 子プロセスの準備を始める直前に、子プロセスを SIGKILL で終わらせ、続ける
	helperDieReady   = "die-ready"   // 子プロセスを作り終えた直後（ptrace を外したあと）に、SIGKILL で終わる
)

func runTestHelper(mode string) int {
	var err error
	switch mode {
	case helperReal:
		err = forksnap.RunHelper(context.Background(), os.Args[1:], os.Stdin, os.Stdout)
	case helperFakeEnd:
		err = fakeExit()
	case helperDieHold:
		forksnap.SetAfterHold(func() { _ = unix.Kill(os.Getpid(), unix.SIGKILL) })
		err = forksnap.RunHelper(context.Background(), os.Args[1:], os.Stdin, os.Stdout)
	case helperStall:
		forksnap.SetAfterNotify(func() { time.Sleep(time.Minute) })
		err = forksnap.RunHelper(context.Background(), os.Args[1:], os.Stdin, os.Stdout)
	case helperKillTarget:
		forksnap.SetAfterInject(func(pid int) { _ = unix.Kill(pid, unix.SIGKILL) })
		err = forksnap.RunHelper(context.Background(), os.Args[1:], os.Stdin, os.Stdout)
	case helperDieForked:
		err = forksnap.RunHelper(context.Background(), os.Args[1:], os.Stdin, dieAfterForked{os.Stdout})
	case helperKillChild:
		forksnap.SetBeforePrepare(func(child int) { _ = unix.Kill(child, unix.SIGKILL) })
		err = forksnap.RunHelper(context.Background(), os.Args[1:], os.Stdin, os.Stdout)
	case helperDieReady:
		forksnap.SetAfterInject(func(int) { _ = unix.Kill(os.Getpid(), unix.SIGKILL) })
		err = forksnap.RunHelper(context.Background(), os.Args[1:], os.Stdin, os.Stdout)
	default:
		err = fmt.Errorf("unknown helper mode %q", mode)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// dieAfterForked は、forked の行を書いた直後に、このプロセスを SIGKILL で終わらせる。
type dieAfterForked struct{ w io.Writer }

func (d dieAfterForked) Write(b []byte) (int, error) {
	n, err := d.w.Write(b)
	if bytes.HasPrefix(b, []byte(`{"forked":`)) {
		_ = unix.Kill(os.Getpid(), unix.SIGKILL)
		select {} // シグナルが届くまでに先へ進まない
	}
	return n, err
}

// fakeExit は、ready を知らせ、最初の set に対して patches を知らせて ack を待ち、結果を返さずに終わる（int3 を
// 置いたまま落ちたヘルパーのふり）。
func fakeExit() error {
	var addr, orig string
	if _, err := fmt.Sscanf(os.Getenv(fakePatchEnv), "%s", &addr); err != nil {
		return err
	}
	addr, orig, _ = cut(addr, ':')
	fmt.Println(`{"ready":{}}`)
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var req struct {
			Set *struct{ ID int64 } `json:"set"`
			Ack *struct{ ID int64 } `json:"ack"`
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			return err
		}
		switch {
		case req.Set != nil:
			fmt.Printf(`{"patches":{"id":%d,"patches":[{"addr":%q,"orig":%q}]}}`+"\n", req.Set.ID, addr, orig)
		case req.Ack != nil:
			return errors.New("fake helper ends with the int3 left")
		}
	}
	return errors.New("stdin closed")
}

func cut(s string, sep byte) (string, string, bool) {
	for i := range len(s) {
		if s[i] == sep {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

func testHelper(mode string, env ...string) *forksnap.Helper {
	return &forksnap.Helper{Path: os.Args[0], Env: append(append(os.Environ(), helperEnv+"="+mode), env...), Stderr: os.Stderr}
}

func collectHelper(t *testing.T, s *forksnap.HelperSession, n int) []forksnap.Hit {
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

func TestHelperSnapshotAtHit(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	pid := tg.cmd.Process.Pid
	ctx := context.Background()
	s, err := testHelper(helperReal).Fork(ctx, domain.Process{Component: "target", PID: pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetFunctions(ctx, handleTarget(2)); err != nil {
		t.Fatal(err)
	}
	for _, h := range collectHelper(t, s, 2) {
		if h.Err != nil || h.Child == 0 || h.Function != "main.handle" || h.TID == 0 {
			t.Fatalf("hit = %+v", h)
		}
		// 子プロセスは止まったまま、ヘルパーの ptrace から外れ、親はこのテスト（対象の親）になっている。
		state, ppid := stoppedProcStat(t, h.Child)
		if state != "T" || ppid != os.Getpid() {
			t.Errorf("child %d: state %q ppid %d, want T and %d", h.Child, state, ppid, os.Getpid())
		}
		if _, n := inspectAndRelease(t, h.Child); n <= 0 {
			t.Errorf("child %d: payload N = %d", h.Child, n)
		}
	}
	if err := s.Close(ctx); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if b := readMem(t, pid, tg.entry, 1)[0]; b != tg.orig {
		t.Errorf("after Close, %#x at main.handle, want %#x", b, tg.orig)
	}
	if s.Err() != nil {
		t.Errorf("Err() after Close = %v", s.Err())
	}
	if _, ok := <-s.Hits(); ok {
		t.Error("Hits not closed after Close")
	}
}

func TestHelperSetFunctionsErrors(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	ctx := context.Background()
	s, err := testHelper(helperReal).Fork(ctx, domain.Process{Component: "target", PID: tg.cmd.Process.Pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	if err := s.SetFunctions(ctx, []forksnap.Target{{Function: "main.nosuch", Limit: 1}}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown function: %v, want domain.ErrNotFound", err)
	}
	if err := s.SetFunctions(ctx, handleTarget(0)); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("limit 0: %v, want domain.ErrInvalidArgument", err)
	}
	if b := readMem(t, tg.cmd.Process.Pid, tg.entry, 1)[0]; b != tg.orig {
		t.Errorf("a failed SetFunctions placed %#x", b)
	}
}

func TestHelperForkMissingProcess(t *testing.T) {
	ctx := context.Background()
	bin := binaries["optimized"]
	if _, err := testHelper(helperReal).Fork(ctx, domain.Process{Component: "target", PID: 1 << 30, BinaryPath: bin}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Fork of a missing process = %v, want domain.ErrNotFound", err)
	}
}

// ヘルパーが int3 を置いたまま思いがけず終わったら、エージェントが知らされた箇所を元に戻す。
func TestHelperUnexpectedExitRestores(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	pid := tg.cmd.Process.Pid
	// int3 に当たって落ちないよう、対象を止めてから int3 を置き、戻ったのを確かめてから続ける。
	if err := tg.cmd.Process.Signal(unix.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	for state, _ := procStat(t, pid); state != "T"; state, _ = procStat(t, pid) {
		time.Sleep(time.Millisecond)
	}
	defer tg.cmd.Process.Signal(unix.SIGCONT)
	if err := forksnap.Restore(pid, []forksnap.Patch{{Addr: tg.entry, Orig: []byte{0xcc}}}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	h := testHelper(helperFakeEnd, fmt.Sprintf("%s=%#x:%s", fakePatchEnv, tg.entry, hex.EncodeToString(tg.insn)))
	s, err := h.Fork(ctx, domain.Process{Component: "target", PID: pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetFunctions(ctx, handleTarget(1)); !errors.Is(err, forksnap.ErrClosed) {
		t.Errorf("SetFunctions while the helper dies = %v, want ErrClosed", err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("session did not end after the helper exited")
	}
	if s.Err() == nil {
		t.Error("Err() = nil after the helper exited unexpectedly")
	}
	if b := readMem(t, pid, tg.entry, 1)[0]; b != tg.orig {
		t.Errorf("after the helper exited, %#x at main.handle, want %#x", b, tg.orig)
	}
}

// ヘルパーが kill されても（当たりの途中でなければ）、セッションは終わりを知らせて int3 を戻す。
func TestHelperKilled(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	pid := tg.cmd.Process.Pid
	ctx := context.Background()
	s, err := testHelper(helperReal).Fork(ctx, domain.Process{Component: "target", PID: pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Kill(forksnap.HelperPID(s), unix.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("session did not end after the helper was killed")
	}
	if s.Err() == nil {
		t.Error("Err() = nil after the helper was killed")
	}
	if err := s.SetFunctions(ctx, handleTarget(1)); !errors.Is(err, forksnap.ErrClosed) {
		t.Errorf("SetFunctions after the helper ended = %v, want ErrClosed", err)
	}
	if err := tg.cmd.Process.Signal(unix.Signal(0)); err != nil {
		t.Errorf("target gone after the helper was killed: %v", err)
	}
}

// スレッドのシグナルをブロックしているあいだにヘルパーが落ちても、対象は、シグナルをブロックしたまま動き続けない（当たりの途中で
// ヘルパーが落ちると、対象も落ちる）。
func TestHelperKilledWhileHoldingSignals(t *testing.T) {
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	pid := tg.cmd.Process.Pid
	ctx := context.Background()
	before := blockingThreads(pid)
	s, err := testHelper(helperDieHold).Fork(ctx, domain.Process{Component: "target", PID: pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetFunctions(ctx, handleTarget(1)); err != nil && !errors.Is(err, forksnap.ErrClosed) {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the helper did not end at the hit")
	}
	waitFor(t, "no thread to keep the signals blocked", func() bool { return blockingThreads(pid) <= before })
}

// スナップショットを取り終えたあとにヘルパーが落ちても、対象は動き続ける。当たりを知らせた直後に落ちても同じ（#1042）。落ちる時機は
// 決まらないので、知らせた直後のまま進まないヘルパーでも確かめる。
func TestHelperKilledAfterSnapshot(t *testing.T) {
	for _, mode := range []string{helperReal, helperStall} {
		t.Run(mode, func(t *testing.T) {
			bin := binaries["optimized"]
			tg := startTarget(t, bin)
			pid := tg.cmd.Process.Pid
			ctx := context.Background()
			before := blockingThreads(pid)
			s, err := testHelper(mode).Fork(ctx, domain.Process{Component: "target", PID: pid, BinaryPath: bin})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetFunctions(ctx, handleTarget(1)); err != nil {
				t.Fatal(err)
			}
			release(collectHelper(t, s, 1)[0].Child)
			if err := unix.Kill(forksnap.HelperPID(s), unix.SIGKILL); err != nil {
				t.Fatal(err)
			}
			<-s.Done()
			last := readInt(t, pid, tg.last)
			waitFor(t, "the target to call handle again", func() bool { return readInt(t, pid, tg.last) > last })
			waitFor(t, "no thread to keep the signals blocked", func() bool { return blockingThreads(pid) <= before })
		})
	}
}

// 子プロセスを作ったあと、当たりを知らせる前に対象かヘルパーが終わっても、子プロセスの pid が届く。受け取った側が捨てれば、
// 子プロセスは残らず、対象が開いていたポートをもう一度使える（#1048）。
func TestHelperForkedChildIsReported(t *testing.T) {
	for _, c := range []struct {
		mode string
		// readable は、対象が終わる前に子プロセスを作り終えていて、中身を読めること。
		readable bool
	}{
		{helperKillTarget, true},
		{helperDieForked, false},
		{helperDieReady, false},
		{helperKillChild, false},
	} {
		t.Run(c.mode, func(t *testing.T) {
			addrFile := filepath.Join(t.TempDir(), "addr")
			t.Setenv("LISTEN", addrFile)
			bin := binaries["optimized"]
			tg := startTarget(t, bin)
			pid := tg.cmd.Process.Pid
			addr, err := os.ReadFile(addrFile)
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			s, err := testHelper(c.mode).Fork(ctx, domain.Process{Component: "target", PID: pid, BinaryPath: bin})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetFunctions(ctx, handleTarget(1)); err != nil && !errors.Is(err, forksnap.ErrClosed) {
				t.Fatal(err)
			}
			h := collectHelper(t, s, 1)[0]
			if h.Child == 0 || h.Function != "main.handle" || (h.Err == nil) != c.readable {
				t.Errorf("hit = %+v, want a child of main.handle, readable %v", h, c.readable)
			}
			if c.readable {
				if _, n := inspectAndRelease(t, h.Child); n <= 0 {
					t.Errorf("child %d: payload N = %d", h.Child, n)
				}
			} else {
				release(h.Child)
			}
			if err := s.Close(ctx); err != nil && c.mode == helperKillChild {
				t.Errorf("Close = %v", err)
			}
			if h, ok := <-s.Hits(); ok {
				t.Errorf("another hit: %+v", h)
			}
			if err := s.Err(); c.mode == helperKillTarget && err != nil && !errors.Is(err, forksnap.ErrClosed) {
				t.Errorf("the helper failed because the target was killed at the hit: %v", err)
			}
			_ = tg.cmd.Process.Kill()
			_ = tg.cmd.Wait()
			if left := childrenOf(t, os.Getpid(), bin); len(left) > 0 {
				t.Errorf("children %v are left", left)
			}
			l, err := net.Listen("tcp", string(addr))
			if err != nil {
				t.Fatalf("the port of the target is still in use: %v", err)
			}
			l.Close()
		})
	}
}

// スナップショットは、対象が開いていたファイルを持たない。コアダンプを待つあいだに対象が終わっても、待ち受けのポートをすぐにもう一度
// 使え、標準出力を読む側は終わりを受け取る。中身は変わらず読める。
func TestSnapshotHoldsNoFiles(t *testing.T) {
	addrFile := filepath.Join(t.TempDir(), "addr")
	t.Setenv("LISTEN", addrFile)
	bin := binaries["optimized"]
	tg := startTarget(t, bin)
	addr, err := os.ReadFile(addrFile)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s, err := testHelper(helperReal).Fork(ctx, domain.Process{Component: "target", PID: tg.cmd.Process.Pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	const n = 3
	if err := s.SetFunctions(ctx, handleTarget(n)); err != nil {
		t.Fatal(err)
	}
	hits := collectHelper(t, s, n)
	for _, h := range hits {
		if h.Child == 0 || h.Err != nil {
			t.Fatalf("hit %+v, want a snapshot", h)
		}
		files, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", h.Child))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != 0 {
			t.Errorf("snapshot %d holds %d files", h.Child, len(files))
		}
	}
	if conn, err := net.Dial("tcp", string(addr)); err != nil {
		t.Errorf("the target stopped listening: %v", err)
	} else {
		conn.Close()
	}
	_ = tg.cmd.Process.Kill()
	_ = tg.cmd.Wait()
	l, err := net.Listen("tcp", string(addr))
	if err != nil {
		t.Errorf("the port of the target is still in use: %v", err)
	} else {
		l.Close()
	}
	for _, h := range hits {
		if _, n := inspectAndRelease(t, h.Child); n <= 0 {
			t.Errorf("snapshot %d: payload N = %d", h.Child, n)
		}
	}
	<-s.Done()
	if err := s.Err(); !errors.Is(err, forksnap.ErrClosed) {
		t.Errorf("Err() after the target exited = %v, want ErrClosed", err)
	}
}

// childrenOf は、プロセス parent の子のうち、名前がバイナリ bin のもの（終わって回収されていないものを含む）の pid を返す。
func childrenOf(t *testing.T, parent int, bin string) []string {
	t.Helper()
	files, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue // 読むあいだに終わったプロセス
		}
		var ppid int
		open, end := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
		if _, err := fmt.Sscanf(string(b[end+2:]), "%s %d", new(string), &ppid); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if ppid == parent && string(b[open+1:end]) == filepath.Base(bin) {
			out = append(out, filepath.Base(filepath.Dir(f)))
		}
	}
	return out
}

// blockingThreads は、プロセス pid の動いているスレッドのうち、シグナルをブロックしているものの数を返す。Go のランタイムには、
// signal.Notify のシグナルを受けるために、いつもブロックしているスレッドが1つある。プロセスが終わっていれば 0。
func blockingThreads(pid int) int {
	files, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/status", pid))
	n := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil || strings.Contains(string(b), "State:\tZ") {
			continue // 終わったスレッド
		}
		if !strings.Contains(string(b), "SigBlk:\t"+noSignals) {
			n++
		}
	}
	return n
}
