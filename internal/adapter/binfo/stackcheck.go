package binfo

import (
	"encoding/binary"

	"golang.org/x/arch/x86/x86asm"
)

// function は、関数1つの機械語。code はアドレス entry から始まる。
type function struct {
	arch  Arch
	entry uint64
	code  []byte
}

// flow は、命令が次にどこへ進むかの種類。
type flow int

const (
	flowNext      flow = iota // 次の命令へ進む（ほかの種類に当たらない命令）
	flowIfBelowEq             // 符号なしで以下なら target へ飛ぶ（amd64 の JBE、arm64 の B.LS）
	flowIfOther               // ほかの条件で飛ぶ
	flowJump                  // target へ必ず飛ぶ
	flowCall                  // target を呼ぶ
	flowUnknown               // 行き先が命令だけでは決まらない（戻り、レジスタで飛ぶ命令、読めない命令）
)

// insn は、命令1つの進み方。target は、flow が飛び先を持つときだけ意味を持つ。
type insn struct {
	flow   flow
	target uint64
	next   uint64 // 次の命令のアドレス
}

const (
	// stackCheckWindow は、スタックの確かめを探す命令の数。確かめは関数の最初の数命令にある。いちばん長いのは、Go 1.16
	// までの arm64 でフレームが 64KiB を超える関数の10命令で（stackcheck_internal_test.go）、余裕を足す。
	stackCheckWindow = 16
	// morestackWindow は、確かめの飛び先から runtime.morestack を呼ぶまでにたどる命令の数。レジスタで渡した引数を
	// スタックに退避する命令が、引数のレジスタの数（arm64 で整数16、浮動小数点16）まで並ぶ。
	morestackWindow = 64
)

// stackCheckEnd は、関数 fn の入口のスタックの確かめの、条件分岐の次の命令のアドレスを返す。確かめがなければ fn.entry を
// 返す。isMorestack は、アドレスが runtime.morestack の仲間かを答える。
//
// 確かめの分岐は amd64 の JBE（JLS）と arm64 の B.LS で、runtime.morestack を呼ぶところへ飛ぶ。ふつうの比較も同じ命令に
// なるので、飛び先で runtime.morestack を呼ぶことまで見る（#945）。フレームがとても大きい関数（abi.StackBig を超えるもの）
// では、コンパイラがこの分岐の前に、別の条件の分岐を入れる。飛び先は同じでも、本当の確かめはまだ済んでいないので読み飛ばす。
//   - いまの Go は、比べる値を作るときの桁あふれを確かめる（amd64 の JCS＝JB、arm64 の BLO＝BCC。go1.27.4 の
//     src/cmd/internal/obj/x86/obj6.go:1052 の AJCS と :1070 の AJLS、src/cmd/internal/obj/arm64/obj7.go:223 の ABLO と
//     :235 の ABLS）。
//   - Go 1.16 までは、割り込みの要求（StackPreempt）と等しいかを確かめる（JEQ、BEQ）。
func stackCheckEnd(fn function, isMorestack func(pc uint64) bool) uint64 {
	pc := fn.entry
	for range stackCheckWindow {
		in := fn.insnAt(pc)
		if in.flow == flowUnknown {
			break
		}
		if in.flow == flowIfBelowEq {
			if callee, ok := fn.firstCall(in.target); ok && isMorestack(callee) {
				return in.next
			}
		}
		pc = in.next
	}
	return fn.entry
}

// firstCall は、アドレス pc から進んで最初に呼ぶ関数のアドレスを返す。必ず飛ぶ命令はたどる（arm64 は、条件分岐が届く 1MiB より
// 飛び先が遠いと、近くに置いた B に飛んでから向かう）。条件で分かれるか、関数の外に出るか、呼ばずに終われば false を返す。
func (fn function) firstCall(pc uint64) (uint64, bool) {
	for range morestackWindow {
		switch in := fn.insnAt(pc); in.flow {
		case flowNext:
			pc = in.next
		case flowJump:
			pc = in.target
		case flowCall:
			return in.target, true
		default:
			return 0, false
		}
	}
	return 0, false
}

// insnAt は、アドレス pc の命令の進み方を返す。pc が関数の外か、命令を読めなければ flowUnknown。
func (fn function) insnAt(pc uint64) insn {
	if pc < fn.entry || pc-fn.entry >= uint64(len(fn.code)) {
		return insn{flow: flowUnknown}
	}
	code := fn.code[pc-fn.entry:]
	if fn.arch == ARM64 {
		return arm64Insn(pc, code)
	}
	return amd64Insn(pc, code)
}

// amd64Insn は、アドレス pc にある amd64 の機械語 code の、最初の命令の進み方を返す。
func amd64Insn(pc uint64, code []byte) insn {
	inst, err := x86asm.Decode(code, 64)
	if err != nil {
		return insn{flow: flowUnknown}
	}
	next := pc + uint64(inst.Len)
	rel, ok := inst.Args[0].(x86asm.Rel)
	if !ok {
		switch inst.Op {
		case x86asm.RET, x86asm.JMP, x86asm.CALL:
			return insn{flow: flowUnknown, next: next}
		}
		return insn{flow: flowNext, next: next}
	}
	in := insn{flow: flowIfOther, target: next + uint64(int64(rel)), next: next}
	switch inst.Op {
	case x86asm.JBE:
		in.flow = flowIfBelowEq
	case x86asm.JMP:
		in.flow = flowJump
	case x86asm.CALL:
		in.flow = flowCall
	}
	return in
}

// arm64CondLS は arm64 の B.cond の条件 LS（符号なしで以下）の番号。
const arm64CondLS = 0x9

// arm64Insn は、アドレス pc にある arm64 の機械語 code の、最初の命令の進み方を返す。命令の形は Arm Architecture Reference
// Manual の「Branches, Exception Generating and System instructions」にある。
func arm64Insn(pc uint64, code []byte) insn {
	if len(code) < 4 {
		return insn{flow: flowUnknown}
	}
	w := binary.LittleEndian.Uint32(code)
	// rel は、下から lsb ビット目に始まる bits ビットの符号付きの即値（命令の数）が指すアドレス。
	rel := func(lsb, bits int) uint64 {
		return pc + uint64(int64(int32(w<<(32-lsb-bits))>>(32-bits))*4)
	}
	in := insn{flow: flowNext, next: pc + 4}
	switch {
	case w&0xff000010 == 0x54000000: // B.cond
		in.flow, in.target = flowIfOther, rel(5, 19)
		if w&0xf == arm64CondLS {
			in.flow = flowIfBelowEq
		}
	case w&0x7e000000 == 0x34000000: // CBZ、CBNZ
		in.flow, in.target = flowIfOther, rel(5, 19)
	case w&0x7e000000 == 0x36000000: // TBZ、TBNZ
		in.flow, in.target = flowIfOther, rel(5, 14)
	case w&0xfc000000 == 0x14000000: // B
		in.flow, in.target = flowJump, rel(0, 26)
	case w&0xfc000000 == 0x94000000: // BL
		in.flow, in.target = flowCall, rel(0, 26)
	case w&0xfe000000 == 0xd6000000: // BR、BLR、RET
		in.flow = flowUnknown
	}
	return in
}
