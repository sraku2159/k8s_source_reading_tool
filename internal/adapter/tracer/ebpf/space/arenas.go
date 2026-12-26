package space

import (
	"encoding/binary"
	"io"
	"sync"
)

// HeapArenas は、ヒープのアリーナの表の引き方（binfo.HeapArenas と同じ形。L1 は実行時のアドレス）。
type HeapArenas struct {
	L1        uint64
	Base      uint64
	Shift     uint
	L2Entries uint64
}

// MemArenas は、対象のプロセスのメモリ（/proc/<pid>/mem を開いたもの）から表を読んで Arenas を満たす。
// Go はアリーナを一度取ったら手放さない（Go 1.27.4 の src/runtime/malloc.go:913 で表に書く1か所だけで、
// 消す処理はない）ので、アリーナがあった番号は覚えて2回目から読まない。まだない番号は、あとで取られることが
// あるので覚えない。並行に呼んでよい。
type MemArenas struct {
	mem io.ReaderAt
	h   HeapArenas

	mu    sync.Mutex
	l2    uint64 // L2 の表のアドレス。0 ならまだ読んでいない（表はヒープを最初に取るときに作られる）
	known map[uint64]bool
}

// NewMemArenas は、mem から h の表を読む MemArenas を作る。
func NewMemArenas(mem io.ReaderAt, h HeapArenas) *MemArenas {
	return &MemArenas{mem: mem, h: h, known: map[uint64]bool{}}
}

// Contains は Arenas を満たす。
func (m *MemArenas) Contains(a uint64) (in, ok bool) {
	idx := (a - m.h.Base) >> m.h.Shift
	if idx >= m.h.L2Entries {
		return false, true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.known[idx] {
		return true, true
	}
	if m.l2 == 0 {
		l2, err := m.word(m.h.L1)
		if err != nil {
			return false, false
		}
		if l2 == 0 {
			return false, true
		}
		m.l2 = l2
	}
	ha, err := m.word(m.l2 + idx*8)
	if err != nil {
		return false, false
	}
	if ha == 0 {
		return false, true
	}
	m.known[idx] = true
	return true, true
}

func (m *MemArenas) word(a uint64) (uint64, error) {
	var b [8]byte
	if _, err := m.mem.ReadAt(b[:], int64(a)); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b[:]), nil
}
