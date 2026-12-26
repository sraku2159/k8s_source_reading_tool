package binfo

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
)

// x86Code は、go tool objdump が出す16進の命令を空白でつないだものを機械語に直す。
func x86Code(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// arm64Code は、arm64 の命令の語を、メモリに置く順（リトルエンディアン）の機械語に直す。
func arm64Code(words ...uint32) []byte {
	b := make([]byte, 4*len(words))
	for i, w := range words {
		binary.LittleEndian.PutUint32(b[4*i:], w)
	}
	return b
}

// morestackAt と otherAt は、テストの関数が呼ぶアドレス。morestackAt だけを runtime.morestack の仲間とみなす。
const (
	morestackAt = 0x20000
	otherAt     = 0x21000
)

// x86Call は、アドレス at に置く、to への CALL の機械語。
func x86Call(at, to uint64) []byte {
	return binary.LittleEndian.AppendUint32([]byte{0xe8}, uint32(to-at-5))
}

// arm64Branch は、アドレス at に置く、to への BL（call が true）か B の語。
func arm64Branch(at, to uint64, call bool) uint32 {
	w := uint32(0x14000000)
	if call {
		w = 0x94000000
	}
	return w | uint32(int64(to-at)/4)&0x03ffffff
}

// body は、アドレス entry から end までの関数。blocks の機械語をそれぞれのアドレスに置き、残りを NOP で埋める。
func body(arch Arch, entry, end uint64, blocks map[uint64][]byte) function {
	nop := []byte{0x90}
	if arch == ARM64 {
		nop = arm64Code(0xd503201f)
	}
	code := bytes.Repeat(nop, int(end-entry)/len(nop))
	for at, b := range blocks {
		copy(code[at-entry:], b)
	}
	return function{arch: arch, entry: entry, code: code}
}

// 命令の列は、ことわりがなければ go1.27.4 でビルドした関数を go tool objdump で読んだもの（#548、#945）。確かめの飛び先には、
// runtime.morestack を呼ぶ命令を置く。
func TestStackCheckEnd(t *testing.T) {
	for _, c := range []struct {
		name       string
		arch       Arch
		entry, end uint64
		blocks     map[uint64][]byte
		want       uint64
	}{
		{
			// CMPQ SP, 0x10(R14) / JBE / PUSHQ BP。飛び先は MOVQ AX, 0x8(SP) / MOVQ BX, 0x10(SP) / CALL。
			name: "amd64 small frame", arch: AMD64, entry: 0x7dc40, end: 0x7dd00,
			blocks: map[uint64][]byte{
				0x7dc40: x86Code(t, "493b6610 0f869c000000 55"),
				0x7dce6: append(x86Code(t, "4889442408 48895c2410"), x86Call(0x7dcf0, morestackAt)...),
			},
			want: 0x7dc4a,
		},
		{
			// MOVQ SP, R12 / SUBQ $0x1f90, R12 / JB / CMPQ R12, 0x10(R14) / JBE / PUSHQ BP
			name: "amd64 big frame", arch: AMD64, entry: 0x7db60, end: 0x7dc40,
			blocks: map[uint64][]byte{
				0x7db60: x86Code(t, "4989e4 4981ec901f0000 0f82a0000000 4d3b6610 0f8696000000 55"),
				0x7dc10: x86Call(0x7dc10, morestackAt),
			},
			want: 0x7db7a,
		},
		{
			// 最適化したビルドは飛び先が近いので、JB と JBE が2バイトの形になる。
			name: "amd64 big frame short jumps", arch: AMD64, entry: 0x7dbe0, end: 0x7dc40,
			blocks: map[uint64][]byte{
				0x7dbe0: x86Code(t, "4989e4 4981ec28860100 724a 4d3b6610 7644 55"),
				0x7dc36: x86Call(0x7dc36, morestackAt),
			},
			want: 0x7dbf2,
		},
		{
			// go1.8.7: MOVQ FS:-8, CX / MOVQ 0x10(CX), SI / CMPQ SI, $-0x522 / JE / LEAQ 0x370(SP), AX / SUBQ SI, AX /
			// CMPQ AX, $0x2250 / JBE / SUBQ $0x1f60, SP
			name: "amd64 big frame Go 1.8", arch: AMD64, entry: 0x529b0, end: 0x52a80,
			blocks: map[uint64][]byte{
				0x529b0: x86Code(t, "64488b0c25f8ffffff 488b7110 4881fedefaffff 0f84aa000000 488d842470030000 4829f0 483d50220000 0f8693000000 4881ec601f0000"),
				0x52a74: x86Call(0x52a74, morestackAt),
			},
			want: 0x529e1,
		},
		{
			name: "amd64 overflow check only", arch: AMD64, entry: 0x7db60, end: 0x7dc40,
			blocks: map[uint64][]byte{
				0x7db60: x86Code(t, "4989e4 4981ec901f0000 0f82a0000000 55"),
				0x7dc10: x86Call(0x7dc10, morestackAt),
			},
			want: 0x7db60,
		},
		{
			// PUSHQ BP / MOVQ SP, BP / SUBQ $0x48, SP（確かめのない関数）
			name: "amd64 no check", arch: AMD64, entry: 0x7dd00, end: 0x7dd80,
			blocks: map[uint64][]byte{0x7dd00: x86Code(t, "55 4889e5 4883ec48")},
			want:   0x7dd00,
		},
		{
			// internal/byteorder.LEUint16。添字の確かめの JBE は、runtime.panicBounds を呼ぶところへ飛ぶ。
			// PUSHQ BP / MOVQ SP, BP / MOVQ AX, 0x10(SP) / CMPQ BX, $0x1 / JBE / MOVZX 0(AX), AX / POPQ BP / RET / CALL
			name: "amd64 no check with a bounds check", arch: AMD64, entry: 0x2d00, end: 0x2d20,
			blocks: map[uint64][]byte{
				0x2d00: x86Code(t, "55 4889e5 4889442410 4883fb01 7605 0fb700 5d c3"),
				0x2d14: x86Call(0x2d14, otherAt),
			},
			want: 0x2d00,
		},
		{
			// MOVD 16(R28), R16 / CMP R16, RSP / BLS / MOVD.W R30, -64(RSP)。飛び先は MOVD R0, 8(RSP) / MOVD R30, R3 / BL。
			name: "arm64 small frame", arch: ARM64, entry: 0x88030, end: 0x88100,
			blocks: map[uint64][]byte{
				0x88030: arm64Code(0xf9400b90, 0xeb3063ff, 0x54000549, 0xf81c0ffe),
				0x880e0: arm64Code(0xf90007e0, 0xaa1e03e3, arm64Branch(0x880e8, morestackAt, true)),
			},
			want: 0x8803c,
		},
		{
			// MOVD 16(R28), R16 / MOVD $8096, R27 / SUBS R27, RSP, R17 / BCC / CMP R16, R17 / BLS / MOVD $8224, R27
			name: "arm64 big frame", arch: ARM64, entry: 0x87f60, end: 0x88030,
			blocks: map[uint64][]byte{
				0x87f60: arm64Code(0xf9400b90, 0xd283f41b, 0xeb3b63f1, 0x54000583, 0xeb10023f, 0x54000549, 0xd284041b),
				0x8801c: arm64Code(arm64Branch(0x8801c, morestackAt, true)),
			},
			want: 0x87f78,
		},
		{
			// 64KiB を超えるフレームは、比べる値を MOVD と MOVK の2命令で作るので、確かめが7命令目になる。
			name: "arm64 frame over 64KiB", arch: ARM64, entry: 0x88030, end: 0x88200,
			blocks: map[uint64][]byte{
				0x88030: arm64Code(0xf9400b90, 0xd290c81b, 0xf2a0003b, 0xeb3b63f1, 0x54000743, 0xeb10023f, 0x54000709, 0xd11b03f4),
				0x88128: arm64Code(arm64Branch(0x88128, morestackAt, true)),
			},
			want: 0x8804c,
		},
		{
			// go1.8.7: MOVD 16(R28), R1 / MOVD $-1314, R27 / CMP R27, R1 / BEQ / ADD $880, RSP, R2 / SUB R1, R2, R2 /
			// MOVD $8784, R3 / CMP R3, R2 / BLS / MOVD $8032, R27。確かめが9命令目になる。
			name: "arm64 big frame Go 1.8", arch: ARM64, entry: 0x5a770, end: 0x5a870,
			blocks: map[uint64][]byte{
				0x5a770: arm64Code(0xf9400b81, 0x9280a43b, 0xeb1b003f, 0x54000640, 0x910dc3e2, 0xcb010042, 0xd2844a03, 0xeb03005f, 0x540005a9, 0xd283ec1b),
				0x5a844: arm64Code(0xaa1e03e3, arm64Branch(0x5a848, morestackAt, true)),
			},
			want: 0x5a794,
		},
		{
			// go1.16.15 で 64KiB を超えるフレーム。比べる値が MOVD と MOVK の2命令になり、確かめが10命令目になる。
			name: "arm64 frame over 64KiB Go 1.16", arch: ARM64, entry: 0x71c30, end: 0x71d40,
			blocks: map[uint64][]byte{
				0x71c30: arm64Code(0xf9400b81, 0x9280a43b, 0xeb1b003f, 0x54000780, 0x910e83e2, 0xcb010042, 0xd2913e03, 0xf2a00023, 0xeb03005f, 0x540006c9, 0xd11b43fb),
				0x71d2c: arm64Code(0xaa1e03e3, arm64Branch(0x71d30, morestackAt, true)),
			},
			want: 0x71c58,
		},
		{
			// 1MiB を超える関数では、BLS が直接届かないので、近くに置いた B に飛ぶ。
			// MOVD 16(R28), R16 / CMP R16, RSP / BLS 2(PC) / JMP 2(PC) / JMP（遠く） / MOVD.W R30, -32(RSP)
			name: "arm64 far morestack", arch: ARM64, entry: 0x8d670, end: 0x8d770,
			blocks: map[uint64][]byte{
				0x8d670: arm64Code(0xf9400b90, 0xeb3063ff, 0x54000049, 0x14000002, arm64Branch(0x8d680, 0x8d760, false), 0xf81e0ffe),
				0x8d760: arm64Code(0xf90007e0, 0xaa1e03e3, arm64Branch(0x8d768, morestackAt, true)),
			},
			want: 0x8d67c,
		},
		{
			name: "arm64 overflow check only", arch: ARM64, entry: 0x87f60, end: 0x88030,
			blocks: map[uint64][]byte{
				0x87f60: arm64Code(0xf9400b90, 0xd283f41b, 0xeb3b63f1, 0x54000583, 0xd284041b),
				0x8801c: arm64Code(arm64Branch(0x8801c, morestackAt, true)),
			},
			want: 0x87f60,
		},
		{
			// 飛び先が関数の外の B.LS は確かめではない。
			name: "arm64 branch outside", arch: ARM64, entry: 0x88030, end: 0x88040,
			blocks: map[uint64][]byte{0x88030: arm64Code(0xf9400b90, 0xeb3063ff, 0x54000549, 0xf81c0ffe)},
			want:   0x88030,
		},
		{
			name: "arm64 no check", arch: ARM64, entry: 0x88030, end: 0x88100,
			blocks: map[uint64][]byte{0x88030: arm64Code(0xf81c0ffe, 0xf81f83fd)},
			want:   0x88030,
		},
		{
			// CMP X1, X0 / B.LS / RET / RET。確かめのない小さな関数の、ふつうの比較（#945 の再現）。
			name: "arm64 no check with a comparison", arch: ARM64, entry: 0x10000, end: 0x10010,
			blocks: map[uint64][]byte{0x10000: arm64Code(0xeb01001f, 0x54000049, 0xd65f03c0, 0xd65f03c0)},
			want:   0x10000,
		},
		{
			// 比較の先で、runtime.morestack でない関数を呼ぶ。
			name: "arm64 no check with a call", arch: ARM64, entry: 0x10000, end: 0x10010,
			blocks: map[uint64][]byte{
				0x10000: arm64Code(0xeb01001f, 0x54000049, 0xd65f03c0, arm64Branch(0x1000c, otherAt, true)),
			},
			want: 0x10000,
		},
		{
			// 比較の先が、呼び出しのない無限ループ。たどるのを途中でやめる。
			name: "arm64 no check with a loop", arch: ARM64, entry: 0x10000, end: 0x10010,
			blocks: map[uint64][]byte{0x10000: arm64Code(0xeb01001f, 0x54000049, 0xd65f03c0, 0x14000000)},
			want:   0x10000,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			fn := body(c.arch, c.entry, c.end, c.blocks)
			if got := stackCheckEnd(fn, func(pc uint64) bool { return pc == morestackAt }); got != c.want {
				t.Errorf("stackCheckEnd = %#x, want %#x", got, c.want)
			}
		})
	}
}

