// Package callgraph は、golang.org/x/tools/cmd/callgraph の出力（TSV）を読み込み、呼び出し元を引く。
// 1行は "呼び出し元\tstatic か dynamic\tファイル:行\t呼び出し先" の形である（run-callgraph.sh の -format）。
package callgraph

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Edge は呼び出しの辺である。
type Edge struct {
	Caller  string
	Dynamic bool
	At      string // ファイル:行
}

// Graph は呼び出し先から辺を引く表である。
type Graph struct {
	in    map[string][]Edge
	Edges int
}

// Load は TSV を読み込む。
func Load(r io.Reader) (*Graph, error) {
	g := &Graph{in: map[string][]Edge{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) != 4 {
			return nil, fmt.Errorf("line %d: want 4 fields, got %d", g.Edges+1, len(f))
		}
		g.in[f[3]] = append(g.in[f[3]], Edge{Caller: f[0], Dynamic: f[1] == "dynamic", At: f[2]})
		g.Edges++
	}
	return g, sc.Err()
}

// Callers は fn の呼び出し元を返す。メソッドを値にしたときに SSA が作る
// "$bound" のラッパーは、ラッパーの呼び出し元までたどって fn の呼び出し元とする。
func (g *Graph) Callers(fn string) []Edge {
	out := slices.Clone(g.in[fn])
	var direct []Edge
	for _, e := range out {
		if e.Caller == fn+"$bound" {
			continue
		}
		direct = append(direct, e)
	}
	return append(direct, g.in[fn+"$bound"]...)
}
