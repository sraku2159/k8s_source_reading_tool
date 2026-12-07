// Package glossary は、英語の用語と決めた訳語の対応表を読み、訳文で用語が決めたとおりに訳されているかを確かめる。
package glossary

import (
	"bufio"
	_ "embed"
	"fmt"
	"io"
	"regexp"
	"strings"
)

//go:embed glossary.tsv
var defaultTSV string

// Entry は用語集の1行である。
type Entry struct {
	Pattern  string         // 英語の語の正規表現（元の文字列）
	En       *regexp.Regexp // 英語の語
	Ja       []string       // 決めた訳語。どれか1つが訳文にあればよい
	Variants []string       // 使わない訳語。「X!Y」は後ろに Y が続かない X
}

// Glossary は用語集である。
type Glossary []Entry

// Default はこのディレクトリの glossary.tsv を読む。
func Default() (Glossary, error) { return Parse(strings.NewReader(defaultTSV)) }

// Parse は用語集の TSV を読む。# で始まる行と空行は読み飛ばす。
func Parse(r io.Reader) (Glossary, error) {
	var g Glossary
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) != 3 {
			return nil, fmt.Errorf("line %d: want 3 columns, got %d", n, len(cols))
		}
		re, err := regexp.Compile(cols[0])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		e := Entry{Pattern: cols[0], En: re, Ja: split(cols[1]), Variants: split(cols[2])}
		if len(e.Ja) == 0 {
			return nil, fmt.Errorf("line %d: no Japanese term", n)
		}
		g = append(g, e)
	}
	return g, sc.Err()
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, "|") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// MissingTerms は、原文に英語の語があるのに、訳文に決めた訳語がない用語のパターンを返す。
// src と dst からは、呼び出し側で原文のまま残す語を除いておく。
func (g Glossary) MissingTerms(src, dst string) []string {
	var out []string
	for _, e := range g {
		if !e.En.MatchString(src) {
			continue
		}
		found := false
		for _, ja := range e.Ja {
			if strings.Contains(dst, ja) {
				found = true
				break
			}
		}
		if !found {
			out = append(out, e.Pattern)
		}
	}
	return out
}

// Variants は訳文に現れた、使わない訳語を返す。
func (g Glossary) Variants(dst string) []string {
	var out []string
	for _, e := range g {
		for _, v := range e.Variants {
			if countVariant(dst, v) > 0 {
				out = append(out, v)
			}
		}
	}
	return out
}

// countVariant は「X!Y」の形なら、後ろに Y が続かない X の数を、そうでなければ X の数を返す。
func countVariant(s, v string) int {
	x, y, neg := strings.Cut(v, "!")
	if !neg {
		return strings.Count(s, x)
	}
	return strings.Count(s, x) - strings.Count(s, x+y)
}
