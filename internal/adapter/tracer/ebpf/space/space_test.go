package space_test

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/space"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// fakeMem は、8 バイトの語をアドレスごとに持つメモリ。ないアドレスは 0 を返し、bad のアドレスは読めない。
type fakeMem struct {
	words map[uint64]uint64
	bad   map[uint64]bool
	reads int
}

func (m *fakeMem) ReadAt(b []byte, off int64) (int, error) {
	m.reads++
	if m.bad[uint64(off)] {
		return 0, errors.New("no such process")
	}
	binary.LittleEndian.PutUint64(b, m.words[uint64(off)])
	return len(b), nil
}

// amd64 の形: arenaBaseOffset 0xffff800000000000、64MB のアリーナ、L2 は 1<<22。
var h = space.HeapArenas{L1: 0x1000, Base: 0xffff800000000000, Shift: 26, L2Entries: 1 << 22}

const (
	l2       = 0x7f0000000000
	heapAddr = 0xc000010000
)

// arenaIndex は、テストのための、アドレスから表の番号を計算する式。MemArenas の中の式と同じ形で書かない
// （a + 1<<47 を 64MB で割る）ことで、同じエラーをテストがコピーしないようにする。
func arenaIndex(a uint64) uint64 { return (a + 1<<47) / (64 << 20) }

func memWithHeap() *fakeMem {
	return &fakeMem{words: map[uint64]uint64{
		h.L1:                        l2,
		l2 + arenaIndex(heapAddr)*8: 0xdead0000,
	}, bad: map[uint64]bool{}}
}

func TestClassifierOf(t *testing.T) {
	c := space.Classifier{
		Sections: []space.Section{
			{Range: space.Range{Lo: 0x401000, Hi: 0x500000}, Space: domain.SpaceText},
			{Range: space.Range{Lo: 0x500000, Hi: 0x600000}, Space: domain.SpaceRodata},
			{Range: space.Range{Lo: 0x700000, Hi: 0x710000}, Space: domain.SpaceData},
			{Range: space.Range{Lo: 0x710000, Hi: 0x720000}, Space: domain.SpaceBSS},
		},
		Arenas: space.NewMemArenas(memWithHeap(), h),
	}
	stack := space.Range{Lo: heapAddr + 0x100000, Hi: heapAddr + 0x108000} // スタックもアリーナの中にある
	for _, tc := range []struct {
		addr uint64
		want domain.Space
	}{
		{0, domain.SpaceUnknown},
		{0x401000, domain.SpaceText},
		{0x5fffff, domain.SpaceRodata},
		{0x700008, domain.SpaceData},
		{0x71fff8, domain.SpaceBSS},
		{stack.Lo, domain.SpaceStack},
		{stack.Hi - 8, domain.SpaceStack},
		{stack.Hi, domain.SpaceHeap}, // 範囲の終わりは含まない。同じアリーナの中なのでヒープ
		{heapAddr, domain.SpaceHeap},
		{heapAddr + 64<<20, domain.SpaceOther}, // 次のアリーナはまだない
		{0x7f1234560000, domain.SpaceOther},    // mmap のメモリ
	} {
		if got := c.Of(tc.addr, stack); got != tc.want {
			t.Errorf("Of(%#x) = %q, want %q", tc.addr, got, tc.want)
		}
	}
	if got := (space.Classifier{}).Of(heapAddr, space.Range{}); got != domain.SpaceUnknown {
		t.Errorf("without arenas: Of(heap) = %q, want unknown", got)
	}
}

func TestMemArenas(t *testing.T) {
	t.Run("RemembersArenas", func(t *testing.T) {
		m := memWithHeap()
		a := space.NewMemArenas(m, h)
		for range 3 {
			if in, ok := a.Contains(heapAddr); !in || !ok {
				t.Fatalf("Contains(heap) = %v, %v, want true, true", in, ok)
			}
		}
		if m.reads != 2 { // L1 と L2 を1回ずつ
			t.Errorf("reads = %d, want 2", m.reads)
		}
	})
	t.Run("ArenaAddedLater", func(t *testing.T) {
		m := memWithHeap()
		a := space.NewMemArenas(m, h)
		next := uint64(heapAddr + 64<<20)
		if in, _ := a.Contains(next); in {
			t.Fatal("next arena is in before it exists")
		}
		m.words[l2+arenaIndex(next)*8] = 0xbeef0000
		if in, ok := a.Contains(next); !in || !ok {
			t.Errorf("Contains(next) after it exists = %v, %v, want true, true", in, ok)
		}
	})
	t.Run("NoTableYet", func(t *testing.T) {
		m := &fakeMem{words: map[uint64]uint64{}, bad: map[uint64]bool{}}
		a := space.NewMemArenas(m, h)
		if in, ok := a.Contains(heapAddr); in || !ok {
			t.Errorf("Contains with no L2 table = %v, %v, want false, true", in, ok)
		}
		m.words[h.L1] = l2
		m.words[l2+arenaIndex(heapAddr)*8] = 1
		if in, _ := a.Contains(heapAddr); !in {
			t.Error("Contains after the table is made = false, want true")
		}
	})
	t.Run("Unreadable", func(t *testing.T) {
		m := memWithHeap()
		m.bad[h.L1] = true
		if _, ok := space.NewMemArenas(m, h).Contains(heapAddr); ok {
			t.Error("Contains with unreadable memory: ok = true, want false")
		}
	})
	t.Run("OutOfTable", func(t *testing.T) {
		if in, ok := space.NewMemArenas(memWithHeap(), h).Contains(1 << 48); in || !ok {
			t.Errorf("Contains(out of the table) = %v, %v, want false, true", in, ok)
		}
	})
}
