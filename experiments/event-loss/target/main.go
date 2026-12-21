// Command target は、記録中のイベントの取りこぼし（docs/experiments/0028-event-loss.md）を測るためのプログラム。
//
//	target <goroutine の数> <秒数> [goroutine ごとの1秒あたりの回数]
//
// goroutine ごとに handle を繰り返し呼び（回数を書いたら、100 回ごとに待ってその回数に合わせる）、終わったら呼んだ回数の合計を `calls <回数>` の形で標準出力に出す。
// handle の引数は、フィールドの値を読み解く手間がかかるように、文字列、スライス、ポインタ、interface を持つ。
package main

import (
	"fmt"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type owner struct {
	Name string
	UID  string
}

type item struct {
	Key []byte
	Rev int64
}

type request struct {
	Name     string
	Replicas int
	Owner    *owner
	Items    []*item
	Labels   map[string]string
	Body     any
	Err      error
}

var sink atomic.Int64

//go:noinline
func handle(r *request, seq int) int {
	n := len(r.Name) + r.Replicas + seq
	for _, it := range r.Items {
		n += int(it.Rev)
	}
	return n
}

func main() {
	if len(os.Args) != 3 && len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: target <goroutines> <seconds> [calls per second per goroutine]")
		os.Exit(2)
	}
	g, _ := strconv.Atoi(os.Args[1])
	sec, _ := strconv.Atoi(os.Args[2])
	rate := 0
	if len(os.Args) == 4 {
		rate, _ = strconv.Atoi(os.Args[3])
	}
	time.Sleep(time.Second) // 記録の道具が付くのを待つ
	fmt.Println("start")
	deadline := time.Now().Add(time.Duration(sec) * time.Second)
	var total atomic.Int64
	var wg sync.WaitGroup
	for w := range g {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := &request{
				Name: fmt.Sprintf("deployment-%d", w), Replicas: 3,
				Owner:  &owner{Name: "owner", UID: "8f2a1c3e-0000-4000-8000-000000000000"},
				Items:  []*item{{Key: []byte("/registry/pods/default/a"), Rev: 7}, {Key: []byte("/registry/pods/default/b"), Rev: 8}},
				Labels: map[string]string{"app": "web"}, Body: &owner{Name: "body"},
			}
			calls := 0
			start := time.Now()
			for time.Now().Before(deadline) {
				for i := 0; i < 100; i++ {
					sink.Add(int64(handle(r, calls)))
					calls++
				}
				if rate > 0 {
					time.Sleep(time.Until(start.Add(time.Duration(calls) * time.Second / time.Duration(rate))))
				}
			}
			total.Add(int64(calls))
		}()
	}
	wg.Wait()
	fmt.Println("calls", total.Load())
}
