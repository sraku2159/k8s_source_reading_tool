package domain_test

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func lines(ls ...string) []byte { return []byte(strings.Join(ls, "\n") + "\n") }

func TestLineMap(t *testing.T) {
	before := lines("a", "b", "c", "d", "e")
	cases := []struct {
		name     string
		after    []byte
		forward  map[int]int // 前の行 → 後の行。0 は対応しない
		backward map[int]int
	}{
		{"same", before, map[int]int{1: 1, 3: 3, 5: 5}, map[int]int{2: 2, 4: 4}},
		{"insert", lines("a", "b", "x", "y", "c", "d", "e"), map[int]int{2: 2, 3: 5, 5: 7}, map[int]int{3: 0, 4: 0, 5: 3}},
		{"delete", lines("a", "d", "e"), map[int]int{1: 1, 2: 0, 3: 0, 4: 2}, map[int]int{2: 4, 3: 5}},
		{"change", lines("a", "b", "C", "d", "e"), map[int]int{2: 2, 3: 0, 4: 4}, map[int]int{3: 0}},
		{"first and last", lines("z", "b", "c", "d", "y"), map[int]int{1: 0, 2: 2, 5: 0}, map[int]int{1: 0, 5: 0}},
		{"move", lines("b", "c", "d", "e", "a"), map[int]int{1: 0, 2: 1, 5: 4}, map[int]int{5: 0}},
		{"empty", nil, map[int]int{1: 0, 3: 0}, map[int]int{1: 0}},
		{"out of range", before, map[int]int{0: 0, -1: 0, 7: 0}, map[int]int{7: 0}},
	}
	check := func(t *testing.T, what string, f func(int) (int, bool), want map[int]int) {
		t.Helper()
		for from, to := range want {
			got, ok := f(from)
			if (to == 0) == ok || (ok && got != to) {
				t.Errorf("%s(%d) = %d, %v, want %d", what, from, got, ok, to)
			}
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := domain.NewLineMap(before, c.after)
			check(t, "Forward", m.Forward, c.forward)
			check(t, "Backward", m.Backward, c.backward)
		})
	}
	var zero domain.LineMap
	if _, ok := zero.Forward(1); ok {
		t.Error("the zero LineMap maps a line")
	}
}

// lcs は、a と b の最長共通部分列の長さ（小さな入力で LineMap が最も多くの行を対応づけるかを確かめる）。
func lcs(a, b []string) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				dp[i][j] = dp[i-1][j-1] + 1
			} else {
				dp[i][j] = max(dp[i-1][j], dp[i][j-1])
			}
		}
	}
	return dp[len(a)][len(b)]
}

func TestLineMapRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	random := func() []string {
		ls := make([]string, r.IntN(12))
		for i := range ls {
			ls[i] = string(rune('a' + r.IntN(4)))
		}
		return ls
	}
	for range 2000 {
		a, b := random(), random()
		m := domain.NewLineMap([]byte(strings.Join(a, "\n")), []byte(strings.Join(b, "\n")))
		matched, last := 0, 0
		for i := 1; i <= len(a); i++ {
			j, ok := m.Forward(i)
			if !ok {
				continue
			}
			if j <= last || j > len(b) || a[i-1] != b[j-1] {
				t.Fatalf("%q → %q: line %d maps to %d", a, b, i, j)
			}
			if back, ok := m.Backward(j); !ok || back != i {
				t.Fatalf("%q → %q: Backward(%d) = %d, %v, want %d", a, b, j, back, ok, i)
			}
			matched, last = matched+1, j
		}
		if matched != lcs(a, b) {
			t.Fatalf("%q → %q: %d lines matched, want %d", a, b, matched, lcs(a, b))
		}
	}
}

func TestLineMapLargeRewrite(t *testing.T) {
	var a, b []string
	for i := range 3000 {
		a = append(a, "old"+strings.Repeat("x", i%7)+string(rune('a'+i%26)))
		b = append(b, "new"+string(rune('a'+i%26)))
	}
	a = append([]string{"package p"}, a...)
	b = append([]string{"package p"}, b...)
	m := domain.NewLineMap([]byte(strings.Join(a, "\n")), []byte(strings.Join(b, "\n")))
	if got, ok := m.Forward(1); !ok || got != 1 {
		t.Errorf("Forward(1) = %d, %v, want the common first line", got, ok)
	}
	if _, ok := m.Forward(100); ok {
		t.Error("a rewritten line maps to a line")
	}
}
