// Command target は forksnap のテストが写す小さなプログラム。main の goroutine が handle を 5ms ごとに呼び、
// 別の goroutine が ticks を 1ms ごとに増やし続ける（写しているあいだ、ほかのスレッドが止まらないことを確かめる）。
package main

import (
	"fmt"
	"os"
	"sync/atomic"
	"time"
)

type payload struct {
	N    int64
	Name string
	Next *payload
}

var (
	// last は handle を呼ぶ直前に、渡す payload の N を入れる（写しのメモリとレジスタが同じ瞬間か確かめる）。
	last  atomic.Int64
	ticks atomic.Int64
)

// handle は写す関数。入口のスタックの確かめがあるよう、呼び出しを含める。
//
//go:noinline
func handle(p *payload) int64 { return sum(p) + 1 }

//go:noinline
func sum(p *payload) int64 {
	var s int64
	for q := p; q != nil; q = q.Next {
		s += q.N
	}
	return s
}

func main() {
	go func() {
		for {
			ticks.Add(1)
			time.Sleep(time.Millisecond)
		}
	}()
	fmt.Println("ready")
	os.Stdout.Sync()
	for n := int64(1); ; n++ {
		p := &payload{N: n, Name: fmt.Sprint("p", n), Next: &payload{N: -n}}
		last.Store(n)
		handle(p)
		time.Sleep(5 * time.Millisecond)
	}
}