// 本物のバイナリの全関数で、入口をずらすのは、本体に runtime.morestack の呼び出しがある関数だけで、そういう関数は必ずずらす。
// 前の Go は KAIDOKU_BINFO_GO_VERSIONS に挙げて確かめる（対応している中でいちばん古い go1.8.7 と、フレームが大きいときの形が
// 変わる前の go1.16.15 など）。
func TestEntryAfterStackCheckEveryFunction(t *testing.T) {
	for _, tc := range testtarget.Toolchains() {
		for _, arch := range []Arch{AMD64, ARM64} {
			t.Run("go="+tc+"/"+string(arch), func(t *testing.T) {
				b, err := Open(testtarget.OldGo(t, tc, string(arch)))
				if err != nil {
					t.Fatal(err)
				}
				defer b.Close()
				for _, fs := range b.funcs {
					for _, f := range fs {
						checkShift(t, b, f)
					}
				}
				for name, checked := range map[string]bool{"main.atMost": false, "main.bigFrame": true, "main.hugeFrame": true} {
					fs, err := b.Funcs(name)
					if err != nil {
						t.Fatal(err)
					}
					got, err := b.EntryAfterStackCheck(fs[0])
					if err != nil || (got != fs[0].Entry) != checked {
						t.Errorf("EntryAfterStackCheck(%s) = %#x, %v (entry %#x), want it moved: %v", name, got, err, fs[0].Entry, checked)
					}
				}
			})
		}
	}
}

