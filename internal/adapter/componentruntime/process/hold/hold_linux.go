//go:build linux && (amd64 || arm64)

package hold

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Hold は、待たせているプロセス。Release を呼び終えるまで、対象のメモリのファイルを開いておく。
type Hold struct {
	once sync.Once
	err  error
	// mem は、待たせたときに開いた /proc/<pid>/mem。開いたときのプロセスのメモリを指し続けるので、終わったあとに同じ
	// PID を別のプロセスが使っても、そちらには書かない。
	mem    *os.File
	signal uint64 // 合図の値のアドレス。waitCode を参照
}

// Start は、cmd を起動し、最初の命令の前で待たせて返す。Release を呼ぶか、limit が過ぎると動き出す。開いたファイルを
// 閉じるため、対象が先に終わっても、必ず Release を呼ぶ。
// cmd.SysProcAttr の Ptrace は Start が決める。起動したあとの Wait は、cmd.Start のときと同じく呼び出し側が行う。
//
// 起動できなければ cmd.Start のエラーを、起動したが待たせられなければそのエラーを返す。どちらのときもプロセスは残らない
// （cmd は使い終わっているので、待たせずに起動し直すときは新しい cmd を作る）。
func Start(cmd *exec.Cmd, limit time.Duration) (*Hold, error) {
	// ptrace の要求は、子を起動した OS スレッドからしか出せない。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	attr := syscall.SysProcAttr{}
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
	}
	attr.Ptrace = true
	cmd.SysProcAttr = &attr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	h, err := park(cmd.Process.Pid, limit)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait() // 自分で止めたので、終わり方は問わない
		return nil, fmt.Errorf("hold: %w", err)
	}
	return h, nil
}

// Release は、待たせているプロセスを動かす。もう待っていなければ ErrNotHeld を返す。2回目からは1回目の結果を返す。
func (h *Hold) Release() error {
	h.once.Do(func() {
		h.err = h.release()
		_ = h.mem.Close() // 書き終えたあとなので、閉じるエラーは問わない
	})
	return h.err
}

func (h *Hold) release() error {
	var expired [4]byte
	_, err := h.mem.WriteAt([]byte{1, 0, 0, 0}, int64(h.signal))
	if err == nil {
		// 合図を先に書くので、このあとで上限に達することはあっても、上限で動き出したことは見落とさない。
		_, err = h.mem.ReadAt(expired[:], int64(h.signal)+4)
	}
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return ErrNotHeld // 終わったプロセスのメモリは、読み書きのどちらも 0 バイトになる
	case err != nil:
		return fmt.Errorf("hold: release: %w", err)
	case expired != [4]byte{}:
		return ErrNotHeld
	}
	return nil
}

// park は、PTRACE_TRACEME で起動した pid が exec の直後で止まるのを待ち、待つ命令に向けて外す。
func park(pid int, limit time.Duration) (*Hold, error) {
	if err := waitTrap(pid); err != nil {
		return nil, fmt.Errorf("wait for exec: %w", err)
	}
	// 外す前にこのスレッドが終わったら、子も終わらせる（途中の状態で動き出させない）。
	if err := unix.PtraceSetOptions(pid, unix.PTRACE_O_EXITKILL); err != nil {
		return nil, fmt.Errorf("set ptrace options: %w", err)
	}
	var start unix.PtraceRegs
	if err := unix.PtraceGetRegs(pid, &start); err != nil {
		return nil, fmt.Errorf("read registers: %w", err)
	}
	code, err := mapPage(pid, start, unix.PROT_READ|unix.PROT_EXEC)
	if err != nil {
		return nil, err
	}
	signal, err := mapPage(pid, start, unix.PROT_READ|unix.PROT_WRITE)
	if err != nil {
		return nil, err
	}
	if err := poke(pid, code, waitCode(pc(&start), signal, rounds(limit))); err != nil {
		return nil, fmt.Errorf("write the wait code: %w", err)
	}
	mem, err := os.OpenFile(fmt.Sprintf("/proc/%d/mem", pid), os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	regs := start
	jump(&regs, code)
	if err := unix.PtraceSetRegs(pid, &regs); err != nil {
		mem.Close()
		return nil, fmt.Errorf("set registers: %w", err)
	}
	if err := unix.PtraceDetach(pid); err != nil {
		mem.Close()
		return nil, fmt.Errorf("detach: %w", err)
	}
	return &Hold{mem: mem, signal: signal}, nil
}

// mapPage は、最初の命令の前で止まっている pid に mmap を呼ばせて、prot のページを1つ足し、そのアドレスを返す。
// 最初の命令を一時的に「システムコール、割り込み」に置き換えて動かし、戻す。レジスタは戻さない（park が決め直す）。
func mapPage(pid int, start unix.PtraceRegs, prot uint64) (uint64, error) {
	at := pc(&start)
	saved := make([]byte, len(syscallCode))
	if _, err := unix.PtracePeekText(pid, uintptr(at), saved); err != nil {
		return 0, fmt.Errorf("read the first instruction: %w", err)
	}
	if err := poke(pid, at, syscallCode); err != nil {
		return 0, fmt.Errorf("write the system call: %w", err)
	}
	regs := start
	setupMmap(&regs, uint64(os.Getpagesize()), prot, unix.MAP_PRIVATE|unix.MAP_ANONYMOUS)
	if err := unix.PtraceSetRegs(pid, &regs); err != nil {
		return 0, fmt.Errorf("set registers for mmap: %w", err)
	}
	if err := unix.PtraceCont(pid, 0); err != nil {
		return 0, fmt.Errorf("run mmap: %w", err)
	}
	if err := waitTrap(pid); err != nil {
		return 0, fmt.Errorf("run mmap: %w", err)
	}
	if err := unix.PtraceGetRegs(pid, &regs); err != nil {
		return 0, fmt.Errorf("read the result of mmap: %w", err)
	}
	if err := poke(pid, at, saved); err != nil {
		return 0, fmt.Errorf("restore the first instruction: %w", err)
	}
	page := result(&regs)
	if e := -int64(page); e > 0 && e < 4096 {
		return 0, fmt.Errorf("mmap in the process: %w", syscall.Errno(e))
	}
	return page, nil
}

// waitTrap は、pid が SIGTRAP で止まるまで待つ。ほかの止まり方や終わりはエラーにする。
func waitTrap(pid int) error {
	for {
		var st unix.WaitStatus
		_, err := unix.Wait4(pid, &st, unix.WALL, nil)
		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case err != nil:
			return err
		case !st.Stopped():
			return fmt.Errorf("process ended (status %#x)", uint32(st))
		case st.StopSignal() != unix.SIGTRAP:
			return fmt.Errorf("stopped by %v", st.StopSignal())
		}
		return nil
	}
}

func poke(pid int, addr uint64, b []byte) error {
	n, err := unix.PtracePokeData(pid, uintptr(addr), b)
	if err == nil && n != len(b) {
		err = fmt.Errorf("wrote %d of %d bytes", n, len(b))
	}
	return err
}

// words は、命令の並びをリトルエンディアンのバイト列にする。
func words(code ...uint32) []byte {
	b := make([]byte, 0, 4*len(code))
	for _, w := range code {
		b = binary.LittleEndian.AppendUint32(b, w)
	}
	return b
}
