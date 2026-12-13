package forksnap

import (
	"bufio"
	"debug/elf"
	"fmt"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
)

// symbols は、バイナリから引いた、スナップショットを取るのに要る番地（リンクしたときの番地）。
type symbols struct {
	bin *binfo.Binary
	// syscall は syscall 命令の番地。
	syscall uint64
	// goid は runtime.g の goid の位置。分からなければ -1。
	goid int64
}

func openSymbols(path string) (*symbols, error) {
	bin, err := binfo.Open(path)
	if err != nil {
		return nil, err
	}
	sc, err := bin.SyscallInsn()
	if err != nil {
		bin.Close()
		return nil, err
	}
	s := &symbols{bin: bin, syscall: sc, goid: -1}
	if f, err := bin.GoroutineField("goid"); err == nil {
		s.goid = f.Offset
	}
	return s, nil
}

func (s *symbols) close() error { return s.bin.Close() }

// entries は、関数の名前から、int3 を置く番地（リンクしたときの番地）を引く。型引数のある関数は本体が
// 形ごとに分かれるので、すべての本体に置く。置くのは入口のスタックの確かめの次の命令（ふつうはフレームを作る命令）。
// 確かめより後なのは、スタックを伸ばした呼び出しで2回当たらないため。確かめの直後（eBPF の入口の uprobe の番地）を
// 避けるのは、同じ番地ではカーネルの uprobe が先に受け取るため（実験 0017）。そこでは引数はまだ入口と同じ
// レジスタにある。埋め込まれた箇所には置かない（本体がなければ誤り）。
func (s *symbols) entries(functions []string) (map[uint64]string, error) {
	out := map[uint64]string{}
	for _, name := range functions {
		fs, err := s.bin.Funcs(name)
		if err != nil {
			return nil, err
		}
		for _, f := range fs {
			after, err := s.bin.EntryAfterStackCheck(f)
			if err != nil {
				return nil, err
			}
			addr, err := s.bin.InsnAfter(f, after)
			if err != nil {
				return nil, err
			}
			if _, dup := out[addr]; !dup {
				out[addr] = name
			}
		}
	}
	return out, nil
}

// loadBias は、リンクしたときの番地に足すと実行中の番地になる値を返す。PIE でないバイナリ（Go のデフォルト）は 0。
// PIE では、/proc/<pid>/maps の、実行ファイル exe の位置 0 から始まるマッピングの先頭から、位置 0 を載せる PT_LOAD の
// 番地を引く。
func loadBias(f *elf.File, maps, exe string) (uint64, error) {
	if f.Type != elf.ET_DYN {
		return 0, nil
	}
	var vaddr uint64
	found := false
	for _, p := range f.Progs {
		if p.Type == elf.PT_LOAD && p.Off == 0 {
			vaddr, found = p.Vaddr, true
			break
		}
	}
	if !found {
		return 0, fmt.Errorf("forksnap: no PT_LOAD at offset 0")
	}
	sc := bufio.NewScanner(strings.NewReader(maps))
	for sc.Scan() {
		// 例: 55d0c0a00000-55d0c0a20000 r--p 00000000 08:01 123 /usr/bin/x
		fields := strings.Fields(sc.Text())
		if len(fields) < 6 || fields[5] != exe || fields[2] != "00000000" {
			continue
		}
		start, err := strconv.ParseUint(strings.SplitN(fields[0], "-", 2)[0], 16, 64)
		if err != nil {
			return 0, fmt.Errorf("forksnap: maps: %w", err)
		}
		return start - vaddr&^0xfff, nil
	}
	return 0, fmt.Errorf("forksnap: %s is not mapped", exe)
}
