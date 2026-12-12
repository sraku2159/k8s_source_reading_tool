package main

// -regs のとき: 当たるたびに、最初の引数のレジスタ、その指す先の item.Gen、番地、戻り先、
// フレームポインタでたどった戻り先（8段まで）を記録する。arm64 と amd64 の違いは pt_regs の位置と、
// 入口での戻り先の置き場所（amd64 は [SP]、arm64 は LR のレジスタ）だけ。たどり方はどちらも
// 「次の戻り先 = [fp+8]、次の fp = [fp]」（Go のフレームレコード）で、Mac で確かめる（#122）。

import (
	"debug/elf"
	"fmt"
	"runtime"
	"sort"
	"strings"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/asm"
)

const chainMax = 8

// 値の並び（8バイトずつ）: arg0, gen, pc, ret0, fp, chain[chainMax]
const regsWords = 5 + chainMax

type ptOff struct{ arg0, pc, sp, fp, lr int16 }

func regsOffsets() (ptOff, error) {
	switch runtime.GOARCH {
	case "amd64": // struct pt_regs: rbp 32, rax 80, rip 128, rsp 152
		return ptOff{arg0: 80, pc: 128, sp: 152, fp: 32, lr: -1}, nil
	case "arm64": // struct user_pt_regs: regs[0] 0, regs[29] 232, regs[30] 240, sp 248, pc 256
		return ptOff{arg0: 0, pc: 256, sp: 248, fp: 232, lr: 240}, nil
	}
	return ptOff{}, fmt.Errorf("-regs は amd64 と arm64 だけ: %s", runtime.GOARCH)
}

// regsInsns は、R9 に ctx が入っている前提で、rm の 0 番に記録する命令を返す。最後は "out" に飛ぶか落ちる。
func regsInsns(rm *ebpf.Map, o ptOff, genOff int32) asm.Instructions {
	read := func(dstOff int32, srcReg asm.Register, srcOff int32) asm.Instructions {
		// bpf_probe_read_user(R7+dstOff, 8, srcReg+srcOff)
		return asm.Instructions{
			asm.Mov.Reg(asm.R1, asm.R7), asm.Add.Imm(asm.R1, dstOff),
			asm.Mov.Imm(asm.R2, 8),
			asm.Mov.Reg(asm.R3, srcReg), asm.Add.Imm(asm.R3, srcOff),
			asm.FnProbeReadUser.Call(),
		}
	}
	in := asm.Instructions{
		asm.StoreImm(asm.RFP, -4, 0, asm.Word),
		asm.LoadMapPtr(asm.R1, rm.FD()),
		asm.Mov.Reg(asm.R2, asm.RFP), asm.Add.Imm(asm.R2, -4),
		asm.FnMapLookupElem.Call(),
		asm.JEq.Imm(asm.R0, 0, "out"),
		asm.Mov.Reg(asm.R7, asm.R0),
		asm.LoadMem(asm.R6, asm.R9, o.arg0, asm.DWord),
		asm.StoreMem(asm.R7, 0, asm.R6, asm.DWord),
	}
	in = append(in, read(8, asm.R6, genOff)...)
	in = append(in,
		asm.LoadMem(asm.R1, asm.R9, o.pc, asm.DWord),
		asm.StoreMem(asm.R7, 16, asm.R1, asm.DWord),
	)
	if o.lr >= 0 {
		in = append(in, asm.LoadMem(asm.R1, asm.R9, o.lr, asm.DWord), asm.StoreMem(asm.R7, 24, asm.R1, asm.DWord))
	} else {
		in = append(in, asm.LoadMem(asm.R6, asm.R9, o.sp, asm.DWord))
		in = append(in, read(24, asm.R6, 0)...)
	}
	in = append(in,
		asm.LoadMem(asm.R8, asm.R9, o.fp, asm.DWord),
		asm.StoreMem(asm.R7, 32, asm.R8, asm.DWord),
	)
	for i := 0; i < chainMax; i++ {
		in = append(in, asm.JEq.Imm(asm.R8, 0, "out"))
		in = append(in, read(int32(40+8*i), asm.R8, 8)...)
		// 次の fp = [fp]（スタックの一時の場所に読んでから R8 へ）
		in = append(in,
			asm.Mov.Reg(asm.R1, asm.RFP), asm.Add.Imm(asm.R1, -16),
			asm.Mov.Imm(asm.R2, 8),
			asm.Mov.Reg(asm.R3, asm.R8),
			asm.FnProbeReadUser.Call(),
			asm.JNE.Imm(asm.R0, 0, "out"),
			asm.LoadMem(asm.R8, asm.RFP, -16, asm.DWord),
		)
	}
	return in
}

type regsOut struct {
	Arg0      string   `json:"arg0"`
	Gen       uint64   `json:"arg0_gen"`
	PC        string   `json:"pc"`
	Frames    []string `json:"frames"` // 番地を関数名に直したもの（pc、ret0、chain の順）
	FPChainOK bool     `json:"fp_chain_reaches_goexit"`
}

func readRegs(rm *ebpf.Map, bin string) (*regsOut, error) {
	v := make([]uint64, regsWords)
	if err := rm.Lookup(uint32(0), &v); err != nil {
		return nil, err
	}
	syms, err := funcSyms(bin)
	if err != nil {
		return nil, err
	}
	r := &regsOut{Arg0: fmt.Sprintf("0x%x", v[0]), Gen: v[1], PC: fmt.Sprintf("0x%x", v[2])}
	addrs := append([]uint64{v[2], v[3]}, v[5:]...)
	for _, a := range addrs {
		if a == 0 {
			break
		}
		name := syms.at(a)
		r.Frames = append(r.Frames, name)
		if strings.HasPrefix(name, "runtime.goexit") {
			r.FPChainOK = true
			break
		}
	}
	return r, nil
}

type symtab struct {
	lo   []uint64
	hi   []uint64
	name []string
}

func funcSyms(bin string) (*symtab, error) {
	f, err := elf.Open(bin)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ss, err := f.Symbols()
	if err != nil {
		return nil, err
	}
	type s struct {
		lo, hi uint64
		n      string
	}
	var all []s
	for _, x := range ss {
		if elf.ST_TYPE(x.Info) == elf.STT_FUNC && x.Size > 0 {
			all = append(all, s{x.Value, x.Value + x.Size, x.Name})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].lo < all[j].lo })
	t := &symtab{}
	for _, x := range all {
		t.lo, t.hi, t.name = append(t.lo, x.lo), append(t.hi, x.hi), append(t.name, x.n)
	}
	return t, nil
}

func (t *symtab) at(a uint64) string {
	i := sort.Search(len(t.lo), func(i int) bool { return t.lo[i] > a }) - 1
	if i >= 0 && a < t.hi[i] {
		return t.name[i]
	}
	return fmt.Sprintf("?0x%x", a)
}
