package binfo

import "sync"

// descriptorBit は、型の記述子の先頭から offset バイト目の中のビット。
type descriptorBit struct {
	offset int64
	mask   byte
}

// directBits は、読み方の定義のうち、バイナリの DWARF にある項目のビット（Definitions.marks）。
func (b *Binary) directBits() []descriptorBit {
	var out []descriptorBit
	for _, m := range b.defs.marks {
		t, err := b.Type(m.typ)
		if err != nil {
			continue
		}
		if f, err := FieldOf(t, m.field); err == nil {
			out = append(out, descriptorBit{offset: f.Offset, mask: 1 << m.bit})
		}
	}
	return out
}

// directCache は、型の記述子のアドレスから、DirectInterface の応答を覚える。ゼロ値で使える。
type directCache struct {
	mu    sync.Mutex
	known map[uint64]bool
}

func (c *directCache) get(addr uint64) (direct, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	direct, ok = c.known[addr]
	return direct, ok
}

func (c *directCache) put(addr uint64, direct bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.known == nil {
		c.known = map[uint64]bool{}
	}
	c.known[addr] = direct
}

// DirectInterface は、型の記述子（runtime._type）のアドレス addr の型が、interface の data に値を直接置く型かを返す。
// どの型をそう置くかはコンパイラが決め、Go のバージョンで違うので、バイナリの中の記述子から読む。記述子を読めないか、どのビットを
// 見るか分からなければ ok が false。並行に呼んでよい。
func (b *Binary) DirectInterface(addr uint64) (direct, ok bool) {
	if len(b.directMarks) == 0 {
		return false, false
	}
	if direct, ok := b.direct.get(addr); ok {
		return direct, true
	}
	i := sectionOf(b.f, addr)
	if i < 0 {
		return false, false
	}
	s := b.f.Sections[i]
	for _, m := range b.directMarks {
		var v [1]byte
		if _, err := s.ReadAt(v[:], int64(addr-s.Addr)+m.offset); err != nil {
			return false, false
		}
		direct = direct || v[0]&m.mask != 0
	}
	b.direct.put(addr, direct)
	return direct, true
}
