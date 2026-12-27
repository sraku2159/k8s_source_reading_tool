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

// setupSyscall は、syscall 命令 at で、システムコール nr を引数 a0、a1（残りは 0）で呼ぶレジスタにする。
func setupSyscall(r *unix.PtraceRegs, at, nr, a0, a1 uint64) {
	r.Rax, r.Orig_rax, r.Rip = nr, ^uint64(0), at
	r.Rdi, r.Rsi, r.Rdx, r.R10, r.R8 = a0, a1, 0, 0, 0
}
