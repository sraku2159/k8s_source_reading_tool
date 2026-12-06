// Package ebpfrec は、案C（自作の eBPF）の BPF のプログラムが ring buffer に書く記録の形と、
// その読み方を決める。BPF のプログラム（cmd/ebpftrace）は、ここに書いたオフセットに値を書く。
package ebpfrec

import (
	"encoding/binary"
	"fmt"
)

// Mode は、命中したときに読む値の量。
type Mode string

const (
	// Count は、命中回数を数えるだけ。ring buffer に書かない。1回の命中の負荷の下限を測る。
	Count Mode = "count"
	// Args は、時刻、位置、スレッド、goroutine の ID、引数のレジスタ R0〜R7 とリンクレジスタ R30 を書く。
	Args Mode = "args"
	// Deep は、Args に加えて、R0〜R3 が指す先の先頭 PtrBytes バイトずつと、
	// フレームポインタをたどったユーザー空間のスタック（StackDepth フレームまで）を書く。
	Deep Mode = "deep"
)

// 記録のオフセット。すべてリトルエンディアンの8バイトの値。
const (
	OffTime    = 0  // bpf_ktime_get_ns
	OffCookie  = 8  // 追跡の位置の番号（bpf_get_attach_cookie）
	OffPidTgid = 16 // bpf_get_current_pid_tgid（上位32ビットが tgid、下位がスレッドの ID）
	OffGoid    = 24 // runtime.g の goid（R28 の g から読む）
	OffRegs    = 32 // R0〜R7
	NumRegs    = 8
	OffLR      = OffRegs + NumRegs*8 // R30（リンクレジスタ）

	ArgsSize = OffLR + 8 // 104

	NumPtrs    = 4
	PtrBytes   = 128
	OffPtrs    = ArgsSize                   // R0〜R3 の指す先
	OffStackN  = OffPtrs + NumPtrs*PtrBytes // bpf_get_stack の戻り値（書いたバイト数か、負のエラー）
	OffStack   = OffStackN + 8              // PC の列
	StackDepth = 20
	DeepSize   = OffStack + StackDepth*8 // 784
)

// Size は、モードごとの記録の大きさ。Count では0。
func Size(m Mode) int {
	switch m {
	case Args:
		return ArgsSize
	case Deep:
		return DeepSize
	}
	return 0
}

// Record は、ring buffer の記録1つを読んだもの。
type Record struct {
	Time   uint64
	Cookie uint64
	Pid    uint32
	Tid    uint32
	Goid   uint64
	Regs   [NumRegs]uint64
	LR     uint64
	// 以下は Deep のときだけ。
	Ptrs [NumPtrs][]byte
	// Stack は、命中した位置の PC と、そこから呼び出し元へ向かう戻り先の PC の列。
	// 追跡を置く位置（プロローグの後と ret の命令）では、その関数のフレームの記録
	// （{fp, lr} の組）がまだ積まれていないか、もう外されている。すぐ上の呼び出し元への
	// 戻り先はリンクレジスタ R30 にあり、カーネルがフレームポインタをたどった列には入らない。
	// そのため、カーネルの列の1つ目（命中した位置）の次に R30 を入れる。
	Stack []uint64
	// StackErr は bpf_get_stack が負の値を返したときのエラー番号。
	StackErr int64
}

// Decode は記録を読む。
func Decode(b []byte, m Mode) (Record, error) {
	size := Size(m)
	if size == 0 || len(b) < size {
		return Record{}, fmt.Errorf("record of %d bytes is shorter than %d (mode %s)", len(b), size, m)
	}
	u := func(off int) uint64 { return binary.LittleEndian.Uint64(b[off : off+8]) }
	pt := u(OffPidTgid)
	r := Record{
		Time:   u(OffTime),
		Cookie: u(OffCookie),
		Pid:    uint32(pt >> 32),
		Tid:    uint32(pt),
		Goid:   u(OffGoid),
	}
	for i := range r.Regs {
		r.Regs[i] = u(OffRegs + i*8)
	}
	r.LR = u(OffLR)
	if m != Deep {
		return r, nil
	}
	for i := range r.Ptrs {
		off := OffPtrs + i*PtrBytes
		r.Ptrs[i] = b[off : off+PtrBytes]
	}
	n := int64(u(OffStackN))
	if n < 0 {
		r.StackErr = -n
		return r, nil
	}
	if n > StackDepth*8 {
		n = StackDepth * 8
	}
	for i := 0; i < int(n)/8; i++ {
		r.Stack = append(r.Stack, u(OffStack+i*8))
		if i == 0 {
			r.Stack = append(r.Stack, r.LR)
		}
	}
	return r, nil
}

// String は、ABIInternal で (ptr, len) の2つのレジスタに分かれた string の引数を、
// ptrReg の指す先の読んだバイトから組み立てる。読んだバイト数より長い文字列は切り詰め、
// truncated を true にする。ptrReg は R0〜R3 のどれかでなければならない。
func (r Record) String(ptrReg, lenReg int) (s string, truncated bool, err error) {
	if ptrReg < 0 || ptrReg >= NumPtrs || lenReg < 0 || lenReg >= NumRegs {
		return "", false, fmt.Errorf("register out of range: ptr R%d len R%d", ptrReg, lenReg)
	}
	if r.Ptrs[ptrReg] == nil {
		return "", false, fmt.Errorf("pointer targets were not read (mode is not deep)")
	}
	n := r.Regs[lenReg]
	if n > PtrBytes {
		return string(r.Ptrs[ptrReg]), true, nil
	}
	return string(r.Ptrs[ptrReg][:n]), false, nil
}
