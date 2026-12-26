// Command target は、Delve の Tracer と Debugger の契約テストでアタッチする小さなプログラム。標準入力の1行ごとに handle を1回呼び、
// 結果を標準出力に1行書く。テストは -gcflags=all=-N -l でビルドする（contract_delve_test.go）。
package main

import (
	"bufio"
	"fmt"
	"os"
	"runtime"
	"sync/atomic"
)

type request struct {
	Name     string
	Replicas int
	// Meta は、Debugger が止まったときに読む範囲（MaxVariableRecurse）の外の値を持たせ、LoadValue で開く値にする。
	Meta *meta
}

type meta struct {
	Owner *owner
}

type owner struct {
	Name string
}

// handle は名前のある戻り値を持ち、Tracer の戻りの観測で total を式で読む。行の観測は 2 つめの文に置く
// （関数の入口と同じアドレスにならない行。contract_delve_test.go の lineMarker）。
func handle(r *request) (total int) {
	doubled := r.Replicas * 2
	total = doubled // probe:line
	return total
}

// far の引数 n は、-N -l のビルドでは、大きい buf の向こう側に置かれる。arm64 では、n を読む位置が1命令に収まらず、中断のあとに
// 先頭からやり直す命令の列になる（binfo.OnceAddr）。
//
//go:noinline
func far(n int) int {
	var buf [6000]int
	next := n + 1 // far:line
	return next + buf[n%len(buf)]
}

// farCalls は、interrupted が far を呼ぶ回数。
const farCalls = 300

// interrupted は、GC を続けて動かしながら、far を farCalls 回呼ぶ。GC はスタックを調べるために、動いている goroutine をシグナルで
// 中断する（Go 1.14 から）。古い Go でもビルドするので、atomic.Bool と整数の range は使わない。
func interrupted() int {
	var stop int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for atomic.LoadInt32(&stop) == 0 {
			runtime.GC()
		}
	}()
	sum := 0
	for i := 0; i < farCalls; i++ {
		sum += far(i)
	}
	atomic.StoreInt32(&stop, 1)
	<-done
	return sum
}

func main() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		if sc.Text() == "interrupted" {
			fmt.Println("interrupted", interrupted())
			continue
		}
		r := &request{Name: sc.Text(), Replicas: 3, Meta: &meta{Owner: &owner{Name: "owner-" + sc.Text()}}}
		fmt.Println("handled", r.Name, handle(r))
	}
}
