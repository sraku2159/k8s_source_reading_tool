// clockskew は、eBPF の Tracer と NetObserver の時刻のずれを測る実験のテスト
// （../../clockskew_experiment_linux_test.go）が動かすプログラム。標準入力の1行ごとに mark を呼び、すぐあとに
// 引数のアドレスへ TCP でつないで閉じ、「ok」と、mark を呼ぶ直前からつなぎ終わるまでの時間（ナノ秒）を出す。テストは mark の入口を uprobe で、つないだときの DNAT を
// netfilter の BPF で観測し、2つの時刻を比べる。
package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"time"
)

// mark は、つなぐ直前に呼ぶ。テストはこの入口を観測する。
//
//go:noinline
func mark(seq int) int { return seq }

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: clockskew <host:port>")
		os.Exit(2)
	}
	sc := bufio.NewScanner(os.Stdin)
	for seq := 0; sc.Scan(); seq++ {
		start := time.Now()
		mark(seq)
		c, err := net.Dial("tcp4", os.Args[1])
		elapsed := time.Since(start)
		if err != nil {
			fmt.Println("error", err)
			continue
		}
		c.Close()
		fmt.Println("ok", elapsed.Nanoseconds())
	}
}
