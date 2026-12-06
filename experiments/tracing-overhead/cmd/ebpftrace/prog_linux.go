//go:build linux

package main

import (
	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/asm"

	"kaidoku-dev/experiments/tracing-overhead/internal/ebpfrec"
)

// arm64 の struct pt_regs の先頭は user_pt_regs（regs[31]、sp、pc、pstate）。
// uprobe の BPF のプログラムの ctx はこの struct pt_regs を指す。
const (
	regSize = 8
	// regG は Go の arm64 の ABIInternal で現在の goroutine（g）を入れるレジスタ R28。
	regG = 28
	// regLR はリンクレジスタ R30。
	regLR = 30
	// bpfFUserStack は bpf_get_stack の BPF_F_USER_STACK。
	bpfFUserStack = 1 << 8
)

// buildProgram は、uprobe に付ける BPF のプログラムを作る。
//
//   - どのモードでも、追跡の位置の番号（attach cookie）ごとに、命中回数を counts に足す。
//   - Args と Deep では、ebpfrec のオフセットに従って記録を events（ring buffer）に書く。
//     ring buffer に空きがないときは lost に足す。
func buildProgram(mode ebpfrec.Mode, counts, lost, events *ebpf.Map, goidOffset uint64) asm.Instructions {
	insns := asm.Instructions{
		// r6 = ctx、r7 = cookie。r6〜r9 はヘルパーの呼び出しで壊れない。
		asm.Mov.Reg(asm.R6, asm.R1),
		asm.FnGetAttachCookie.Call(),
		asm.Mov.Reg(asm.R7, asm.R0),
		// counts[cookie] += 1
		asm.StoreMem(asm.RFP, -4, asm.R7, asm.Word),
		asm.LoadMapPtr(asm.R1, counts.FD()),
		asm.Mov.Reg(asm.R2, asm.RFP),
		asm.Add.Imm(asm.R2, -4),
		asm.FnMapLookupElem.Call(),
		asm.JEq.Imm(asm.R0, 0, "counted"),
		asm.Mov.Imm(asm.R1, 1),
		asm.StoreXAdd(asm.R0, asm.R1, asm.DWord),
		asm.Mov.Imm(asm.R0, 0).WithSymbol("counted"),
	}
	if mode == ebpfrec.Count {
		return append(insns, asm.Return())
	}

	size := ebpfrec.Size(mode)
	insns = append(insns,
		// r8 = bpf_ringbuf_reserve(events, size, 0)
		asm.LoadMapPtr(asm.R1, events.FD()),
		asm.Mov.Imm(asm.R2, int32(size)),
		asm.Mov.Imm(asm.R3, 0),
		asm.FnRingbufReserve.Call(),
		asm.JEq.Imm(asm.R0, 0, "lost"),
		asm.Mov.Reg(asm.R8, asm.R0),
		asm.FnKtimeGetNs.Call(),
		asm.StoreMem(asm.R8, ebpfrec.OffTime, asm.R0, asm.DWord),
		asm.StoreMem(asm.R8, ebpfrec.OffCookie, asm.R7, asm.DWord),
		asm.FnGetCurrentPidTgid.Call(),
		asm.StoreMem(asm.R8, ebpfrec.OffPidTgid, asm.R0, asm.DWord),
		// goid: bpf_probe_read_user(&rec.goid, 8, g + goidOffset)
		asm.Mov.Reg(asm.R1, asm.R8),
		asm.Add.Imm(asm.R1, ebpfrec.OffGoid),
		asm.Mov.Imm(asm.R2, 8),
		asm.LoadMem(asm.R3, asm.R6, regG*regSize, asm.DWord),
		asm.Add.Imm(asm.R3, int32(goidOffset)),
		asm.FnProbeReadUser.Call(),
	)
	// 引数のレジスタ R0〜R7 とリンクレジスタ R30 をそのまま写す。
	for i := 0; i < ebpfrec.NumRegs; i++ {
		insns = append(insns,
			asm.LoadMem(asm.R1, asm.R6, int16(i*regSize), asm.DWord),
			asm.StoreMem(asm.R8, int16(ebpfrec.OffRegs+i*regSize), asm.R1, asm.DWord),
		)
	}
	insns = append(insns,
		asm.LoadMem(asm.R1, asm.R6, regLR*regSize, asm.DWord),
		asm.StoreMem(asm.R8, ebpfrec.OffLR, asm.R1, asm.DWord),
	)
	if mode == ebpfrec.Deep {
		// R0〜R3 が指す先を PtrBytes バイトずつ読む。ポインタでない値のときは読み込みが失敗し、
		// bpf_probe_read_user が書き込み先を0で埋める。
		for i := 0; i < ebpfrec.NumPtrs; i++ {
			insns = append(insns,
				asm.Mov.Reg(asm.R1, asm.R8),
				asm.Add.Imm(asm.R1, int32(ebpfrec.OffPtrs+i*ebpfrec.PtrBytes)),
				asm.Mov.Imm(asm.R2, ebpfrec.PtrBytes),
				asm.LoadMem(asm.R3, asm.R6, int16(i*regSize), asm.DWord),
				asm.FnProbeReadUser.Call(),
			)
		}
		// ユーザー空間のスタック。カーネルがフレームポインタ（R29）の {fp, lr} の組をたどる。
		insns = append(insns,
			asm.Mov.Reg(asm.R1, asm.R6),
			asm.Mov.Reg(asm.R2, asm.R8),
			asm.Add.Imm(asm.R2, ebpfrec.OffStack),
			asm.Mov.Imm(asm.R3, ebpfrec.StackDepth*8),
			asm.Mov.Imm(asm.R4, bpfFUserStack),
			asm.FnGetStack.Call(),
			asm.StoreMem(asm.R8, ebpfrec.OffStackN, asm.R0, asm.DWord),
		)
	}
	insns = append(insns,
		asm.Mov.Reg(asm.R1, asm.R8),
		asm.Mov.Imm(asm.R2, 0),
		asm.FnRingbufSubmit.Call(),
		asm.Mov.Imm(asm.R0, 0),
		asm.Return(),
		// lost[0] += 1
		asm.StoreImm(asm.RFP, -8, 0, asm.Word).WithSymbol("lost"),
		asm.LoadMapPtr(asm.R1, lost.FD()),
		asm.Mov.Reg(asm.R2, asm.RFP),
		asm.Add.Imm(asm.R2, -8),
		asm.FnMapLookupElem.Call(),
		asm.JEq.Imm(asm.R0, 0, "end"),
		asm.Mov.Imm(asm.R1, 1),
		asm.StoreXAdd(asm.R0, asm.R1, asm.DWord),
		asm.Mov.Imm(asm.R0, 0).WithSymbol("end"),
		asm.Return(),
	)
	return insns
}
