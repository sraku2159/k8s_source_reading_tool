// Package expr は、観測の式（docs/decisions/0008-probe-expressions.md の文法）を、eBPF の追跡のための2つの部分に
// 翻訳する。1つは、観測した瞬間にカーネルでメモリを読む手順（Op の並び）。もう1つは、読んだ値の上でユーザー空間が
// 評価する式の木（比べる、足す、引く、&&、||、型の確かめ、文字列にする）。
//
// 読む手順は、決まった形の命令を順に実行するだけの小さな機械にする。eBPF のプログラムはこの命令を解釈する
// （検証器を通すため、命令の数と、値を置く場所の数に上限がある）。Run は同じ機械の Go の実装で、テストと、
// eBPF のプログラムの結果を確かめる参照に使う。
package expr

import (
	"encoding/binary"
	"fmt"
)

// 上限（0008 の「上限」）。数は始める値で、eBPF のプログラムの検証器と ring buffer の大きさに合わせて決め直す。
const (
	// MaxReadsPerPath は、道筋1本あたりのメモリの読み出しの回数の上限（OpLoad と OpBytes の数）。
	MaxReadsPerPath = 8
	// MaxBytes は、文字列と []byte を写すバイト数の上限。超えたら切り詰めずに読めない値にする。
	MaxBytes = 512
	// MaxOps は、1つの観測する位置の読む手順の命令の数の上限。
	MaxOps = 256
	// MaxSlots は、読んだ値を置く場所の数の上限。
	MaxSlots = 255
	// MaxStrings は、1つの観測する位置で写す文字列の数の上限。フレームの値（0009）でも使う（変数ごとに1〜3つ）。
	MaxStrings = 48
)

// OpCode は読む手順の命令の種類。
type OpCode uint8

const (
	// OpReg は、Dst に、観測した瞬間のレジスタ A（DWARF のレジスタの番号）の値を置く。
	OpReg OpCode = iota + 1
	// OpAddr は、Dst に、レジスタ A の値に Imm を足した番地を置く。
	OpAddr
	// OpConst は、Dst に Imm を置く。
	OpConst
	// OpLoad は、Dst に、番地 Slot[A]+Imm から Size バイト（1、2、4、8）を読んだ値を置く（足りない上位は 0）。
	OpLoad
	// OpIndex は、Slot[B] < Slot[C]（符号なしで比べる）なら Dst に Slot[A]+Slot[B]*Imm を置き、そうでなければ
	// Dst を読めない値にする。スライスと配列の要素の番地を、範囲を確かめてから計算する。
	OpIndex
	// OpBytes は、Slot[B] が MaxBytes 以下なら、番地 Slot[A] から Slot[B] バイトを文字列 Dst に写す。超えたら
	// 文字列 Dst を読めない値にする。Size が 1 なら、超えたときは MaxBytes バイトだけ写す（フレームの値を記録するとき）。
	OpBytes
)

// Op は読む手順の1つの命令。A、B、C は値を置く場所の番号（OpReg と OpAddr の A だけはレジスタの番号）。
// 命令は前から順に実行し、読めない値を使う命令の結果は読めない値になる。
type Op struct {
	Code    OpCode
	Dst     uint8
	A, B, C uint8
	Size    uint8
	Imm     int64
}

func (o Op) String() string {
	switch o.Code {
	case OpReg:
		return fmt.Sprintf("s%d = reg%d", o.Dst, o.A)
	case OpAddr:
		return fmt.Sprintf("s%d = reg%d%+d", o.Dst, o.A, o.Imm)
	case OpConst:
		return fmt.Sprintf("s%d = %d", o.Dst, o.Imm)
	case OpLoad:
		return fmt.Sprintf("s%d = load%d(s%d%+d)", o.Dst, o.Size*8, o.A, o.Imm)
	case OpIndex:
		return fmt.Sprintf("s%d = s%d + s%d*%d if s%d < s%d", o.Dst, o.A, o.B, o.Imm, o.B, o.C)
	case OpBytes:
		if o.Size == 1 {
			return fmt.Sprintf("str%d = bytes(s%d, min(s%d, %d))", o.Dst, o.A, o.B, MaxBytes)
		}
		return fmt.Sprintf("str%d = bytes(s%d, s%d)", o.Dst, o.A, o.B)
	}
	return fmt.Sprintf("op%d", o.Code)
}

// Slot は、読む手順が置いた1つの値。OK が false なら読めなかった。
type Slot struct {
	V  uint64
	OK bool
}

// Frame は、1回の観測で読む手順を実行した結果。Strings[i] が nil なら、文字列 i は読めなかった。
type Frame struct {
	Slots   []Slot
	Strings [][]byte
}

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
			if !ok(o.A, o.B) {
				break
			}
			n := s[o.B].V
			if n > MaxBytes {
				if o.Size != 1 {
					break
				}
				n = MaxBytes
			}
			buf := make([]byte, n)
			if n, _ := mem.ReadAt(buf, int64(s[o.A].V)); n == len(buf) {
				f.Strings[o.Dst] = buf
			}
		}
	}
	return f
}
