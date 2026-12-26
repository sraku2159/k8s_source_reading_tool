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

// setupClone は、syscall 命令 at（`SVC #0`）で clone(flags, 0, 0, 0, 0) を呼ぶレジスタにする。arm64 には fork の
// syscall がないので、どちらの CPU でも clone を使う。
func setupClone(r *unix.PtraceRegs, at, flags uint64) {
	r.Regs[8], r.Pc = unix.SYS_CLONE, at
	r.Regs[0], r.Regs[1], r.Regs[2], r.Regs[3], r.Regs[4] = flags, 0, 0, 0, 0
}
