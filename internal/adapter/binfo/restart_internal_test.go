package binfo

import "testing"

// 命令の列は、go1.27.5 の GOARCH=arm64、-gcflags='all=-N -l' でビルドした関数を go tool objdump で読んだもの。STP だけは、Go 1.24 が
// 隣り合う2つのゼロの書き込みを1つにまとめた形で、asm7.go の case 76 から組み立てた。
func TestOnceAddr(t *testing.T) {
	const entry = 0x1000
	for _, c := range []struct {
		name string
		arch Arch
		code []byte
		want uint64
	}{
		{
			// ADD $(8<<12), RSP, R27 / MOVD 15288(R27), R1
			name: "load with a large offset", arch: ARM64,
			code: arm64Code(0x914023fb, 0xf95ddf61, 0xd28534a2), want: entry + 4,
		},
		{
			// ADD $616, RSP, R27 / STP (ZR, ZR), (R27)
			name: "pair store with an offset over 504", arch: ARM64,
			code: arm64Code(0x9109a3fb, 0xa9007f7f, 0xf94107e0), want: entry + 4,
		},
		{
			// MOVD $48048, R27 / SUB R27, RSP, R20 / STP (R29, R30), -8(R20)
			name: "prologue of a large frame", arch: ARM64,
			code: arm64Code(0xd297761b, 0xcb3b63f4, 0xa93ffa9d), want: entry + 4,
		},
		{
			// MOVZ $1, R27 / MOVK $1<<16, R27 / ADD R27, RSP, R27 / LDP (R27), (R0, R1)
			name: "longer sequence", arch: ARM64,
			code: arm64Code(0xd280003b, 0xf2a0003b, 0x8b3b63fb, 0xa9400760), want: entry + 12,
		},
		{
			// MOVD ZR, 616(RSP) / ADD $(8<<12), RSP, R27。列は次の命令から始まる。
			name: "single instruction", arch: ARM64,
			code: arm64Code(0xf90137ff, 0x914023fb, 0xf95ddf61), want: entry,
		},
		{
			// CMP $32, R1（SUBS、書き先は ZR）
			name: "instruction that does not set R27", arch: ARM64,
			code: arm64Code(0xf100803f, 0xd65f03c0), want: entry,
		},
		{
			// STP (R27, R0), (RSP)。下の5ビットは書き先でなく、書く値のレジスタ。
			name: "store of R27", arch: ARM64,
			code: arm64Code(0xa90003fb, 0xd65f03c0), want: entry,
		},
		{
			name: "sequence without an end", arch: ARM64,
			code: arm64Code(0xd280003b, 0xd280003b), want: entry,
		},
		{
			name: "longer than the runtime restarts", arch: ARM64,
			code: arm64Code(0xd280003b, 0xd280003b, 0xd280003b, 0xd280003b, 0xd280003b, 0xd280003b, 0xd65f03c0), want: entry,
		},
		{
			name: "amd64", arch: AMD64,
			code: x86Code(t, "55 4889e5"), want: entry,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := onceAddr(function{arch: c.arch, entry: entry, code: c.code}, entry); got != c.want {
				t.Errorf("onceAddr = %#x, want %#x", got, c.want)
			}
		})
	}
}
