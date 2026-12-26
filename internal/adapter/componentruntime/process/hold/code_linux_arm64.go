package hold

import "golang.org/x/sys/unix"

// syscallCode は svc #0; brk #0。
var syscallCode = words(0xd4000001, 0xd4200000)

func pc(r *unix.PtraceRegs) uint64     { return r.Pc }
func result(r *unix.PtraceRegs) uint64 { return r.Regs[0] }

// jump は、次に実行する命令を at にする。
func jump(r *unix.PtraceRegs, at uint64) { r.Pc = at }

// setupMmap は、syscallCode で mmap(0, size, prot, flags, -1, 0) を呼ぶレジスタにする。
func setupMmap(r *unix.PtraceRegs, size, prot, flags uint64) {
	r.Regs[8] = unix.SYS_MMAP
	r.Regs[0], r.Regs[1], r.Regs[2], r.Regs[3], r.Regs[4], r.Regs[5] = 0, size, prot, flags, ^uint64(0), 0
}

// waitCode は、アドレス signal の 4 バイト（合図）が 0 でなくなるか、n 回眠るまで待ってから entry に飛ぶ命令を返す。
// n 回眠って飛ぶときは、signal+4 の 4 バイトに 0 でない値を書く（Release が、先に動き出したことを知るため）。
// 使うレジスタは、飛ぶのに使う x16（呼び出しのあいだに壊してよいと決まっているレジスタ）のほかは、exec の直後と同じ 0 に
// 戻す。どのアドレスに置いても動く命令だけを使う。
func waitCode(entry, signal uint64, n uint32) []byte {
	const loop, out, literals = 4, 17, 24 // 下の並びでの位置（命令の数）
	low, high := func(v uint32) uint32 { return (v & 0xffff) << 5 }, func(v uint32) uint32 { return (v >> 16) << 5 }
	to := func(from, to int) uint32 { return (uint32(to-from) & 0x7ffff) << 5 }
	return words(
		0x5280000c|low(n), 0x72a0000c|high(n), // w12 = n
		0x5280000b|low(uint32(interval)), 0x72a0000b|high(uint32(interval)), // w11 = interval
		// loop:
		0x58000009|to(4, literals+2),       // ldr x9, signal
		0xb9400129,                         // ldr w9, [x9]
		0x35000009|to(6, out),              // cbnz w9, out
		0xa9bf2fff,                         // stp xzr, x11, [sp, #-16]!（tv_sec と tv_nsec）
		0x910003e0,                         // mov x0, sp
		0xaa1f03e1,                         // mov x1, xzr
		0x52800008|low(unix.SYS_NANOSLEEP), // mov w8, #SYS_nanosleep
		0xd4000001,                         // svc #0
		0x910043ff,                         // add sp, sp, #16
		0x5100058c,                         // sub w12, w12, #1
		0x3500000c|to(14, loop),            // cbnz w12, loop
		0x58000009|to(15, literals+2),      // ldr x9, signal
		0xb900052b,                         // str w11, [x9, #4]
		// out:
		0xaa1f03e0, 0xaa1f03e8, 0xaa1f03e9, 0xaa1f03eb, 0xaa1f03ec, // x0, x8, x9, x11, x12 = 0
		0x58000010|to(22, literals), // ldr x16, entry
		0xd61f0200,                  // br x16
		// literals:
		uint32(entry), uint32(entry>>32), uint32(signal), uint32(signal>>32),
	)
}
