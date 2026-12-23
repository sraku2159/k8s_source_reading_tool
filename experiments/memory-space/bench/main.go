// bench は、値がどの空間に置かれるかが言語の決まりとエスケープ解析で分かる値を作り、probe に渡す（実験 #555）。
// 記録の道具（spacerec）が probe の入口で判定した空間を、ここで出した正解（check の出力）と照らす。
//
//	bench check <回数> [hold]
//	                    probe を 5 ミリ秒ごとに呼び、呼ぶたびに渡した番地と正解の空間を JSON で1行ずつ出す。
//	                    hold を付けると、呼び終えても標準入力が閉じるまで終わらない
//	bench cost <秒数>   probe を繰り返し呼び、1秒ごとに1回あたりの時間（ナノ秒）を出す
//
// 正解の決め方:
//   - グローバル変数: 初期値のある変数は .noptrdata か .data、初期値のない変数は .noptrbss か .bss（リンカの決まり）
//   - ヒープ: sink に入れた new の結果。`go build -gcflags=-m` の「escapes to heap」で確かめる
//   - スタック: probe にだけ渡すローカル変数。`-gcflags=-m` に「moved to heap」が出ないことで確かめる
//   - 読み出し専用のデータ: 文字列の定数の中身
//   - コード: 関数の番地
//   - ほかの goroutine のスタック: 止めておいた goroutine のローカル変数の番地（uintptr で受け取るので GC は動かさない）
//   - そのほか: syscall.Mmap で取ったメモリ
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

type obj struct{ a [8]int }

type big struct{ a [8192]int } // 64KB。大きいオブジェクトは専用の span に置かれる

var (
	gTarget    int
	gNoptrData = [4]int{1, 2, 3, 4} // .noptrdata
	gData      = &gTarget           // .data（ポインタを含み、初期値がある）
	gNoptrBss  [64]byte             // .noptrbss
	gBss       *obj                 // .bss（ポインタを含み、初期値がない）
	sinkSmall  *obj
	sinkBig    *big
	out        = json.NewEncoder(os.Stdout)
)

// probe に uprobe を付ける。引数は9つで、amd64 ではすべてレジスタ（AX, BX, CX, DI, SI, R8, R9, R10, R11）で渡る。
//
//go:noinline
func probe(a0, a1, a2, a3, a4, a5, a6 unsafe.Pointer, a7, a8 uintptr) int {
	return int(uintptr(a0)^uintptr(a5)) & 1
}

// probePtr は probe と同じ値を受け取るが、引数をすべて unsafe.Pointer にする。eBPF の Tracer は、ポインタの形の
// 値にだけ指す先の空間を付ける（uintptr には付けない）。Tracer の受入テスト
// （internal/adapter/tracer/ebpf/spaces_bench_linux_test.go、#568）はこちらを観測して、コードとそのほかの空間も照らす。
// 引数を渡すレジスタは probe と同じ。指す先がヒープの外（コード、mmap、ほかの goroutine のスタック）でも、
// GC はヒープの外を指すポインタを無視するので、unsafe.Pointer で受け取ってよい。
//
//go:noinline
func probePtr(a0, a1, a2, a3, a4, a5, a6, a7, a8 unsafe.Pointer) int {
	return int(uintptr(a0)^uintptr(a5)) & 1
}

// asPointer は、番地 a をそのまま unsafe.Pointer にする（probePtr に渡すため）。uintptr から直に変換すると
// go vet が「possible misuse of unsafe.Pointer」と言うので、メモリを読み替える。
func asPointer(a uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&a)) }

type row struct {
	Seq    int       `json:"seq"`
	Depth  int       `json:"depth"`
	Addrs  [9]string `json:"addrs"`
	Labels [9]string `json:"labels"`
}

func hex(p uintptr) string { return "0x" + strconv.FormatUint(uint64(p), 16) }

// other は、止めておく goroutine のスタックの上のローカル変数の番地を返す。
func other() uintptr {
	ch := make(chan uintptr)
	go func() {
		var local [4]int
		local[0] = 7
		ch <- uintptr(unsafe.Pointer(&local))
		select {} // 止めたままにする（スタックが伸びないので番地は変わらない）
	}()
	return <-ch
}

