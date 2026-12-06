// cgbench は callgraph の出力を読み込み、関数の呼び出し元を引く時間と、読み込みの時間とメモリを測る。
//
//	cgbench -graph kube-controller-manager.vta.tsv -root ~/src/kaidoku/kubernetes-v1.36.0 \
//	  '(*k8s.io/kubernetes/pkg/controller/deployment.DeploymentController).syncDeployment'
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"kaidoku-dev/experiments/code-nav/internal/callgraph"
)

func main() {
	path := flag.String("graph", "", "callgraph の出力（TSV）")
	root := flag.String("root", "", "位置を相対にする作業ツリー")
	repeat := flag.Int("repeat", 5, "問い合わせの回数")
	flag.Parse()
	f, err := os.Open(*path)
	if err != nil {
		log.Fatal(err)
	}
	start := time.Now()
	g, err := callgraph.Load(bufio.NewReaderSize(f, 4<<20))
	f.Close()
	if err != nil {
		log.Fatal(err)
	}
	loadMs := time.Since(start).Milliseconds()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Printf("graph %s: edges %d load %dms heap %dMB\n", filepath.Base(*path), g.Edges, loadMs, ms.HeapInuse>>20)
	for _, fn := range flag.Args() {
		var times []float64
		var callers []callgraph.Edge
		for i := 0; i < *repeat; i++ {
			s := time.Now()
			callers = g.Callers(fn)
			times = append(times, float64(time.Since(s).Microseconds())/1000)
		}
		slices.Sort(times)
		fmt.Printf("callers of %s: %d (median %.3fms)\n", fn, len(callers), times[len(times)/2])
		for _, e := range callers {
			at := e.At
			if rel, err := filepath.Rel(*root, at); err == nil && !strings.HasPrefix(rel, "..") {
				at = rel
			}
			fmt.Printf("  dynamic=%-5v %s  %s\n", e.Dynamic, at, e.Caller)
		}
	}
}
