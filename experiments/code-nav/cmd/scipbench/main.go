// scipbench は SCIP の索引を読み込み、問い合わせに答える時間と、読み込みの時間とメモリを測る。
//
//	scipbench -index v1.36.0.scip -queries queries.json
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"
	"slices"
	"syscall"
	"time"

	"kaidoku-dev/experiments/code-nav/internal/query"
	"kaidoku-dev/experiments/code-nav/internal/scipidx"
)

// Result は1回の計測の結果である。
type Result struct {
	Index    string        `json:"index"`
	IndexMB  int64         `json:"indexMB"`
	LoadMs   int64         `json:"loadMs"`
	HeapMB   uint64        `json:"heapInuseAfterGCMB"`
	MaxRSSMB int64         `json:"maxrssMB"`
	Stats    scipidx.Stats `json:"stats"`
	Queries  []QueryResult `json:"queries"`
}

// QueryResult は1つの問い合わせの結果である。
type QueryResult struct {
	Name     string       `json:"name"`
	Kind     string       `json:"kind"`
	Symbol   string       `json:"symbol"`
	FirstMs  float64      `json:"firstMs"`
	MedianMs float64      `json:"restMedianMs"`
	MaxMs    float64      `json:"restMaxMs"`
	Answers  []string     `json:"answers"`
	Callers  []string     `json:"callers,omitempty"`
	Check    query.Result `json:"check"`
	Error    string       `json:"error,omitempty"`
}

func main() {
	index := flag.String("index", "", "SCIP の索引")
	queries := flag.String("queries", "queries.json", "問い合わせのファイル")
	repeat := flag.Int("repeat", 5, "問い合わせごとの回数")
	out := flag.String("out", "", "結果の JSON の出力先")
	flag.Parse()

	qs, err := query.Load(*queries)
	if err != nil {
		log.Fatal(err)
	}
	f, err := os.Open(*index)
	if err != nil {
		log.Fatal(err)
	}
	fi, _ := f.Stat()
	start := time.Now()
	x, err := scipidx.Load(context.Background(), bufio.NewReaderSize(f, 4<<20))
	f.Close()
	if err != nil {
		log.Fatal(err)
	}
	res := Result{Index: *index, IndexMB: fi.Size() >> 20, LoadMs: time.Since(start).Milliseconds(), Stats: x.Stats}
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	res.HeapMB = ms.HeapInuse >> 20

	for _, q := range qs {
		res.Queries = append(res.Queries, runQuery(x, q, *repeat))
	}
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) == nil {
		m := int64(ru.Maxrss)
		if runtime.GOOS == "darwin" {
			m /= 1024
		}
		res.MaxRSSMB = m / 1024
	}
	b, _ := json.MarshalIndent(res, "", "  ")
	if *out != "" {
		if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Fprintf(os.Stderr, "index %dMB load %dms heap %dMB maxrss %dMB | docs %d symbols %d occurrences %d defsWithEnclosing %d implRelationships %d\n",
		res.IndexMB, res.LoadMs, res.HeapMB, res.MaxRSSMB, x.Stats.Documents, x.Stats.Symbols, x.Stats.Occurrences, x.Stats.WithEnclosing, x.Stats.Relationships)
	for _, q := range res.Queries {
		fmt.Fprintf(os.Stderr, "%-34s first %8.3fms median %7.3fms max %7.3fms found %d/%d got %d missing %v %s\n",
			q.Name, q.FirstMs, q.MedianMs, q.MaxMs, q.Check.Found, q.Check.Want, q.Check.Got, q.Check.Missing, q.Error)
	}
}

func runQuery(x *scipidx.Index, q query.Query, repeat int) QueryResult {
	qr := QueryResult{Name: q.Name, Kind: q.Kind}
	var times []float64
	for i := 0; i < repeat; i++ {
		start := time.Now()
		sym, ok := x.SymbolAt(q.File, q.Line, q.Col)
		if !ok {
			qr.Error = "no symbol at position"
			return qr
		}
		var answers, callers []string
		switch q.Kind {
		case query.KindDefinition:
			answers = x.Definition(sym)
		case query.KindImplementation:
			answers = x.Implementations(sym)
		case query.KindReferences:
			answers = x.References(sym)
		case query.KindIncomingCalls:
			for _, c := range x.IncomingCalls(sym) {
				answers = append(answers, c.At)
				callers = append(callers, c.Func+" "+c.At)
			}
		}
		ms := float64(time.Since(start).Microseconds()) / 1000
		if i == 0 {
			qr.FirstMs = ms
			qr.Symbol = sym
			qr.Answers = slices.Compact(slices.Sorted(slices.Values(answers)))
			qr.Callers = callers
			qr.Check = q.Compare(answers)
		} else {
			times = append(times, ms)
		}
	}
	if len(times) > 0 {
		slices.Sort(times)
		qr.MedianMs = times[len(times)/2]
		qr.MaxMs = times[len(times)-1]
	}
	return qr
}