// call は、深さ depth まで潜ってから probe を呼ぶ。深いとスタックが伸びて別の場所に写される。
//
//go:noinline
func call(seq, depth int, ro string, text, mm, oth uintptr) int {
	if depth > 0 {
		var pad [64]int // 1段ごとにスタックを使う
		pad[0] = depth
		return call(seq, depth-1, ro, text, mm, oth) + pad[0]&0
	}
	var local obj // スタックに置かれる（probe は引数を逃がさない）
	local.a[0] = seq
	if seq%2 == 0 {
		sinkSmall = new(obj)
	} else {
		sinkBig = new(big)
	}
	heap := unsafe.Pointer(sinkSmall)
	hlabel := "heap"
	if seq%2 == 1 {
		heap = unsafe.Pointer(sinkBig)
	}
	var a8 uintptr
	l8 := ""
	switch seq % 3 {
	case 0:
		a8, l8 = mm, "other"
	case 1:
		a8, l8 = oth, "other-stack"
	case 2:
		a8, l8 = 0, "nil"
	}
	args := [9]uintptr{
		uintptr(unsafe.Pointer(&gNoptrData)), uintptr(unsafe.Pointer(&gData)), uintptr(unsafe.Pointer(&gNoptrBss)),
		uintptr(unsafe.Pointer(&gBss)), uintptr(heap), uintptr(unsafe.Pointer(&local)),
		uintptr(unsafe.Pointer(unsafe.StringData(ro))), text, a8,
	}
	r := row{Seq: seq, Depth: depth, Labels: [9]string{"data", "data", "bss", "bss", hlabel, "stack", "rodata", "text", l8}}
	for i, a := range args {
		r.Addrs[i] = hex(a)
	}
	if err := out.Encode(r); err != nil {
		panic(err)
	}
	return probe(unsafe.Pointer(&gNoptrData), unsafe.Pointer(&gData), unsafe.Pointer(&gNoptrBss), unsafe.Pointer(&gBss),
		heap, unsafe.Pointer(&local), unsafe.Pointer(unsafe.StringData(ro)), text, a8) +
		probePtr(unsafe.Pointer(&gNoptrData), unsafe.Pointer(&gData), unsafe.Pointer(&gNoptrBss), unsafe.Pointer(&gBss),
			heap, unsafe.Pointer(&local), unsafe.Pointer(unsafe.StringData(ro)), asPointer(text), asPointer(a8))
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: bench check <回数> [hold] | cost <秒数>")
		os.Exit(2)
	}
	n, err := strconv.Atoi(os.Args[2])
	if err != nil {
		panic(err)
	}
	mm, err := syscall.Mmap(-1, 0, 1<<16, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		panic(err)
	}
	mmAddr := uintptr(unsafe.Pointer(&mm[0]))
	text := reflect.ValueOf(probe).Pointer()
	oth := other()
	const ro = "a string constant in .rodata"
	switch os.Args[1] {
	case "check":
		time.Sleep(time.Second) // 記録の道具が付くのを待つ
		for seq := 0; seq < n; seq++ {
			// 深さを 0 から 199 まで変え、途中でスタックが伸びて写される場合も含める
			call(seq, (seq*37)%200, ro, text, mmAddr, oth)
			time.Sleep(5 * time.Millisecond)
		}
		if len(os.Args) > 3 && os.Args[3] == "hold" {
			// 終わったプロセスのメモリは読めない。記録の道具が残りの値の空間を決めるまで待つ。
			_, _ = io.Copy(io.Discard, os.Stdin)
		}
	case "cost":
		var local obj
		sinkSmall = new(obj)
		deadline := time.Now().Add(time.Duration(n) * time.Second)
		s := 0
		for time.Now().Before(deadline) {
			// 1秒ぶん呼んで、1回あたりの時間を出す
			start := time.Now()
			calls := 0
			for time.Since(start) < time.Second {
				const k = 1000
				for i := 0; i < k; i++ {
					s += probe(unsafe.Pointer(&gNoptrData), unsafe.Pointer(&gData), unsafe.Pointer(&gNoptrBss), unsafe.Pointer(&gBss),
						unsafe.Pointer(sinkSmall), unsafe.Pointer(&local), unsafe.Pointer(unsafe.StringData(ro)), text, mmAddr)
				}
				calls += k
			}
			fmt.Printf("ns_per_call %.1f\n", float64(time.Since(start).Nanoseconds())/float64(calls))
		}
		gTarget = s
	}
}
