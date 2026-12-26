package expr

// テストだけで使う、読む手順の Go の実装。本番では eBPF のプログラムが同じ手順を実行するので、ここに置く。
// 外のテストのパッケージ（expr_test）からも expr.Run、expr.Memory として使える。

import "encoding/binary"

// Memory は、観測している瞬間の対象のプロセスのメモリ。
type Memory interface {
	ReadAt(p []byte, addr int64) (int, error)
}

// Run は、読む手順を Go で実行する（eBPF のプログラムと同じ意味の参照の実装）。regs は DWARF のレジスタの番号で
// 引く、観測した瞬間のレジスタの値。
func Run(p *Program, regs []uint64, mem Memory) Frame {
	f := Frame{Slots: make([]Slot, p.NumSlots), Strings: make([][]byte, p.NumStrings)}
	s := f.Slots
	ok := func(i ...uint8) bool {
		for _, x := range i {
			if !s[x].OK {
				return false
			}
		}
		return true
	}
	for _, o := range p.Ops {
		switch o.Code {
		case OpReg, OpAddr:
			if int(o.A) < len(regs) {
				s[o.Dst] = Slot{regs[o.A] + uint64(o.Imm), true}
			}
		case OpConst:
			s[o.Dst] = Slot{uint64(o.Imm), true}
		case OpLoad:
			if !ok(o.A) || o.Size == 0 || o.Size > 8 {
				break
			}
			var buf [8]byte
			if n, _ := mem.ReadAt(buf[:o.Size], int64(s[o.A].V+uint64(o.Imm))); n == int(o.Size) {
				s[o.Dst] = Slot{binary.LittleEndian.Uint64(buf[:]), true}
			}
		case OpIndex:
			if ok(o.A, o.B, o.C) && s[o.B].V < s[o.C].V {
				s[o.Dst] = Slot{s[o.A].V + s[o.B].V*uint64(o.Imm), true}
			}
		case OpBytes:
			n, copied := bytesLen(o, s)
			if !copied {
				break
			}
			buf := make([]byte, n)
			if n, _ := mem.ReadAt(buf, int64(s[o.A].V)); n == len(buf) {
				f.Strings[o.Dst] = buf
			}
		}
	}
	return f
}

// bytesLen は、OpBytes がコピーするバイト数。copied が false ならコピーしない（文字列は読めない値）。
func bytesLen(o Op, s []Slot) (n uint64, copied bool) {
	switch {
	case !s[o.A].OK:
		return 0, false
	case s[o.B].OK:
		n = s[o.B].V
	case o.Size == BytesToBoundary:
		n = BoundaryBytes - s[o.A].V%BoundaryBytes
	default:
		return 0, false
	}
	if n > MaxBytes {
		if o.Size == 0 {
			return 0, false
		}
		n = MaxBytes
	}
	return n, true
}
