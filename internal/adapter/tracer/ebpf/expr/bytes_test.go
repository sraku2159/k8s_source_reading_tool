package expr_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
)

// flatMemory は、アドレス base から始まる buf だけがあるメモリ。hidden の範囲は読めない（メモリに載っていないページ）。
type flatMemory struct {
	base   uint64
	buf    []byte
	hidden [][2]uint64 // [lo, hi)
}

func (m flatMemory) ReadAt(p []byte, addr int64) (int, error) {
	lo, hi := uint64(addr), uint64(addr)+uint64(len(p))
	for _, h := range m.hidden {
		if lo < h[1] && h[0] < hi {
			return 0, errors.New("not present")
		}
	}
	if lo < m.base || hi > m.base+uint64(len(m.buf)) {
		return 0, errors.New("unmapped")
	}
	return copy(p, m.buf[lo-m.base:hi-m.base]), nil
}

// TestBytesToBoundary は、OpBytes の Size が BytesToBoundary のとき、長さが読めなければ次の 4 KiB の境目まで
// （MaxBytes まで）コピーすること（#686）。長さが読めれば BytesTruncate と同じ。
func TestBytesToBoundary(t *testing.T) {
	const base = 0x10000
	mem := flatMemory{base: base, buf: make([]byte, 4*expr.BoundaryBytes), hidden: [][2]uint64{{0x100, 0x200}}}
	mem.buf[0] = 24 // アドレス base に置いた長さ
	cases := []struct {
		name    string
		addr    uint64
		size    uint8
		lenAddr int64 // 長さを読むアドレス。0x100 は読めない
		want    int   // コピーするバイト数。-1 ならコピーしない
	}{
		{"length readable", base + 8, expr.BytesToBoundary, base, 24},
		{"length unreadable, near the boundary", base + expr.BoundaryBytes - 10, expr.BytesToBoundary, 0x100, 10},
		{"length unreadable, at the boundary", base + expr.BoundaryBytes, expr.BytesToBoundary, 0x100, expr.MaxBytes},
		{"length unreadable, truncate only", base + 8, expr.BytesTruncate, 0x100, -1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &expr.Program{
				Ops: []expr.Op{
					{Code: expr.OpConst, Dst: 0, Imm: int64(c.addr)},
					{Code: expr.OpConst, Dst: 1, Imm: c.lenAddr},
					{Code: expr.OpLoad, Dst: 2, A: 1, Size: 8},
					{Code: expr.OpBytes, Dst: 0, A: 0, B: 2, Size: c.size},
				},
				NumSlots: 3, NumStrings: 1,
			}
			got := expr.Run(p, nil, mem).Strings[0]
			switch {
			case c.want < 0 && got != nil:
				t.Errorf("copied %d bytes, want none", len(got))
			case c.want >= 0 && (got == nil || len(got) != c.want):
				t.Errorf("copied %d bytes (nil %v), want %d", len(got), got == nil, c.want)
			}
		})
	}
}
