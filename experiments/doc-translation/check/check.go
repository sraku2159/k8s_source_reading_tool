// Package check は、訳文が要件（原文のまま残す語を残す、同じ用語を同じ訳語にする）を満たすかを機械的に確かめる。
package check

import (
	"sort"
	"strings"
	"unicode"

	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/glossary"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/units"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/verbatim"
)

// Result は1つの訳文の確かめの結果である。
type Result struct {
	ID            string   `json:"id"`
	MissingTokens []string `json:"missingTokens,omitempty"` // 訳文から取り出した語の中に、原文の回数以上残っていない語
	MissingTerms  []string `json:"missingTerms,omitempty"`  // 決めた訳語が使われていない用語
	Variants      []string `json:"variants,omitempty"`      // 使わない訳語
	LineMismatch  bool     `json:"lineMismatch,omitempty"`  // 改行の数が原文と違う
	NoJapanese    bool     `json:"noJapanese,omitempty"`    // 訳文に日本語の文字がない
}

// OK はすべての確かめを通ったかを返す。
func (r Result) OK() bool {
	return len(r.MissingTokens) == 0 && len(r.MissingTerms) == 0 && len(r.Variants) == 0 && !r.LineMismatch && !r.NoJapanese
}

// Item は1つの訳文を確かめる。
func Item(u units.Unit, ja string, g glossary.Glossary) Result {
	r := Result{ID: u.ID}
	r.MissingTokens = verbatim.Missing(u.Text, ja)
	src, dst := removeKeep(u, ja)
	r.MissingTerms = g.MissingTerms(src, dst)
	r.Variants = g.Variants(dst)
	r.LineMismatch = strings.Count(u.Text, "\n") != strings.Count(ja, "\n")
	r.NoJapanese = hasEnglishWords(src) && !hasJapanese(ja)
	return r
}

// removeKeep は原文と訳文から、原文のまま残す語を除く。用語の確かめで、語の中の英語（node-ipam-controller の node）を数えないため。
func removeKeep(u units.Unit, ja string) (src, dst string) {
	keep := u.Keep
	if keep == nil {
		keep = verbatim.Tokens(u.Text)
	}
	src, dst = u.Text, ja
	// 長い語から順に除く。短い語が長い語の一部になっているとき（"24" と "--node-cidr-mask-size=24" など）に備える。
	sorted := append([]string(nil), keep...)
	sort.Slice(sorted, func(i, j int) bool { return len(sorted[i]) > len(sorted[j]) })
	for _, k := range sorted {
		src = strings.ReplaceAll(src, k, " ")
		dst = strings.ReplaceAll(dst, k, " ")
	}
	return src, dst
}

func hasJapanese(s string) bool {
	for _, c := range s {
		if unicode.In(c, unicode.Hiragana, unicode.Katakana, unicode.Han) {
			return true
		}
	}
	return false
}

// hasEnglishWords は、原文のまま残す語を除いた原文に、訳すべき英語の語が2つ以上あるかを返す。
func hasEnglishWords(s string) bool {
	n := 0
	for _, w := range strings.Fields(s) {
		if len(strings.TrimFunc(w, func(c rune) bool { return !unicode.IsLetter(c) })) >= 2 {
			n++
		}
	}
	return n >= 2
}

// Summary は1つの方法で訳した結果の全体の集計である。
type Summary struct {
	Method                 string         `json:"method"`
	Units                  int            `json:"units"`
	Translated             int            `json:"translated"`
	NotReturned            int            `json:"notReturned"`
	OKItems                int            `json:"okItems"`
	ItemsWithMissingTokens int            `json:"itemsWithMissingTokens"`
	MissingTokens          int            `json:"missingTokens"`
	ItemsWithMissingTerms  int            `json:"itemsWithMissingTerms"`
	ItemsWithVariants      int            `json:"itemsWithVariants"`
	VariantCounts          map[string]int `json:"variantCounts,omitempty"`
	ItemsWithLineMismatch  int            `json:"itemsWithLineMismatch"`
	ItemsWithNoJapanese    int            `json:"itemsWithNoJapanese"`
	TokensInSource         int            `json:"tokensInSource"`
	Results                []Result       `json:"results"`
	// MixedWords は、用語集にない語も含めて、英語のまま残した説明文と訳した説明文が混ざっている語である。
	// 機械的な確かめの OK には含めない（候補を挙げるだけで、読んで判断する）。
	MixedWords []MixedWord `json:"mixedWords,omitempty"`
}

// Summarize はすべての訳文を確かめて集計する。
func Summarize(us []units.Unit, set units.TranslationSet, g glossary.Glossary) Summary {
	ja := map[string]string{}
	for _, it := range set.Items {
		ja[it.ID] = it.Ja
	}
	s := Summary{Method: set.Method, Units: len(us), VariantCounts: map[string]int{}}
	for _, u := range us {
		s.TokensInSource += len(verbatim.Tokens(u.Text))
		t, ok := ja[u.ID]
		if !ok {
			s.NotReturned++
			continue
		}
		s.Translated++
		r := Item(u, t, g)
		if r.OK() {
			s.OKItems++
		}
		if len(r.MissingTokens) > 0 {
			s.ItemsWithMissingTokens++
			s.MissingTokens += len(r.MissingTokens)
		}
		if len(r.MissingTerms) > 0 {
			s.ItemsWithMissingTerms++
		}
		if len(r.Variants) > 0 {
			s.ItemsWithVariants++
			for _, v := range r.Variants {
				s.VariantCounts[v]++
			}
		}
		if r.LineMismatch {
			s.ItemsWithLineMismatch++
		}
		if r.NoJapanese {
			s.ItemsWithNoJapanese++
		}
		if !r.OK() {
			s.Results = append(s.Results, r)
		}
	}
	s.MixedWords = MixedWords(us, ja)
	return s
}
