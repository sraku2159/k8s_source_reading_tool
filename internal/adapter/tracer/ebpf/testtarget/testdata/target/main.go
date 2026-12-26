// Command target は、eBPF の Tracer の位置の読み取り（binfo）と契約テストで使う小さなプログラム。標準入力の1行ごとに
// handle を1回呼び、結果を標準出力に1行書く。テストは -gcflags=all=-N -l と、最適化したビルドの両方を作る。
// 判断の記録 0008 の「確かめていないこと」に挙げた形（小文字のフィールド、型引数のある型、interface の中身）を含める。
package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"
)

type code int

type item struct {
	Key []byte
	Rev int64
}

type request struct {
	Name     string
	Replicas int
	Meta     *meta
	Items    []*item
	status   code
	Body     any
	Err      error
	Index    int
	Ready    bool
	Delta    int8
	Tags     labels
}

type meta struct{ Owner *owner }

// ownerID は名前のある文字列の型（Kubernetes の types.UID と同じ形）。DWARF では名前が ownerID の構造体になる。
type ownerID string

// labels は名前のあるスライスの型。DWARF では名前が labels の構造体になる。
type labels []string

type owner struct {
	Name string
	ID   ownerID
}

// queue は型引数のある型。add の item を式で読む（0008 の「確かめていないこと」の3）。
type queue[T comparable] struct{ items []T }

// add の本体は、形（shape）ごとの関数 main.(*queue[go.shape.string]).add に置かれる（-N -l のビルド）。
func (q *queue[T]) add(item T) {
	q.items = append(q.items, item) // probe:generic
}

// kept は keep に渡した値を残し、渡した変数をヒープに移させる。
var kept *ownerID

//go:noinline
func keep(p *ownerID) { kept = p }

// label は最適化したビルドで handle に埋め込まれる（インライン化された関数の呼び出し側のアドレスを確かめる）。
func label(o *owner) string {
	return "owner=" + ownerName(o) // probe:nested
}

// ownerName は label に埋め込まれ、その label が handle に埋め込まれる（入れ子の埋め込みを確かめる）。
func ownerName(o *owner) string { return o.Name }

// labelFunc は label を関数の値として持ち、最適化したビルドでも label の埋め込まれていない本体を残す
// （埋め込まれた箇所と本体の両方を確かめる）。
var labelFunc = label

// handle は名前のある戻り値 total を持つ。行の観測は 2 つめの文（probe:line）に置く。最適化したビルドでも
// main に埋め込まれないようにする。
//
//go:noinline
func handle(r *request) (total int) {
	doubled := r.Replicas * 2      // probe:first
	total = doubled                // probe:line
	if label(r.Meta.Owner) == "" { // probe:call
		return 0
	}
	tag := r.Meta.Owner.ID // tag は keep に渡すのでヒープに移り、-N -l では DWARF の名前が &tag になる
	keep(&tag)             // probe:escape
	for i := range r.Items {
		total += int(r.Items[i].Rev)
	}
	if r.Err != nil {
		return -1
	}
	return total
}

// describe は interface の引数を持つ（フレームの値で、interface の中身の型と値を読むのを確かめる）。body は
// ポインタの形の型（data ワードがポインタそのもの）、st は値を指す型の中身を入れて呼ぶ。
//
//go:noinline
func describe(body any, err error, st any) string {
	return fmt.Sprint(body != nil, err != nil, st)
}

// hook は、名前のある関数の型。hooks は、フィールドが関数1つだけの構造体。
type hook func(*owner) string

type hooks struct{ Label hook }

// boxed の引数は、どれも同じ関数を持つ（フレームの値で、interface に入れた関数が、そのまま渡した関数と同じ値になるのを確かめる）。
// plain を hooks にするのは、最適化したビルドでも hooks の型をデバッグ情報に残すため（interface に入れるだけでは、Go 1.24 では残らない）。
//
//go:noinline
func boxed(plain hooks, inIface, inStruct any) bool {
	return plain.Label != nil && inIface != nil && inStruct != nil
}

