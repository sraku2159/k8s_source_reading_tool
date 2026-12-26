package domain

import "fmt"

// Space はメモリの空間。分け方は docs/experiments/0027-memory-space.md の案B。
// ほかの goroutine のスタックはヒープの中に取られるので、SpaceHeap になる（その記録の「案B」）。
type Space string

const (
	// SpaceUnknown は、分からない（読めなかった、古い記録）。
	SpaceUnknown Space = ""
	// SpaceRegister は、変数そのものがレジスタにある。値そのものの空間にだけ使い、ポインタの先の空間には使わない。
	SpaceRegister Space = "register"
	// SpaceStack は、観測した goroutine のスタック。
	SpaceStack Space = "stack"
	// SpaceHeap は、ヒープ。
	SpaceHeap Space = "heap"
	// SpaceData は、初期値のあるグローバル変数（.data、.noptrdata）。
	SpaceData Space = "data"
	// SpaceBSS は、初期値のないグローバル変数（.bss、.noptrbss）。
	SpaceBSS Space = "bss"
	// SpaceRodata は、読み出し専用のデータ（文字列の定数など）。
	SpaceRodata Space = "rodata"
	// SpaceText は、コード。
	SpaceText Space = "text"
	// SpaceOther は、そのほか（mmap で取ったメモリ、C のメモリなど）。
	SpaceOther Space = "other"
)

// Spaces は、SpaceUnknown を除いた空間を、一覧に出す順に並べたもの。
func Spaces() []Space {
	return []Space{SpaceRegister, SpaceStack, SpaceHeap, SpaceData, SpaceBSS, SpaceRodata, SpaceText, SpaceOther}
}

// Known は、s が SpaceUnknown か Spaces のどれかなら true。
func (s Space) Known() bool {
	if s == SpaceUnknown {
		return true
	}
	for _, k := range Spaces() {
		if s == k {
			return true
		}
	}
	return false
}

// CheckSpaces は、v とその中の値が空間の決まりを守っているかを確かめ、守っていない最初の値を返す。決まりは次のとおり。
//   - Space と PointsTo は Known な空間。
//   - PointsTo は SpaceRegister にならない（レジスタを指す値はない）。
//   - Space が SpaceRegister なら Address は 0（レジスタにアドレスはない）。
//   - 読めなかった値（Unreadable が空でない）は、ポインタの先を読めていないので PointsTo が SpaceUnknown。
func (v Value) CheckSpaces() error {
	switch {
	case !v.Space.Known():
		return fmt.Errorf("value %q: unknown space %q: %w", v.Name, v.Space, ErrInvalidArgument)
	case !v.PointsTo.Known():
		return fmt.Errorf("value %q: unknown space %q to point to: %w", v.Name, v.PointsTo, ErrInvalidArgument)
	case v.PointsTo == SpaceRegister:
		return fmt.Errorf("value %q points to a register: %w", v.Name, ErrInvalidArgument)
	case v.Space == SpaceRegister && v.Address != 0:
		return fmt.Errorf("value %q is in a register but has address %#x: %w", v.Name, v.Address, ErrInvalidArgument)
	case v.Unreadable != "" && v.PointsTo != SpaceUnknown:
		return fmt.Errorf("value %q is unreadable but points to %q: %w", v.Name, v.PointsTo, ErrInvalidArgument)
	}
	for _, c := range v.Children {
		if err := c.CheckSpaces(); err != nil {
			return fmt.Errorf("in %q: %w", v.Name, err)
		}
	}
	return nil
}

// CheckSpaces は、フレームの引数とローカル変数のすべてに Value.CheckSpaces を当てる。
func (f FrameValues) CheckSpaces() error {
	for _, vs := range [][]Value{f.Args, f.Locals} {
		for _, v := range vs {
			if err := v.CheckSpaces(); err != nil {
				return err
			}
		}
	}
	return nil
}
