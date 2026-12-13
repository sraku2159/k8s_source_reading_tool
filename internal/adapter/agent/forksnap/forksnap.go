// Package forksnap は、動いている Go のプロセスの関数の入口に int3 を置き、当たったスレッドだけを止めて、その
// スレッドに clone を差し込んで写し（子のプロセス）を作る（判断の記録 0019 の案G、Issue #400）。
//
// 元のプロセスで止まるのは当たったスレッドだけで、止まるのは数ミリ秒。ほかのスレッドは動き続ける。写しは当たった
// 瞬間のレジスタとメモリを持ったまま SIGSTOP で止まっていて、呼び出し側が後で gcore などで読み、捨てる。
//
// 写しは clone(CLONE_PARENT) で作るので、写しの親は対象のプロセスの親（コンテナではエージェント）になる。写しを
// 捨てるのは親の仕事で、kill してからその pid を wait4 する（対象の子のゾンビとして残さないため）。
//
// ptrace は1つのプロセスに1つしか付けられないので、Delve と同時には使えない。Delve を付ける前に Close する。
// 付けているあいだ、対象に届いた SIGSTOP は渡さない（ジョブ制御で止めない）。ほかのシグナルはそのまま渡す。
// 1命令進めるために int3 を外している数マイクロ秒のあいだに、ほかのスレッドが同じ番地を通っても当たらない。
package forksnap

import (
	"errors"
	"time"
)

// ErrUnsupported は、この OS と CPU では写せないことを表す。
var ErrUnsupported = errors.New("forksnap: unsupported platform")

// ErrClosed は、Close したあとの Session を使ったことを表す。
var ErrClosed = errors.New("forksnap: session closed")

// Hit は、関数の入口に1回当たったこと。
type Hit struct {
	// Function は当たった関数の名前（SetFunctions に渡した名前）。
	Function string
	// TID は当たったスレッド。
	TID int
	// Goroutine は当たったスレッドで動いていた goroutine の ID。読めなければ 0。
	Goroutine int64
	// Child は写しの pid（SIGSTOP で止まったまま）。写しを作らなかったときは 0。0 でなければ、Err があっても
	// 捨てるのは呼び出し側（kill して wait4 する）。
	Child int
	// Paused は、当たったスレッドが止まっていた長さ。
	Paused time.Duration
	// At は当たった時刻。
	At time.Time
	// Err は写しを作れなかった理由。
	Err error
}

// Options は Start の設定。
type Options struct {
	// Admit は、当たるたびに写しを作るかを決める。nil ならいつも作る。false なら写しを作らず、Child が 0 の Hit を
	// 届ける。追跡のループの中で呼ぶので、すぐに返すこと（関数ごとに最初の N 回だけ写す、などに使う）。
	Admit func(function string) bool
}

func (o Options) admit(function string) bool { return o.Admit == nil || o.Admit(function) }
