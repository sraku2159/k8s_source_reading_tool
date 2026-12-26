package forksnap

import "golang.org/x/sys/unix"

// breakInsn は int3。
var breakInsn = []byte{0xcc}

// trapAdvance は、int3 に当たったあとのプログラムカウンタが、置いたアドレスから進んでいる分。
const trapAdvance = 1

func pc(r *unix.PtraceRegs) uint64         { return r.Rip }
func setPC(r *unix.PtraceRegs, v uint64)   { r.Rip = v }
func gPointer(r *unix.PtraceRegs) uint64   { return r.R14 } // Go の ABIInternal で runtime.g を指すレジスタ
func syscallRet(r *unix.PtraceRegs) uint64 { return r.Rax }

// setupClone は、syscall 命令 at で clone(flags, 0, 0, 0, 0) を呼ぶレジスタにする。
func setupClone(r *unix.PtraceRegs, at, flags uint64) {
	r.Rax, r.Orig_rax, r.Rip = unix.SYS_CLONE, ^uint64(0), at
	r.Rdi, r.Rsi, r.Rdx, r.R10, r.R8 = flags, 0, 0, 0, 0
}
