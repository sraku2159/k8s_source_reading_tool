package binfo

import (
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"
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

// 命令の列は go1.27.4 でビルドした関数を go tool objdump で読んだもの（#548）。フレームが大きい関数では、桁あふれの
// 確かめ（JB、BCC）を読み飛ばし、スタックの確かめ（JBE、BLS）の次を返す。
func TestStackCheckEnd(t *testing.T) {
	for _, c := range []struct {
		name       string
		arch       Arch
		entry, end uint64
		code       []byte
		want       uint64
	}{
		{
			// CMPQ SP, 0x10(R14) / JBE / PUSHQ BP
			name: "amd64 small frame", arch: AMD64, entry: 0x47dc40, end: 0x47dd00,
			code: x86Code(t, "493b6610 0f869c000000 55"), want: 0x47dc4a,
		},
		{
			// MOVQ SP, R12 / SUBQ $0x1f90, R12 / JB / CMPQ R12, 0x10(R14) / JBE / PUSHQ BP
			name: "amd64 big frame", arch: AMD64, entry: 0x47db60, end: 0x47dc40,
			code: x86Code(t, "4989e4 4981ec901f0000 0f82a0000000 4d3b6610 0f8696000000 55"), want: 0x47db7a,
		},
		{
			// 最適化したビルドは飛び先が近いので、JB と JBE が2バイトの形になる。
			name: "amd64 big frame short jumps", arch: AMD64, entry: 0x47dbe0, end: 0x47dc40,
			code: x86Code(t, "4989e4 4981ec28860100 724a 4d3b6610 7644 55"), want: 0x47dbf2,
		},
		{
			name: "amd64 overflow check only", arch: AMD64, entry: 0x47db60, end: 0x47dc40,
			code: x86Code(t, "4989e4 4981ec901f0000 0f82a0000000 55"), want: 0x47db60,
		},
		{
			// PUSHQ BP / MOVQ SP, BP / SUBQ $0x48, SP（確かめのない関数）
			name: "amd64 no check", arch: AMD64, entry: 0x47dd00, end: 0x47dd80,
			code: x86Code(t, "55 4889e5 4883ec48"), want: 0x47dd00,
		},
		{
			// MOVD 16(R28), R16 / CMP R16, RSP / BLS / MOVD.W R30, -64(RSP)
			name: "arm64 small frame", arch: ARM64, entry: 0x88030, end: 0x88100,
			code: arm64Code(0xf9400b90, 0xeb3063ff, 0x54000549, 0xf81c0ffe), want: 0x8803c,
		},
		{
			// MOVD 16(R28), R16 / MOVD $8096, R27 / SUBS R27, RSP, R17 / BCC / CMP R16, R17 / BLS / MOVD $8224, R27
			name: "arm64 big frame", arch: ARM64, entry: 0x87f60, end: 0x88030,
			code: arm64Code(0xf9400b90, 0xd283f41b, 0xeb3b63f1, 0x54000583, 0xeb10023f, 0x54000549, 0xd284041b), want: 0x87f78,
		},
		{
			// 64KiB を超えるフレームは、比べる値を MOVD と MOVK の2命令で作るので、確かめが7命令目になる。
			name: "arm64 frame over 64KiB", arch: ARM64, entry: 0x88030, end: 0x88200,
			code: arm64Code(0xf9400b90, 0xd290c81b, 0xf2a0003b, 0xeb3b63f1, 0x54000743, 0xeb10023f, 0x54000709, 0xd11b03f4),
			want: 0x8804c,
		},
		{
			name: "arm64 overflow check only", arch: ARM64, entry: 0x87f60, end: 0x88030,
			code: arm64Code(0xf9400b90, 0xd283f41b, 0xeb3b63f1, 0x54000583, 0xd284041b), want: 0x87f60,
		},
		{
			// 飛び先が関数の外の B.LS は確かめではない。
			name: "arm64 branch outside", arch: ARM64, entry: 0x88030, end: 0x88040,
			code: arm64Code(0xf9400b90, 0xeb3063ff, 0x54000549, 0xf81c0ffe), want: 0x88030,
		},
		{
			name: "arm64 no check", arch: ARM64, entry: 0x88030, end: 0x88100,
			code: arm64Code(0xf81c0ffe, 0xf81f83fd), want: 0x88030,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := stackCheckEnd(c.arch, c.entry, c.end, c.code); got != c.want {
				t.Errorf("stackCheckEnd = %#x, want %#x", got, c.want)
			}
		})
	}
}
