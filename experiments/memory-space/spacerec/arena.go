package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

// arenaReader は、対象のプロセスの mheap_.arenas[0] の表を /proc/<pid>/mem から読み、番地がヒープのアリーナの中かを返す。
// Go はアリーナを一度取ったら手放さない（src/runtime/mheap.go の sysAlloc で取り、返す処理はない）ので、
// アリーナの番号ごとの答えを覚えておいてよい。まだアリーナでない番号は、あとでアリーナになることがあるので覚えない。
type arenaReader struct {
	mem   *os.File
	cfg   cfgT
	l2    uint64
	known map[uint64]bool
	reads int
}

func openArenas(pid int, cfg cfgT) (*arenaReader, error) {
	if pid == 0 {
		return nil, errors.New("hybrid には -pid が要る")
	}
	mem, err := os.Open(fmt.Sprintf("/proc/%d/mem", pid))
	if err != nil {
		return nil, err
	}
	return &arenaReader{mem: mem, cfg: cfg, known: map[uint64]bool{}}, nil
}

func (a *arenaReader) close() { a.mem.Close() }

func (a *arenaReader) word(addr uint64) (uint64, error) {
	var b [8]byte
	a.reads++
	if _, err := a.mem.ReadAt(b[:], int64(addr)); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b[:]), nil
}

func (a *arenaReader) inArena(v uint64) bool {
	idx := (v - a.cfg.ArenaBase) >> a.cfg.ArenaShift
	if idx >= a.cfg.L2Entries {
		return false
	}
	if a.known[idx] {
		return true
	}
	if a.l2 == 0 {
		l2, err := a.word(a.cfg.ArenasAddr)
		if err != nil || l2 == 0 {
			return false
		}
		a.l2 = l2
	}
	ha, err := a.word(a.l2 + idx*8)
	if err != nil || ha == 0 {
		return false
	}
	a.known[idx] = true
	return true
}
