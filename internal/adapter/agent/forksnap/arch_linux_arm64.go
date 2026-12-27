package forksnap

import "golang.org/x/sys/unix"

// breakInsn は `BRK #0`。
var breakInsn = []byte{0x00, 0x00, 0x20, 0xd4}

// trapAdvance は、BRK に当たったあとのプログラムカウンタが、置いたアドレスから進んでいる分（arm64 は進まない）。
const trapAdvance = 0

func pc(r *unix.PtraceRegs) uint64         { return r.Pc }
func setPC(r *unix.PtraceRegs, v uint64)   { r.Pc = v }
func gPointer(r *unix.PtraceRegs) uint64   { return r.Regs[28] } // Go の ABIInternal で runtime.g を指すレジスタ
func syscallRet(r *unix.PtraceRegs) uint64 { return r.Regs[0] }

// setupSyscall は、syscall 命令 at（`SVC #0`）で、システムコール nr を引数 a0、a1（残りは 0）で呼ぶレジスタにする。
func setupSyscall(r *unix.PtraceRegs, at, nr, a0, a1 uint64) {
	r.Regs[8], r.Pc = nr, at
	r.Regs[0], r.Regs[1], r.Regs[2], r.Regs[3], r.Regs[4] = a0, a1, 0, 0, 0
}
