// spin は追跡の対象の小さなプログラム。main.tick を 10 ミリ秒ごとに呼び、counter を増やす。
// uprobe、Delve のブレークポイント、コアダンプの的にする。
package main

import (
	"fmt"
	"os"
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

func main() {
	fmt.Println("spin pid", os.Getpid())
	it := &item{Name: "spin"}
	for {
		tick(it)
		time.Sleep(10 * time.Millisecond)
	}
}
