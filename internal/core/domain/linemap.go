package domain

import (
	"slices"
	"strings"
)

// LineMap は、同じファイルの書き換えの前と後で、中身の同じ行を対応づける（docs/decisions/0029-source-edit-versions.md）。
// トレースの位置や行で置いた観測を、書き換えの前と後のソースで並べるときに使う。書き換えた行、足した行、消した行には
// 対応する行がない。ゼロ値は、どの行も対応しない。
type LineMap struct {
	// before[i] と after[i] は対応する行（0から数える）。どちらも小さい順に並ぶ。
	before, after []int
}

// lineMapDiffLimit は、前と後で共通の先頭と末尾を除いた中ほどで、行の差（足した行と消した行の数）を調べる上限。
// これを超える大きな書き換えでは、中ほどの行を対応づけない（使うメモリを、上限の2乗ほどに抑える）。
const lineMapDiffLimit = 1000

// NewLineMap は、書き換えの前の中身 before と後の中身 after から LineMap を作る。行は "\n" で分け、最後の "\n" は
// 最後の行の終わりとみなす（空の中身は行がない）。"\r" は行の中身に残すので、改行を CRLF から LF に変えた行は対応しない。
// 対応づけは、前と後で順を保ったまま、できるだけ多くの同じ行を組にする（Myers の差分）。
func NewLineMap(before, after []byte) LineMap {
	a, b := splitLines(before), splitLines(after)
	var m LineMap
	add := func(i, j int) {
		m.before = append(m.before, i)
		m.after = append(m.after, j)
	}
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		add(prefix, prefix)
		prefix++
	}
	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	for _, p := range matchLines(a[prefix:len(a)-suffix], b[prefix:len(b)-suffix], lineMapDiffLimit) {
		add(prefix+p[0], prefix+p[1])
	}
	for s := suffix; s > 0; s-- {
		add(len(a)-s, len(b)-s)
	}
	return m
}

// splitLines は content を行に分ける。最後の "\n" のあとの空の行は数えない。
func splitLines(content []byte) []string {
	if len(content) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
}

// Forward は、書き換えの前の行 line（1から数える）を、後の行に移す。対応する行がなければ ok が false。
func (m LineMap) Forward(line int) (int, bool) { return lookupLine(m.before, m.after, line) }

// Backward は、書き換えの後の行 line（1から数える）を、前の行に戻す。対応する行がなければ ok が false。
func (m LineMap) Backward(line int) (int, bool) { return lookupLine(m.after, m.before, line) }

func lookupLine(from, to []int, line int) (int, bool) {
	i, ok := slices.BinarySearch(from, line-1)
	if !ok {
		return 0, false
	}
	return to[i] + 1, true
}

// matchLines は、a と b の同じ行の組（a の位置、b の位置）を、順を保って最も多く返す（Myers の O((N+M)D) の方法）。
// 行の差 D が limit を超えるときは、組を返さない。
func matchLines(a, b []string, limit int) [][2]int {
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		return nil
	}
	maxD := min(limit, n+m)
	off := maxD + 1
	v := make([]int, 2*off+1) // v[off+k] は、対角線 k（x - y）で届いた最も遠い x
	// trace[d] は、d 回目の歩みでの v の、対角線 -d から d の分。最後の要素だけは、終わりに届いた歩みの途中のもの
	// （backtrackLines は最後の要素を読まない）。
	var trace [][]int
	for d := 0; d <= maxD; d++ {
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				trace = append(trace, slices.Clone(v[off-d:off+d+1]))
				return backtrackLines(trace, n, m)
			}
		}
		trace = append(trace, slices.Clone(v[off-d:off+d+1]))
	}
	return nil
}

// backtrackLines は、matchLines の trace を終わりからたどり、同じ行の組を前から順に返す。
func backtrackLines(trace [][]int, n, m int) [][2]int {
	var pairs [][2]int
	x, y := n, m
	for d := len(trace) - 1; d > 0; d-- {
		prev := trace[d-1]
		at := func(k int) int { return prev[k+d-1] }
		k := x - y
		var pk int
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := at(pk)
		py := px - pk
		// (px, py) から1つ下（行を足した）か右（行を消した）に動き、そこから同じ行を斜めにたどって (x, y) に来た。
		mx, my := px+1, py
		if pk == k+1 {
			mx, my = px, py+1
		}
		for x > mx && y > my {
			x--
			y--
			pairs = append(pairs, [2]int{x, y})
		}
		x, y = px, py
	}
	for x > 0 && y > 0 {
		x--
		y--
		pairs = append(pairs, [2]int{x, y})
	}
	slices.Reverse(pairs)
	return pairs
}
