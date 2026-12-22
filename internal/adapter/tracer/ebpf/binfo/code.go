package binfo

import (
	"debug/dwarf"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"strings"

	"golang.org/x/arch/x86/x86asm"
)

// arm64Ret は arm64 の `RET`（`RET X30`）の命令の語。Go のアセンブラは関数の戻りをこの形で出す。
const arm64Ret = 0xd65f03c0

// Rets は、関数の本体の RET 命令の番地を返す。戻りは uretprobe ではなく RET の番地ごとに uprobe を付けて観測する
// （uretprobe は Go のプロセスを落とした。docs/experiments/0010-ebpf-uprobe.md）。panic などで RET を通らずに
// 抜けたときは、どの番地にも当たらない。
func (b *Binary) Rets(f *Func) ([]uint64, error) {
	code, err := b.code(f)
	if err != nil {
		return nil, err
	}
	var rets []uint64
	switch b.Arch {
	case ARM64:
		for i := 0; i+4 <= len(code); i += 4 {
			if binary.LittleEndian.Uint32(code[i:]) == arm64Ret {
				rets = append(rets, f.Entry+uint64(i))
			}
		}
	default:
		for i := 0; i < len(code); {
			inst, err := x86asm.Decode(code[i:], 64)
			if err != nil {
				// 読めない命令（関数の後ろの詰め物など）は1バイトずつ進めず、そこで終える。Go は関数の中にデータを置かない。
				break
			}
			if inst.Op == x86asm.RET {
				rets = append(rets, f.Entry+uint64(i))
			}
			i += inst.Len
		}
	}
	if len(rets) == 0 {
		return nil, fmt.Errorf("function %s has no RET instruction: %w", f.Name, ErrNotFound)
	}
	return rets, nil
}

// EntryAfterStackCheck は、関数の入口の観測を置く番地を返す。Go の関数の多くは、入口でスタックの残りを確かめ、
// 足りなければ runtime.morestack を呼んでから入口に飛び戻る。入口そのものに uprobe を付けると、スタックを
// 伸ばした呼び出しで2回発火するので、確かめの条件分岐の次の命令に付ける。そこはまだフレームを作る前で、引数は
// 入口と同じレジスタにあり、戻り番地も入口と同じ場所にある。確かめのない関数（NOSPLIT など）は入口を返す。
func (b *Binary) EntryAfterStackCheck(f *Func) (uint64, error) {
	code, err := b.code(f)
	if err != nil {
		return 0, err
	}
	return stackCheckEnd(b.Arch, f.Entry, f.End, code), nil
}

// stackCheckWindow は、スタックの確かめを探す命令の数。確かめは関数の最初の数命令にある。いちばん長いのは arm64 で
// フレームが 64KiB を超える関数で、MOVD 16(R28), R16 / MOVD $lo, R27 / MOVK $hi, R27 / SUBS R27, RSP, R17 /
// BCC / CMP R16, R17 / BLS の7命令になる。
const stackCheckWindow = 8

// arm64CondLS は arm64 の B.cond の条件 LS（符号なしで以下）の番号。
const arm64CondLS = 0x9

// stackCheckEnd は、関数 [entry, end) の機械語 code から、スタックの確かめの条件分岐の次の命令の番地を返す。
// 見つからなければ entry を返す。
//
// 確かめの分岐は amd64 の JBE（JLS）と arm64 の B.LS で、関数の中（runtime.morestack を呼ぶところ）へ前向きに飛ぶ。
// フレームがとても大きい関数（abi.StackBig を超えるもの）では、コンパイラが確かめの前に、比べる値を作るときの
// 桁あふれの確かめ（amd64 の JCS＝JB、arm64 の BLO＝BCC）を入れる。これも同じところへ飛ぶが、本当の確かめでは
// ないので読み飛ばす（go1.27.4 の src/cmd/internal/obj/x86/obj6.go:1052 の AJCS と :1070 の AJLS、
// src/cmd/internal/obj/arm64/obj7.go:223 の ABLO と :235 の ABLS）。
func stackCheckEnd(arch Arch, entry, end uint64, code []byte) uint64 {
	inFunc := func(target, pc uint64) bool { return target > pc && target < end }
	switch arch {
	case ARM64:
		for i := 0; i+4 <= len(code) && i < 4*stackCheckWindow; i += 4 {
			w := binary.LittleEndian.Uint32(code[i:])
			if w&0xff000010 != 0x54000000 || w&0xf != arm64CondLS { // B.LS
				continue
			}
			pc := entry + uint64(i)
			imm := int64(int32(w<<8) >> 13) // imm19 を符号付きで取り出す
			if inFunc(uint64(int64(pc)+imm*4), pc) {
				return pc + 4
			}
		}
	default:
		for i, n := 0, 0; i < len(code) && n < stackCheckWindow; n++ {
			inst, err := x86asm.Decode(code[i:], 64)
			if err != nil {
				break
			}
			pc := entry + uint64(i)
			i += inst.Len
			if inst.Op != x86asm.JBE {
				continue
			}
			if rel, ok := inst.Args[0].(x86asm.Rel); ok && inFunc(uint64(int64(pc)+int64(inst.Len)+int64(rel)), pc) {
				return entry + uint64(i)
			}
		}
	}
	return entry
}

