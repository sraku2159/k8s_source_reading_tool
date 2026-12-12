package main

import (
	"debug/elf"
	"debug/gosym"
	"fmt"
	"sort"
)

// symtab は、番地を Go の関数名とファイルの行に直す。バイナリの .gopclntab を使う。
type symtab struct{ t *gosym.Table }

func openSymtab(bin string) (*symtab, error) {
	f, err := elf.Open(bin)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	pcln, err := f.Section(".gopclntab").Data()
	if err != nil {
		return nil, err
	}
	text := f.Section(".text").Addr
	t, err := gosym.NewTable(nil, gosym.NewLineTable(pcln, text))
	if err != nil {
		return nil, err
	}
	return &symtab{t: t}, nil
}

func (s *symtab) lookup(pc uint64) string {
	// 戻り番地は呼び出しの次の命令を指すので、1つ前で引く
	return s.lookupPC(pc - 1)
}

func (s *symtab) lookupPC(pc uint64) string {
	file, line, fn := s.t.PCToLine(pc)
	if fn == nil {
		return fmt.Sprintf("0x%x", pc)
	}
	return fmt.Sprintf("%s %s:%d", fn.Name, file, line)
}

func depthSummary(d []int) map[string]int {
	if len(d) == 0 {
		return nil
	}
	sort.Ints(d)
	return map[string]int{"min": d[0], "p50": d[len(d)/2], "max": d[len(d)-1]}
}
