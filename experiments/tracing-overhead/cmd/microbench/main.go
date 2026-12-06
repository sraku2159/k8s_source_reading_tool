// microbench は、1回の命中あたりの追跡の負荷を、クラスタの揺れなしに測るためのプログラム。
// micro.sh が Kubernetes と同じく -gcflags=all=-N -l でビルドし、main.target に追跡を取り付けて動かす。
//
//	microbench -n 1000000 -wait 10s
//
// wait のあいだに追跡を取り付け、そのあと target を n 回呼んで、1回あたりの時間を表示する。
package main

import (
	"flag"
	"fmt"
	"os"
	"time"
)

type obj struct {
	name  string
	count int
}

// target は観測する関数。引数に string とポインタを持ち、フレームを持つ。
func target(o *obj, key string, i int) int {
	o.count += len(key) + i%3
	return o.count
}

func main() {
	n := flag.Int("n", 1000000, "target を呼ぶ回数")
	wait := flag.Duration("wait", 10*time.Second, "追跡を取り付けるのを待つ時間")
	flag.Parse()
	fmt.Fprintf(os.Stderr, "pid %d\n", os.Getpid())
	time.Sleep(*wait)
	o := &obj{name: "trace-overhead"}
	start := time.Now()
	sum := 0
	for i := 0; i < *n; i++ {
		sum += target(o, "to/trace-overhead-01", i)
	}
	el := time.Since(start)
	fmt.Printf("n=%d ns_per_call=%.1f sum=%d\n", *n, float64(el.Nanoseconds())/float64(*n), sum)
}
