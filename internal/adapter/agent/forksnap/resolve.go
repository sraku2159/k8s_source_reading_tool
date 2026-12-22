package forksnap

import (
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

func openSymbols(binaries binfo.Opener, path string) (*symbols, error) {
	bin, err := binaries.Open(path)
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
