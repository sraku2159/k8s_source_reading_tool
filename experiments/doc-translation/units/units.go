// Package units は、フラグの説明文から、訳す単位（異なる説明文ごとに1つ）を作り、ファイルに読み書きする。
package units

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/helpparse"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/verbatim"
)

// Unit は訳す単位である。同じ説明文を持つフラグは、コンポーネントが違っても1つの Unit にまとめる。
type Unit struct {
	ID    string   `json:"id"`    // 説明文の全体の SHA-256 の先頭 12 文字
	Text  string   `json:"text"`  // 訳す部分
	Tail  string   `json:"tail"`  // 原文のままつなぎ直す末尾の一覧
	Keep  []string `json:"keep"`  // 訳す部分から取り出した、原文のまま残す語
	Flags []string `json:"flags"` // "<コンポーネント> --<名前>" の一覧
}

// ComponentFlags は1つのコンポーネントの --help から取り出したフラグである。
type ComponentFlags struct {
	Component string           `json:"component"`
	Flags     []helpparse.Flag `json:"flags"`
}

// ID は説明文から Unit の ID を作る。
func ID(usage string) string {
	sum := sha256.Sum256([]byte(usage))
	return hex.EncodeToString(sum[:])[:12]
}

// Build はコンポーネントごとのフラグから、異なる説明文ごとの Unit を作る。説明文が空のフラグは除く。
func Build(comps []ComponentFlags) []Unit {
	byID := map[string]*Unit{}
	var order []string
	for _, c := range comps {
		for _, f := range c.Flags {
			if strings.TrimSpace(f.Usage) == "" {
				continue
			}
			id := ID(f.Usage)
			u, ok := byID[id]
			if !ok {
				text, tail := verbatim.Split(f.Usage)
				u = &Unit{ID: id, Text: text, Tail: tail, Keep: verbatim.Tokens(text)}
				byID[id] = u
				order = append(order, id)
			}
			u.Flags = append(u.Flags, c.Component+" --"+f.Name)
		}
	}
	out := make([]Unit, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out
}

// Chars は訳す部分の文字数（Unicode のコードポイントの数）の合計を返す。
func Chars(us []Unit) int {
	n := 0
	for _, u := range us {
		n += utf8.RuneCountInString(u.Text)
	}
	return n
}

// Translation は1つの Unit の訳文である。
type Translation struct {
	ID string `json:"id"`
	Ja string `json:"ja"`
}

// TranslationSet は1つの方法で訳した結果である。
type TranslationSet struct {
	Method string        `json:"method"` // 例: "claude-p haiku"
	Items  []Translation `json:"items"`
}

// ReadJSON と WriteJSON は JSON のファイルを読み書きする。
func ReadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// Batches は Unit を順に、訳す部分の文字数の合計が maxChars を、件数が maxItems を超えないまとまりに分ける。
func Batches(us []Unit, maxChars, maxItems int) [][]Unit {
	var out [][]Unit
	var cur []Unit
	chars := 0
	for _, u := range us {
		n := utf8.RuneCountInString(u.Text)
		if len(cur) > 0 && (chars+n > maxChars || len(cur) >= maxItems) {
			out = append(out, cur)
			cur, chars = nil, 0
		}
		cur = append(cur, u)
		chars += n
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// SortedByLength は訳す部分の長い順に並べた Unit の ID を返す。
func SortedByLength(us []Unit) []string {
	ids := make([]string, len(us))
	idx := map[string]int{}
	for i, u := range us {
		ids[i] = u.ID
		idx[u.ID] = utf8.RuneCountInString(u.Text)
	}
	sort.SliceStable(ids, func(i, j int) bool { return idx[ids[i]] > idx[ids[j]] })
	return ids
}
