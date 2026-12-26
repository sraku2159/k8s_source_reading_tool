// Package hold は、プログラムを、最初の命令を実行する前で待たせて起動する。待たせているあいだに、eBPF の uprobe と
// Delve を、動いているプロセスと同じ方法（PID を指定したアタッチ）で付けられるので、起動してすぐ終わるプログラムも
// main の始めから観測できる（docs/experiments/0030-hold-at-start.md）。
//
// # しくみ
//
//  1. 子プロセスを PTRACE_TRACEME で起動する。exec が終わると、カーネルが、プログラムの最初の命令の前で子を止める。
//  2. 子に mmap を2回呼ばせて、命令を置くページと、合図の値を置くページを足す。命令のページには「合図が来るまで短く
//     眠ることをくり返す」命令（待つ命令）を置き、プログラムカウンタをそこに向けて ptrace を外す。
//  3. Release は、合図の値を書き換える。待つ命令は、使ったレジスタを 0 に戻して、元の最初の命令に飛ぶ。
//
// プログラム自身の命令は変えない（2 の mmap のために最初の命令を一時的に書き換えるが、外す前に戻す）。動き出したあとに
// 残るのは、使わない2ページと、最初の命令のページがファイルのものから中身の同じ複製に替わることだけ。
//
// SIGSTOP で止めておかないのは、Delve がアタッチしたあとの Continue で、合図を待たずに動き出すため。待つ命令は、Delve が
// 動かしても止めても待ち続ける。
//
// 待つ命令は、眠った回数を数え、上限（Start の limit）に達したら合図がなくても動き出すので、待たせた側が落ちても、
// 子は待ち続けない。デバッガが止めているあいだは命令が進まず、数えない。待たせた側が落ちてデバッガだけが残ると、
// デバッガが外れるまで止まったままになる。
//
// # 権限
//
// 子を起動したユーザーの権限だけで動く。CAP_SYS_PTRACE は要らない（自分の子なので、Yama の ptrace_scope が 1 でもよい）。
package hold

import (
	"errors"
	"time"
)

// ErrUnsupported は、この OS か CPU では待たせられないこと。
var ErrUnsupported = errors.New("hold: not supported on this platform")

// ErrNotHeld は、Release を呼んだときに、もう待っていなかったこと（上限で動き出したか、終わっていた）。始めのほうの動きに、
// アタッチが間に合っていないことがある。
var ErrNotHeld = errors.New("hold: the process was no longer waiting")

// interval は、待つ命令が1回に眠る長さ。Release のあと、動き出すまでにかかる時間の上限になる。
const interval = time.Millisecond

// rounds は、limit になるまでに眠る回数を返す（1回以上）。
func rounds(limit time.Duration) uint32 {
	return uint32(min(max(limit/interval, 1), 1<<31-1))
}
