// bench は、uprobe 1回あたりの負荷を測るための小さなプログラム。
// target を繰り返し呼び、1秒ごとに1回あたりの時間（ナノ秒）を出す。
package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type item struct {
	Name     string
	Replicas *int32
	Gen      int64
}

var sink int64

//go:noinline
func target(it *item) int64 { return it.Gen + int64(len(it.Name)) }

// rec は depth 段まで自分を呼び、いちばん深いところで leaf を呼ぶ。大きなローカル変数で goroutine のスタックを伸ばし、
// スタックの移動（コピー）を起こす。
//
//go:noinline
func rec(depth int, it *item) int64 {
	var pad [512]byte
	pad[depth%512] = byte(depth)
	if depth == 0 {
		return leaf(it) + int64(pad[0])
	}
	return rec(depth-1, it) + int64(pad[depth%512])
}

//go:noinline
func leaf(it *item) int64 { return it.Gen }

// mixed は引数の並びが混ざった関数。Go の版を変えてビルドし、引数のレジスタを DWARF から引けるかを見る。
//
//go:noinline
func mixed(n int, s string, it *item) int64 { return int64(n) + int64(len(s)) + it.Gen }

func main() {
	if os.Args[1] == "mixed" {
		// mixed を 10 ミリ秒ごとに呼ぶ（記録を付けて、読んだ値を確かめる用）
		count, _ := strconv.Atoi(os.Args[2])
		r := int32(5)
		for i := 0; i < count; i++ {
			it := &item{Name: fmt.Sprintf("mixed-%d", i), Replicas: &r, Gen: int64(i)}
			sink += mixed(i, "abc", it)
			time.Sleep(10 * time.Millisecond)
		}
		return
	}
	if os.Args[1] == "rec" {
		// 新しい goroutine ごとに、小さいスタックから深く潜る（毎回スタックが移動する）
		depth, _ := strconv.Atoi(os.Args[2])
		r := int32(3)
		it := &item{Name: "rec", Replicas: &r, Gen: 1}
		for i := 0; i < 2000; i++ {
			done := make(chan int64)
			go func() { done <- rec(depth, it) }()
			sink += <-done
			time.Sleep(time.Millisecond)
		}
		return
	}
	rounds, _ := strconv.Atoi(os.Args[1])
	r := int32(3)
	it := &item{Name: "default/bench", Replicas: &r, Gen: 7}
	for i := 0; i < rounds; i++ {
		n := 0
		t0 := time.Now()
		for time.Since(t0) < time.Second {
			for j := 0; j < 1000; j++ {
				sink += target(it)
			}
			n += 1000
		}
		fmt.Printf("%d %.1f\n", i, float64(time.Since(t0).Nanoseconds())/float64(n))
	}
}
