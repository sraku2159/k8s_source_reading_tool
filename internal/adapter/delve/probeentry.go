package delve

import (
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/loadbias"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// eBPF の入口の uprobe と同じ番地にブレークポイントを置くと、割り込みをカーネルの uprobe が先に受け取り、Delve は
// 止まらない（実験 0017）。Delve は関数の名前で置くとき DWARF の prologue_end の番地に置く（Delve v1.27.2
// pkg/proc/bininfo.go:389 FirstPCAfterPrologue）。eBPF の入口の uprobe は、スタックの確かめの次の命令に置く
// （binfo.EntryAfterStackCheck）。amd64 では prologue_end がフレームを作る命令のぶん後ろにずれるが、arm64 では
// 同じ番地になる（Issue #531）。重なる番地は、forksnap が int3 を置く番地と同じく、その次の命令に置き直す。forksnap は
// デバッガを付けているあいだ止めるので（agent.AttachDebug）、番地が同じでもぶつからない。arm64 の次の命令は、まだ
// スタックポインタを動かす前で、引数は入口と同じレジスタにある。

// entryShifts は、binaries で開いたバイナリ path の関数 fn の本体ごとに、eBPF の入口の uprobe を置く番地から、その次の命令の番地への
// 表を返す。番地はリンクしたときのもの。
func entryShifts(binaries binfo.Opener, path, fn string) (map[uint64]uint64, error) {
	bin, err := binaries.Open(path)
	if err != nil {
		return nil, err
	}
	defer bin.Close()
	fs, err := bin.Funcs(fn)
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]uint64, len(fs))
	for _, f := range fs {
		entry, err := bin.EntryAfterStackCheck(f)
		if err != nil {
			return nil, err
		}
		next, err := bin.InsnAfter(f, entry)
		if err != nil {
			return nil, err
		}
		out[entry] = next
	}
	return out, nil
}

// shiftAddrs は、実行中の番地 addrs のうち、表 shifts（リンクしたときの番地）の元にあるものを先の番地に置き換えた
// 新しいスライスを返す。bias はリンクしたときの番地に足すと実行中の番地になる値。置き換えがなければ false を返す。
// addrs は書き換えない。
func shiftAddrs(addrs []uint64, shifts map[uint64]uint64, bias uint64) ([]uint64, bool) {
	out := slices.Clone(addrs)
	changed := false
	for i, a := range out {
		if next, ok := shifts[a-bias]; ok {
			out[i] = next + bias
			changed = true
		}
	}
	return out, changed
}

// shiftFunc は、ブレークポイントの番地（実行中の番地）を直した新しいスライスと、直したかを返す。
type shiftFunc func(addrs []uint64) ([]uint64, bool)

// shiftSource は、プロセス p で関数 fn に置くブレークポイントの番地の直し方を返す。
type shiftSource func(p domain.Process, fn string) (shiftFunc, error)

// keepAddrs は番地を変えない shiftFunc。
func keepAddrs(addrs []uint64) ([]uint64, bool) { return addrs, false }

// probeShifts は、binaries でバイナリを読む shiftSource を返す。その shiftSource は、プロセス p で関数 fn に置くブレークポイントの番地を、eBPF の入口の uprobe と
// 重ならない番地に直す関数を返す。p.BinaryPath がないとき（バイナリを読めないので eBPF の追跡も付けられない）と、関数の本体がないとき
// （すべて埋め込まれた。eBPF も本体の入口には付けない）は、番地を変えない関数を返す。
func probeShifts(binaries binfo.Opener) shiftSource {
	return func(p domain.Process, fn string) (shiftFunc, error) { return probeShift(binaries, p, fn) }
}

func probeShift(binaries binfo.Opener, p domain.Process, fn string) (shiftFunc, error) {
	if p.BinaryPath == "" {
		return keepAddrs, nil
	}
	shifts, err := entryShifts(binaries, p.BinaryPath, fn)
	if errors.Is(err, binfo.ErrNotFound) {
		return keepAddrs, nil
	}
	if err != nil {
		return nil, fmt.Errorf("delve: entry probes of %s in %s: %w", fn, p.BinaryPath, err)
	}
	bias, err := loadbias.Of(p.PID, p.BinaryPath)
	if err != nil {
		return nil, fmt.Errorf("delve: %w", err)
	}
	return func(addrs []uint64) ([]uint64, bool) { return shiftAddrs(addrs, shifts, bias) }, nil
}
