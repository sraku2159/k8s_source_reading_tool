package binfo

import (
	"debug/dwarf"
	"debug/elf"
	"fmt"
	"math/bits"
	"sort"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Section は、プログラムを読み込んだときにメモリに置かれる ELF のセクションの範囲 [Lo, Hi)（バイナリのアドレス）と、その空間。
type Section struct {
	Lo, Hi uint64
	Space  domain.Space
}

// sectionSpaces は、Go のリンカーが作るセクションの名前から空間。ここにないセクション（.note.go.buildid など）は空間を決めない。
var sectionSpaces = map[string]domain.Space{
	".text":   domain.SpaceText,
	".rodata": domain.SpaceRodata, ".typelink": domain.SpaceRodata, ".itablink": domain.SpaceRodata,
	".gosymtab": domain.SpaceRodata, ".gopclntab": domain.SpaceRodata,
	".go.buildinfo": domain.SpaceData, ".go.fipsinfo": domain.SpaceData, ".noptrdata": domain.SpaceData, ".data": domain.SpaceData,
	".bss": domain.SpaceBSS, ".noptrbss": domain.SpaceBSS,
}

// Sections は、空間の分かるセクションをアドレスの順に返す。
func (b *Binary) Sections() []Section {
	var out []Section
	for _, s := range b.f.Sections {
		sp, ok := sectionSpaces[s.Name]
		if !ok || s.Addr == 0 || s.Flags&elf.SHF_ALLOC == 0 {
			continue
		}
		out = append(out, Section{Lo: s.Addr, Hi: s.Addr + s.Size, Space: sp})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Lo < out[j].Lo })
	return out
}

// HeapArenas は、ヒープのアリーナの表（runtime.mheap_.arenas）の引き方。
// アドレス a のアリーナの番号は (a - Base) >> Shift で、表の L2 の要素 L2[番号] が 0 でなければアリーナがある。
type HeapArenas struct {
	// L1 は mheap_.arenas[0] のアドレス（バイナリのアドレス）。そこに L2 の表を指すポインタがある。
	L1 uint64
	// Base は arenaBaseOffset。
	Base uint64
	// Shift は log2(heapArenaBytes)。
	Shift uint
	// L2Entries は L2 の表の要素の数（1 << arenaL2Bits）。
	L2Entries uint64
}

// heapAddrBits は、Go が使うアドレスのビット数（Go 1.27.4 の src/runtime/malloc.go:213。linux の amd64 と arm64 は 48）。
// Shift は heapAddrBits から arenaL2Bits を引いて決める（同じファイルの 288 行目、arenaL1Bits は linux で 0）。
const heapAddrBits = 48

// HeapArenas は、このバイナリの mheap_.arenas の引き方を返す。表の形は DWARF から、arenaBaseOffset は
// アーキテクチャから決める（Go 1.27.4 の src/runtime/malloc.go:314 の arenaBaseOffset。amd64 は 0xffff800000000000、
// それ以外の linux は 0）。L1 の表の要素が1つでない（arenaL1Bits が 0 でない）ときは ErrNotFound を包んで返す。
func (b *Binary) HeapArenas() (HeapArenas, error) {
	mheap, err := b.Type("runtime.mheap")
	if err != nil {
		return HeapArenas{}, err
	}
	f, err := FieldOf(mheap, "arenas")
	if err != nil {
		return HeapArenas{}, err
	}
	l1, ok := Underlying(f.Type).(*dwarf.ArrayType)
	if !ok || l1.Count != 1 {
		return HeapArenas{}, fmt.Errorf("binfo: runtime.mheap.arenas is %s, not a 1-entry array: %w", f.Type, ErrNotFound)
	}
	ptr, ok := Underlying(l1.Type).(*dwarf.PtrType)
	if !ok {
		return HeapArenas{}, fmt.Errorf("binfo: runtime.mheap.arenas[0] is %s, not a pointer: %w", l1.Type, ErrNotFound)
	}
	l2, ok := Underlying(ptr.Type).(*dwarf.ArrayType)
	if !ok || l2.Count <= 0 || bits.OnesCount64(uint64(l2.Count)) != 1 {
		return HeapArenas{}, fmt.Errorf("binfo: the L2 table of runtime.mheap.arenas is %s: %w", ptr.Type, ErrNotFound)
	}
	sym, err := b.symbol("runtime.mheap_")
	if err != nil {
		return HeapArenas{}, err
	}
	l2Bits := uint(bits.TrailingZeros64(uint64(l2.Count)))
	out := HeapArenas{L1: sym + uint64(f.Offset), Shift: heapAddrBits - l2Bits, L2Entries: uint64(l2.Count)}
	if b.Arch == AMD64 {
		out.Base = 0xffff800000000000
	}
	return out, nil
}

func (b *Binary) symbol(name string) (uint64, error) {
	syms, err := b.f.Symbols()
	if err != nil {
		return 0, fmt.Errorf("binfo: read the symbols: %w", err)
	}
	for _, s := range syms {
		if s.Name == name {
			return s.Value, nil
		}
	}
	return 0, fmt.Errorf("binfo: symbol %s: %w", name, ErrNotFound)
}
