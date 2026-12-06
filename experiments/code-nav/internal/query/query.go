// Package query は、どの案でも同じ条件で投げる問い合わせと、期待する答えとの突き合わせを定める。
package query

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// 問い合わせの種類。
const (
	KindDefinition     = "definition"
	KindImplementation = "implementation"
	KindReferences     = "references"
	KindIncomingCalls  = "incomingCalls"
)

// Query は1つの問い合わせである。位置は1始まりの行と、1始まりのバイト数の列で書く。
type Query struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	File string `json:"file"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
	// Want は期待する答えの位置（"パス:行"）。読む人が知りたい位置を並べる。
	Want []string `json:"want"`
	Note string   `json:"note,omitempty"`
}

// Load は問い合わせのファイルを読む。
func Load(path string) ([]Query, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Queries []Query `json:"queries"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f.Queries, nil
}

// Loc は絶対パスと0始まりの行から "パス:行" を作る。root の下のパスは root からの相対にする。
func Loc(abs, root string, line0 int) string {
	p := abs
	if rel, err := filepath.Rel(root, abs); err == nil && !strings.HasPrefix(rel, "..") {
		p = rel
	}
	return fmt.Sprintf("%s:%d", p, line0+1)
}

// Result は期待する答えとの突き合わせの結果である。
type Result struct {
	Got     int      `json:"got"`   // 重なりを除いた答えの数
	Found   int      `json:"found"` // 期待する答えのうち答えに含まれた数
	Want    int      `json:"want"`
	Missing []string `json:"missing,omitempty"`
	Extra   []string `json:"extra,omitempty"`
}

// Compare は答えの位置の一覧を期待する答えと突き合わせる。
func (q Query) Compare(got []string) Result {
	uniq := slices.Compact(slices.Sorted(slices.Values(got)))
	r := Result{Got: len(uniq), Want: len(q.Want)}
	for _, w := range q.Want {
		if slices.Contains(uniq, w) {
			r.Found++
		} else {
			r.Missing = append(r.Missing, w)
		}
	}
	for _, g := range uniq {
		if !slices.Contains(q.Want, g) {
			r.Extra = append(r.Extra, g)
		}
	}
	return r
}
