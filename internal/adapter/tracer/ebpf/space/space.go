// Package space は、アドレスがどのメモリの空間にあるかを決める（docs/experiments/0027-memory-space.md の案B）。
//
// カーネル（eBPF のプログラム）は観測した瞬間の値をコピーするだけで、空間はこのパッケージがユーザー空間で決める
// （docs/decisions/0007-ebpf-main-tracing.md の 2026-12-14 の追記）。決める順は、観測した goroutine のスタック、
// バイナリのセクション（グローバル変数、読み出し専用のデータ、コード）、ヒープのアリーナ、そのほか。
package space

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// Range はアドレスの範囲 [Lo, Hi)。Lo が Hi 以上なら空。
type Range struct {
	Lo, Hi uint64
}

// Contains は a が r の中なら true。
func (r Range) Contains(a uint64) bool { return r.Lo <= a && a < r.Hi }

// Section は、実行時のアドレスの範囲とその空間。
type Section struct {
	Range
	Space domain.Space
}

// Arenas は、アドレスがヒープのアリーナの中かを答える。ok が false なら、答えられなかった（対象のプロセスを読めない）。
type Arenas interface {
	Contains(addr uint64) (in, ok bool)
}

// Classifier は、1つのプロセスのアドレスの空間を決める。Sections は実行時のアドレスで持つ。Arenas が nil なら、
// どのセクションにも入らないアドレスを SpaceUnknown とする。
type Classifier struct {
	Sections []Section
	Arenas   Arenas
}

// Of は、アドレス a の空間を返す。stack は観測した goroutine のスタックの範囲（読めなかったら空の範囲）。
// 0 はポインタの先がないので SpaceUnknown。ほかの goroutine のスタックはヒープのアリーナの中にあるので SpaceHeap になる。
func (c Classifier) Of(a uint64, stack Range) domain.Space {
	if a == 0 {
		return domain.SpaceUnknown
	}
	if stack.Contains(a) {
		return domain.SpaceStack
	}
	for _, s := range c.Sections {
		if s.Contains(a) {
			return s.Space
		}
	}
	if c.Arenas == nil {
		return domain.SpaceUnknown
	}
	switch in, ok := c.Arenas.Contains(a); {
	case !ok:
		return domain.SpaceUnknown
	case in:
		return domain.SpaceHeap
	default:
		return domain.SpaceOther
	}
}
