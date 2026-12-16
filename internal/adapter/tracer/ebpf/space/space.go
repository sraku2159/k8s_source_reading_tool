// Package space は、番地がどのメモリの空間にあるかを決める（docs/experiments/0027-memory-space.md の案B）。
//
// カーネル（eBPF のプログラム）は観測した瞬間の値を写すだけで、空間はこのパッケージがユーザー空間で決める
// （docs/decisions/0007-ebpf-main-tracing.md の 2026-12-14 の追記）。決める順は、観測した goroutine のスタック、
// バイナリの節（グローバル変数、読み出し専用のデータ、コード）、ヒープのアリーナ、そのほか。
package space

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// Range は番地の範囲 [Lo, Hi)。Lo が Hi 以上なら空。
type Range struct {
	Lo, Hi uint64
}

// Contains は a が r の中なら true。
func (r Range) Contains(a uint64) bool { return r.Lo <= a && a < r.Hi }

// Section は、実行時の番地の範囲とその空間。
type Section struct {
	Range
	Space domain.Space
}

// Arenas は、番地がヒープのアリーナの中かを答える。ok が false なら、答えられなかった（対象のプロセスを読めない）。
type Arenas interface {
	Contains(addr uint64) (in, ok bool)
}

// Classifier は、1つのプロセスの番地の空間を決める。Sections は実行時の番地で持つ。Arenas が nil なら、
// どの節にも入らない番地を SpaceUnknown とする。
type Classifier struct {
	Sections []Section
	Arenas   Arenas
}

// Of は、番地 a の空間を返す。stack は観測した goroutine のスタックの範囲（読めなかったら空の範囲）。
// 0 は指す先がないので SpaceUnknown。ほかの goroutine のスタックはヒープのアリーナの中にあるので SpaceHeap になる。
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
