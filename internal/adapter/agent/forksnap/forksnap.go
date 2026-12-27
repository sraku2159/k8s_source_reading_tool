// Package forksnap は、動いている Go のプロセスの関数の入口に int3 を置き、当たったスレッドだけを止めて、その
// スレッドに clone を差し込んでスナップショット（子プロセス）を作る（判断の記録 0019 の案G、Issue #400）。
//
// 元のプロセスで止まるのは当たったスレッドだけで、止まるのは数ミリ秒。ほかのスレッドは動き続ける。スナップショットは当たった
// 瞬間のレジスタとメモリを持ったまま SIGSTOP で止まっていて、呼び出し側が後で gcore などで読み、捨てる。
//
// スナップショットは、対象が開いていたファイル（待ち受けのポートを含む）を持たない。残っているあいだに対象が終わっても、対象を起動し直せる
// ようにするため（カーネルが Linux 5.9 より前なら、持ったまま残る）。
//
// スナップショットは clone(CLONE_PARENT|SIGCHLD) で作るので、子プロセスの親は対象のプロセスの親（コンテナではエージェント）になる。
// 子プロセスを捨てるのは親の仕事で、kill してからその pid を wait4 する（対象の子のゾンビとして残さないため）。親は
// wait4(-1) のような、どの子でも回収するループを持たないこと（コンポーネントの終わりの Wait とぶつかる）。
//
// int3 は、入口のスタックの確かめの次の命令に置く。確かめのあと（binfo.EntryAfterStackCheck）は eBPF の入口の
// uprobe のアドレスで、同じアドレスではカーネルの uprobe が先に受け取ってスナップショットが作られない（実験 0017）。
//
// ptrace は1つのプロセスに1つしか付けられないので、Delve と同時には使えない。Delve を付ける前に Close する。
// 付けているあいだ、対象に届いた SIGSTOP は渡さない（ジョブ制御で止めない）。ほかのシグナルはそのまま渡す。
// 1命令進めるために int3 を外している数マイクロ秒のあいだに、ほかのスレッドが同じアドレスを通っても当たらない。
package forksnap

import (
	"errors"
	"fmt"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ErrUnsupported は、この OS と CPU ではスナップショットを取れないことを表す。
var ErrUnsupported = errors.New("forksnap: unsupported platform")

// ErrClosed は、Close したあとの Session を使ったことを表す。
var ErrClosed = errors.New("forksnap: session closed")

// errTargetExited は、追跡している対象が終わったこと。
var errTargetExited = errors.New("forksnap: target exited")

// Hit は、関数の入口に1回当たったこと。
type Hit struct {
	// Function は当たった関数の名前（SetFunctions に渡した名前）。
	Function string
	// TID は当たったスレッド。
	TID int
	// Goroutine は当たったスレッドで動いていた goroutine の ID。読めなければ 0。
	Goroutine int64
	// Child はスナップショット（子プロセス）の pid（SIGSTOP で止まったまま）。スナップショットを作らなかったときは 0。0 でなければ、Err があっても
	// 捨てるのは呼び出し側（kill して wait4 する）。
	Child int
	// Paused は、当たったスレッドが止まっていた長さ。
	Paused time.Duration
	// At は当たった時刻。
	At time.Time
	// Err はスナップショットを作れなかった理由。nil でなければ、Child があっても、当たった瞬間のものとして読めない。
	Err error
}

// Target は、スナップショットを取る関数と、スナップショットを取る回数の上限。
type Target struct {
	// Function は関数の名前（binfo の名前。型引数のある関数は、すべての形の本体に置く）。
	Function string
	// Limit は、この関数で作るスナップショットの数の上限（1 以上）。達したら int3 を外し、それからは止まらない。数は
	// Session のあいだ関数ごとに続けて数え、SetFunctions で置き直しても戻さない（上限を上げると、その差だけスナップショットを取る）。
	Limit int
}

// validTargets は、上限が 1 以上か確かめ、関数の名前から上限を返す（同じ関数が2回あれば後のほう）。
func validTargets(targets []Target) (map[string]int, error) {
	out := make(map[string]int, len(targets))
	for _, tg := range targets {
		if tg.Limit < 1 {
			return nil, fmt.Errorf("forksnap: limit of %s is %d: %w", tg.Function, tg.Limit, domain.ErrInvalidArgument)
		}
		out[tg.Function] = tg.Limit
	}
	return out, nil
}

// Patch は、int3 を置くために書き換える1か所（実行中のアドレスと、元の機械語）。
type Patch struct {
	Addr uint64
	Orig []byte
}

// Options は Start の設定。
type Options struct {
	// BeforePatch は、int3 を書く前に、書く箇所を知らせる。エラーを返すと書かない（SetFunctions はエラーを返す）。
	// 追跡するプロセス（ヘルパー）が思いがけず終わって int3 が残ったとき、受け取った側が Restore で元に戻すために
	// 使う。int3 を外すときは知らせない（元の機械語を書き直しても害はない）。
	BeforePatch func([]Patch) error
	// OnFork は、子プロセスを作った直後、まだ ptrace が付いているうちに、その pid を Hit.Child に入れて知らせる。当たり（Hits）を
	// 知らせる前に、追跡するプロセス（ヘルパー）が思いがけず終わっても、受け取った側が子プロセスを捨てられるようにするため（#1048）。
	// 子プロセスの準備は終わっていないので、まだ読まないこと。
	OnFork func(Hit)
}