// InsnAfter は、関数 f の中の番地 addr の命令の、次の命令の番地を返す。addr の命令が f の最後の命令なら
// ErrNotFound を包んだ誤りを返す。eBPF の入口の uprobe（EntryAfterStackCheck）と同じ番地を避けて、別の仕組みの
// ブレークポイントを置くときに使う（同じ番地ではカーネルの uprobe が先に受け取る。実験 0017）。
func (b *Binary) InsnAfter(f *Func, addr uint64) (uint64, error) {
	if addr < f.Entry || addr >= f.End {
		return 0, fmt.Errorf("address %#x is not in %s: %w", addr, f.Name, ErrNotFound)
	}
	n := uint64(4)
	if b.Arch != ARM64 {
		code, err := b.code(f)
		if err != nil {
			return 0, err
		}
		inst, err := x86asm.Decode(code[addr-f.Entry:], 64)
		if err != nil {
			return 0, fmt.Errorf("decode %s at %#x: %w", f.Name, addr, err)
		}
		n = uint64(inst.Len)
	}
	if addr+n >= f.End {
		return 0, fmt.Errorf("no instruction after %#x in %s: %w", addr, f.Name, ErrNotFound)
	}
	return addr + n, nil
}

// PushesFramePointer は、関数 f の番地 addr の命令が push %rbp（amd64 の 0x55）なら true を返す。
// Linux の perf は、そこで発火した uprobe のスタックに、スタックの上の戻り番地を足す。
func (b *Binary) PushesFramePointer(f *Func, addr uint64) bool {
	if b.Arch != AMD64 || addr < f.Entry || addr >= f.End {
		return false
	}
	code, err := b.code(f)
	return err == nil && code[addr-f.Entry] == 0x55
}

// syscallFuncs は、syscall 命令を持つ runtime の関数。Go の版で置き場所が変わる（Go 1.24 は
// internal/runtime/syscall、Go 1.26 からは internal/runtime/syscall/linux）。Go 1.17 以前は syscall パッケージだけにある。
var syscallFuncs = []string{
	"internal/runtime/syscall/linux.Syscall6",
	"internal/runtime/syscall.Syscall6",
	"runtime/internal/syscall.Syscall6",
	"syscall.Syscall6",
}

// arm64Svc0 は arm64 の `SVC #0` の命令の語。
const arm64Svc0 = 0xd4000001

// SyscallInsn は、syscall 命令（amd64 の SYSCALL、arm64 の SVC #0）の番地を1つ返す。止めたスレッドに syscall を
// 差し込むとき（判断の記録 0019 の「fork で写す」）、プログラムカウンタをこの番地に移して1命令だけ進める。
func (b *Binary) SyscallInsn() (uint64, error) {
	for _, name := range syscallFuncs {
		fs, err := b.Funcs(name)
		if err != nil {
			continue
		}
		code, err := b.code(fs[0])
		if err != nil {
			return 0, err
		}
		switch b.Arch {
		case ARM64:
			for i := 0; i+4 <= len(code); i += 4 {
				if binary.LittleEndian.Uint32(code[i:]) == arm64Svc0 {
					return fs[0].Entry + uint64(i), nil
				}
			}
		default:
			for i := 0; i < len(code); {
				inst, err := x86asm.Decode(code[i:], 64)
				if err != nil {
					break
				}
				if inst.Op == x86asm.SYSCALL {
					return fs[0].Entry + uint64(i), nil
				}
				i += inst.Len
			}
		}
	}
	return 0, fmt.Errorf("no syscall instruction in %s: %w", strings.Join(syscallFuncs, ", "), ErrNotFound)
}

