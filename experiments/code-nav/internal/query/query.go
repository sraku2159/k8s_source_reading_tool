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
	// Via と FollowUp は、この問い合わせでは出ない期待する答えに、読む人がたどり着く道筋を書く。
	// Via はこの問い合わせの答えに含まれるべき位置（たどる起点）、FollowUp はそこから先を答える
	// 問い合わせの名前で、FollowUp の答えが出ない期待する答えを含めば、たどり着けるとみなす。
	Via      []string `json:"via,omitempty"`
	FollowUp string   `json:"followUp,omitempty"`
}

// Reachable は、q の答えで出なかった期待する答えに、Via と FollowUp でたどり着けるかを返す。
// たどり着けないときは、その理由を返す。
func Reachable(q Query, answers []string, results map[string][]string) (bool, string) {
	r := q.Compare(answers)
	if len(r.Missing) == 0 {
		return true, ""
	}
	if q.FollowUp == "" {
		return false, fmt.Sprintf("missing %v and no followUp", r.Missing)
	}
	for _, v := range q.Via {
		if !slices.Contains(answers, v) {
			return false, fmt.Sprintf("via %s is not in the answers", v)
		}
	}
	next, ok := results[q.FollowUp]
	if !ok {
		return false, fmt.Sprintf("followUp %q has no result", q.FollowUp)
	}
	for _, m := range r.Missing {
		if !slices.Contains(next, m) {
			return false, fmt.Sprintf("%s is not reached by %s", m, q.FollowUp)
		}
	}
	return true, ""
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