// lead は、大きさ 0 のフィールドとポインタ1つだけの構造体。Go 1.26 からは interface の data に値を直接置き、1.25 までは
// 値を指すポインタを置く。wide は、どのバージョンでも値を指すポインタを置く。
type lead struct {
	_ [0]func()
	p *owner
}

type wide struct{ p, q *owner }

// boxedLead の引数は、どれも同じポインタを持つ（boxed と同じ確かめ方。#932）。
//
//go:noinline
func boxedLead(plain lead, inIface any, plainWide wide, inWide any) bool {
	return plain.p != nil && inIface != nil && plainWide.q != nil && inWide != nil
}

// dropTypePage は、interface の値 v の中身の型の記述子があるページを、このプロセスのメモリから外す
// （MADV_DONTNEED。次に触ると読み直される）。プロセスが触っていない記述子のページがメモリに載っておらず、
// カーネルの eBPF が読めないとき（#686）を再現する。
//
//go:noinline
func dropTypePage(v any) {
	size := os.Getpagesize()
	typ := *(*unsafe.Pointer)(unsafe.Pointer(&v))
	page := unsafe.Add(typ, -int(uintptr(typ)%uintptr(size)))
	if err := syscall.Madvise(unsafe.Slice((*byte)(page), size), syscall.MADV_DONTNEED); err != nil {
		fmt.Fprintln(os.Stderr, "madvise:", err)
	}
}

// bigFrame はフレームが abi.StackBig（4096 バイト）より大きい。コンパイラは入口のスタックの確かめの前に、比べる値を
// 作るときの桁あふれの確かめを入れる（#548）。
//
//go:noinline
func bigFrame(n int) int {
	var buf [8192]byte
	buf[n%len(buf)] = byte(n)
	return int(buf[(n/2)%len(buf)])
}

// farArgument の引数 n は、-N -l のビルドでは、大きい buf の向こう側に置かれる。arm64 では、n を読む位置が1命令に収まらず、
// 中断のあとに先頭からやり直す命令の列になる。
//
//go:noinline
func farArgument(n int) int {
	var buf [6000]int
	next := n + 1 // probe:restart
	return next + buf[n%len(buf)]
}

// farCalls は、interruptedCalls が farArgument を呼ぶ回数。
const farCalls = 5000

// interruptedCalls は、GC を続けて動かしながら、farArgument を farCalls 回呼ぶ。GC はスタックを調べるために、動いている goroutine を
// シグナルで中断する。
func interruptedCalls() int {
	var stop atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for !stop.Load() {
			runtime.GC()
		}
	}()
	sum := 0
	for i := range farCalls {
		sum += farArgument(i)
	}
	stop.Store(true)
	<-done
	return sum
}

func main() {
	if len(os.Args) > 1 {
		fmt.Println(labelFunc(&owner{Name: os.Args[1]}))
		return
	}
	q := &queue[string]{}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		n := sc.Text()
		if n == "interrupted" {
			fmt.Println("interrupted", interruptedCalls())
			continue
		}
		q.add(n)
		r := &request{
			Name: n, Replicas: 3, Meta: &meta{Owner: &owner{Name: "owner-" + n, ID: ownerID("id-" + n)}},
			Items: []*item{{Key: []byte("k-" + n), Rev: 7}}, status: 2, Body: &owner{Name: n},
			Ready: true, Delta: -2, Tags: labels{"a", "b"},
		}
		if n == "err" {
			r.Err = errors.New("failed")
		}
		if n == "drop" {
			dropTypePage(r.Body)
		}
		_ = describe(r.Body, r.Err, r.status)
		_ = bigFrame(len(n))
		_ = boxed(hooks{Label: labelFunc}, hook(labelFunc), hooks{Label: labelFunc})
		_ = boxedLead(lead{p: r.Body.(*owner)}, lead{p: r.Body.(*owner)}, wide{p: r.Body.(*owner), q: r.Body.(*owner)}, wide{p: r.Body.(*owner), q: r.Body.(*owner)})
		fmt.Println("handled", r.Name, handle(r))
	}
}