// code は関数の本体の機械語を返す。節の全体（-N -l の kube-apiserver の .text は数十 MB）を読まず、関数の分だけを
// 読む（観測箇所1つで何度も呼ぶので、全体を読むと1回の SetProbes で GB 単位を割り当てた。#204）。
func (b *Binary) code(f *Func) ([]byte, error) {
	if f.End < f.Entry {
		return nil, fmt.Errorf("code of %s: invalid range %#x-%#x: %w", f.Name, f.Entry, f.End, ErrNotFound)
	}
	for _, s := range b.f.Sections {
		// 機械語はメモリに載る節（SHF_ALLOC）にだけある。載らない節（DWARF など）は Addr が 0 で、圧縮されて
		// いると ReaderAt を持たないので、範囲が重なっても読まない。
		if s.Flags&elf.SHF_ALLOC != 0 && f.Entry >= s.Addr && f.End <= s.Addr+s.Size && s.Type != elf.SHT_NULL {
			buf := make([]byte, f.End-f.Entry)
			if _, err := s.ReadAt(buf, int64(f.Entry-s.Addr)); err != nil {
				return nil, fmt.Errorf("read %s: %w", s.Name, err)
			}
			return buf, nil
		}
	}
	return nil, fmt.Errorf("code of %s at %#x: %w", f.Name, f.Entry, ErrNotFound)
}

// SourceFiles は、行の表に出てくるソースのファイルの絶対パスのうち、末尾が suffix（リポジトリからの相対パス）に
// 合うものを返す。suffix に一致するか、"/"+suffix で終わるパスを返す。
func (b *Binary) SourceFiles(suffix string) []string {
	var out []string
	for f := range b.files {
		if f == suffix || strings.HasSuffix(f, "/"+suffix) {
			out = append(out, f)
		}
	}
	return out
}

// LineAddr は、関数 f の中で、ファイル file（デバッグ情報の絶対パス）の行 line を実行する最初の番地を返す。
// 行の表で文の始まり（is_stmt）の印がある番地のうち、いちばん小さいものを選ぶ（Delve と同じ）。
// 関数の入口と同じ番地になるときもそのまま返す（入口と行を同じ番地に付けてよいかは呼ぶ側が決める）。
func (b *Binary) LineAddr(f *Func, file string, line int) (uint64, error) {
	cu, err := b.unitEntry(f)
	if err != nil {
		return 0, err
	}
	lr, err := b.dw.LineReader(cu)
	if err != nil || lr == nil {
		return 0, fmt.Errorf("line table of %s: %w", f.Name, ErrNotFound)
	}
	// 文の始まり（is_stmt）の番地を選ぶ。その行に文の始まりの印がひとつもないとき（Go 1.24 の -N -l の、型引数のある
	// 関数の本体など）は、印のない番地のうち最初のものを使う（Delve も印のある番地がなければ印のない番地を使う）。
	var best, plain uint64
	found, foundPlain := false, false
	var le dwarf.LineEntry
	for {
		if err := lr.Next(&le); err != nil {
			break
		}
		if le.EndSequence || le.Line != line || le.File == nil || le.File.Name != file {
			continue
		}
		if le.Address < f.Entry || le.Address >= f.End {
			continue
		}
		if !le.IsStmt {
			if !foundPlain || le.Address < plain {
				plain, foundPlain = le.Address, true
			}
			continue
		}
		if !found || le.Address < best {
			best, found = le.Address, true
		}
	}
	if !found && foundPlain {
		return plain, nil
	}
	if !found {
		return 0, fmt.Errorf("%s:%d in %s: %w", file, line, f.Name, ErrNotFound)
	}
	return best, nil
}

// unitEntry は関数を含むコンパイル単位の項目を返す。
func (b *Binary) unitEntry(f *Func) (*dwarf.Entry, error) {
	cu, err := b.dw.Reader().SeekPC(f.Entry)
	if err != nil {
		return nil, fmt.Errorf("compile unit of %s: %w", f.Name, ErrNotFound)
	}
	return cu, nil
}