// checkShift は、関数 f で確かめのあとへ進むかどうかが、本体の runtime.morestack の呼び出しの有無と合うことを確かめる。
// 確かめのあとの、やり直しの列（onceAddr）の分は別に足す。
func checkShift(t *testing.T, b *Binary, f *Func) {
	t.Helper()
	code, err := b.code(f)
	if err != nil {
		t.Fatal(err)
	}
	fn := function{arch: b.Arch, entry: f.Entry, code: code}
	calls := false
	for pc := f.Entry; pc < f.End && !calls; {
		in := fn.insnAt(pc)
		calls = in.flow == flowCall && b.isMorestack(in.target)
		// x86asm が読めない命令（AVX など）は、1バイトずつ飛ばす。
		pc = max(in.next, pc+1)
	}
	end := stackCheckEnd(fn, b.isMorestack)
	if moved := end != f.Entry; moved != calls {
		t.Errorf("stackCheckEnd(%s) = %#x (entry %#x), but the body calls runtime.morestack: %v", f.Name, end, f.Entry, calls)
	}
	if got, err := b.EntryAfterStackCheck(f); err != nil || got != onceAddr(fn, end) {
		t.Errorf("EntryAfterStackCheck(%s) = %#x, %v, want %#x", f.Name, got, err, onceAddr(fn, end))
	}
}
