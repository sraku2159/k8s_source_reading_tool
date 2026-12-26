package binfo

import "encoding/binary"

const (
	// arm64Temp は、arm64 の Go のアセンブラが、大きい定数や位置を作るために使うレジスタ（REGTMP、R27）。
	arm64Temp = 27
	// restartWindow は、やり直しの列の命令の数の上限。runtime は、先頭から 20 バイトを超えて戻るとプロセスを落とすので
	// （runtime/preempt.go の isAsyncSafePoint の「bad restart PC」）、いちばん長くても、先頭とそのあとの5命令。
	restartWindow = 6
)

// OnceAddr は、関数 f のアドレス addr にある命令を1回実行するあいだに、1回だけ通るアドレスを返す。命令の意味は addr と同じで、まだ
// 何も書いていない。
//
// Go は、スタックを調べるときなどに、動いているスレッドへシグナル（SIGURG）を送って goroutine を中断する。arm64 のアセンブラは、
// 1命令に収まらない位置や定数を、R27 に途中の値を作ってから使う数命令の列にする。中断は R27 を壊すので、列の途中で中断した
// goroutine は、列の先頭からやり直す（cmd/internal/obj/arm64/asm7.go の isRestartable と、runtime/preempt.go の
// UnsafePointRestart1）。先頭に uprobe を付けると、1回の実行で2回発火することがある。uprobe を処理しているあいだに届いた
// シグナルは、先頭の1命令を進めた直後、つまり列の途中で渡されるので、起きやすくなる。
//
// 列の最後の命令は、終わると列の外に出るので、やり直しで2回通ることはない。途中の命令は R27 にだけ書くので、最後の命令の直前でも、
// 変数は列の先頭と同じ値を持つ。やり直しの列でないとき（amd64、1命令で済む命令）は addr を返す。
func (b *Binary) OnceAddr(f *Func, addr uint64) (uint64, error) {
	code, err := b.code(f)
	if err != nil {
		return 0, err
	}
	return onceAddr(function{arch: b.Arch, entry: f.Entry, code: code}, addr), nil
}

// onceAddr は、アドレス pc から続く、R27 にだけ書く命令の次のアドレスを返す。列が関数の終わりか上限まで続けば、列とみなさず pc を返す。
func onceAddr(fn function, pc uint64) uint64 {
	if fn.arch != ARM64 || pc < fn.entry {
		return pc
	}
	at := pc
	for range restartWindow {
		off := at - fn.entry
		if off+4 > uint64(len(fn.code)) {
			return pc
		}
		if !setsArm64Temp(binary.LittleEndian.Uint32(fn.code[off:])) {
			return at
		}
		at += 4
	}
	return pc
}

// setsArm64Temp は、arm64 の命令の語 w が、R27 にだけ書く命令（即値やレジスタの計算、メモリの読み込み）かを返す。番号は Arm
// Architecture Reference Manual の「A64 instruction set encoding」にある。どれも、下の5ビットが書き先のレジスタ。
func setsArm64Temp(w uint32) bool {
	if w&0x1f != arm64Temp {
		return false
	}
	switch {
	case w&0x1c000000 == 0x10000000: // 即値の計算（ADR、ADRP、ADD、SUB、MOVZ、MOVK、ORR など）
		return true
	case w&0x0e000000 == 0x0a000000: // レジスタの計算（ADD、SUB、ORR など）
		return true
	case w&0x3b000000 == 0x18000000: // コードの近くに置いた定数（リテラルプール）からの LDR
		return true
	case w&0xffc00000 == 0xf9400000: // LDR（64ビット、位置は即値）
		return true
	}
	return false
}
