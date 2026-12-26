package hold

import (
	"encoding/binary"
	"slices"

	"golang.org/x/sys/unix"
)

// syscallCode は syscall; int3。
var syscallCode = []byte{0x0f, 0x05, 0xcc}

func pc(r *unix.PtraceRegs) uint64     { return r.Rip }
func result(r *unix.PtraceRegs) uint64 { return r.Rax }

// jump は、次に実行する命令を at にする。Orig_rax を -1 にするのは、カーネルが exec をやり直さないようにするため。
func jump(r *unix.PtraceRegs, at uint64) { r.Rip, r.Orig_rax = at, ^uint64(0) }

// setupMmap は、syscallCode で mmap(0, size, prot, flags, -1, 0) を呼ぶレジスタにする。
func setupMmap(r *unix.PtraceRegs, size, prot, flags uint64) {
	r.Rax, r.Orig_rax = unix.SYS_MMAP, ^uint64(0)
	r.Rdi, r.Rsi, r.Rdx, r.R10, r.R8, r.R9 = 0, size, prot, flags, ^uint64(0), 0
}

// waitCode は、アドレス signal の 4 バイト（合図）が 0 でなくなるか、n 回眠るまで待ってから entry に飛ぶ命令を返す。
// n 回眠って飛ぶときは、signal+4 の 4 バイトに 0 でない値を書く（Release が、先に動き出したことを知るため）。
// 使うレジスタは、exec の直後と同じ 0 に戻す。どのアドレスに置いても動く命令だけを使う。
func waitCode(entry, signal uint64, n uint32) []byte {
	u32 := func(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
	u64 := func(v uint64) []byte { return binary.LittleEndian.AppendUint64(nil, v) }
	body := slices.Concat(
		[]byte{0x68}, u32(uint32(interval)), // push interval（tv_nsec）
		[]byte{0x6a, 0x00},                                        // push 0（tv_sec）
		[]byte{0x48, 0x89, 0xe7, 0x31, 0xf6},                      // mov rdi, rsp; xor esi, esi
		[]byte{0xb8}, u32(unix.SYS_NANOSLEEP), []byte{0x0f, 0x05}, // mov eax, SYS_nanosleep; syscall
		[]byte{0x48, 0x83, 0xc4, 0x10, 0xff, 0xcb}, // add rsp, 16; dec ebx
	)
	expire := slices.Concat(
		[]byte{0x48, 0xb8}, u64(signal), // mov rax, signal
		[]byte{0xc7, 0x40, 0x04}, u32(1), // mov dword [rax+4], 1
	)
	check := slices.Concat(
		[]byte{0x48, 0xb8}, u64(signal), []byte{0x83, 0x38, 0x00}, // mov rax, signal; cmp dword [rax], 0
		[]byte{0x75, byte(len(body) + 2 + len(expire))}, // jne（body、jnz、expire を飛ばす）
	)
	return slices.Concat(
		[]byte{0xbb}, u32(n), // mov ebx, n
		check, body,
		[]byte{0x75, byte(-(len(check) + len(body) + 2))}, // jnz（check に戻る）
		expire,
		[]byte{0x31, 0xc0, 0x31, 0xdb, 0x31, 0xc9, 0x31, 0xff}, // xor eax, ebx, ecx, edi
		[]byte{0x45, 0x31, 0xdb},                               // xor r11d, r11d
		[]byte{0xff, 0x25, 0x00, 0x00, 0x00, 0x00}, u64(entry), // jmp [rip]（すぐ後ろの 8 バイト）
	)
}
