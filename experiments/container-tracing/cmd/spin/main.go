// spin は追跡の対象の小さなプログラム。main.tick を 10 ミリ秒ごとに呼び、counter を増やす。
// uprobe、Delve のブレークポイント、コアダンプの的にする。
// spin bench <秒数> は、main.tick を休まず呼び続け、1秒ごとに1回あたりの時間を JSON で出す（uprobe の負荷を測る、#122）。
package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

var counter int

type item struct {
	Name string
	Gen  int
}

//go:noinline
func tick(it *item) int {
	counter++
	it.Gen = counter
	return counter
}

func bench(secs int) {
	it := &item{Name: "spin"}
	for s := 0; s < secs; s++ {
		start := time.Now()
		n := 0
		for time.Since(start) < time.Second {
			for i := 0; i < 1000; i++ {
				tick(it)
			}
			n += 1000
		}
		el := time.Since(start)
		fmt.Printf("{\"sec\":%d,\"calls\":%d,\"ns_per_call\":%.1f}\n", s, n, float64(el.Nanoseconds())/float64(n))
	}
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "bench" {
		secs, err := strconv.Atoi(os.Args[2])
		if err != nil {
			fmt.Fprintln(os.Stderr, "使い方: spin [bench <秒数>]")
			os.Exit(2)
		}
		bench(secs)
		return
	}
	fmt.Println("spin pid", os.Getpid())
	it := &item{Name: "spin"}
	for {
		tick(it)
		time.Sleep(10 * time.Millisecond)
	}
}
