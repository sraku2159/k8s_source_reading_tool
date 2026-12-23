package domain

import (
	"regexp"
	"strings"
)

// このファイルは、Jekyll のページが使う Liquid（{% タグ %} と {{ 値 }}）の字句を読む。どう直すかは docjekyll.go で決める。

// liquidKind は、liquidToken の種類。
type liquidKind int

const (
	// liquidText は、Liquid でない文字。raw の中身も含む。
	liquidText liquidKind = iota
	// liquidTag は {% name args %}。
	liquidTag
	// liquidOutput は {{ args }}。
	liquidOutput
)

// liquidToken は、Liquid の1つの字句。
type liquidToken struct {
	kind liquidKind
	// raw は、ページに書いてあるままの文字。liquidText では出す文字。
	raw string
	// name は、タグの名前。
	name string
	// args は、タグの名前のうしろか、値の式。
	args string
	// start と end は、文の中の位置（バイト）。
	start, end int
}

var (
	liquidMark    = regexp.MustCompile(`(?s)\{%-?(.*?)-?%\}|\{\{(.*?)\}\}`)
	liquidEndTag  = regexp.MustCompile(`\{%-?\s*(end\w+)\s*-?%\}`)
	liquidArg     = regexp.MustCompile(`([\w-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"']+))`)
	liquidLiteral = regexp.MustCompile(`^(?:"([^"]*)"|'([^']*)')$`)
)

// scanLiquid は、text を字句に分ける。raw の中身は文字にし、comment は中身ごと外す（書き手のメモで、サイトにも
// 出ない）。閉じていない raw と comment は、ほかのタグと同じ字句にする。
func scanLiquid(text string) []liquidToken {
	var out []liquidToken
	at := 0
	add := func(s string, start int) {
		if s != "" {
			out = append(out, liquidToken{kind: liquidText, raw: s, start: start, end: start + len(s)})
		}
	}
	for at < len(text) {
		m := liquidMark.FindStringSubmatchIndex(text[at:])
		if m == nil {
			break
		}
		start, end := at+m[0], at+m[1]
		add(text[at:start], at)
		at = end
		if m[2] < 0 {
			out = append(out, liquidToken{kind: liquidOutput, raw: text[start:end], args: strings.TrimSpace(text[start+2 : end-2]), start: start, end: end})
			continue
		}
		tag := strings.TrimSpace(strings.Trim(text[start+2:end-2], "-"))
		name, args := tag, ""
		if i := strings.IndexAny(tag, " \t\r\n"); i >= 0 {
			name, args = tag[:i], strings.TrimSpace(tag[i:])
		}
		if name == "raw" || name == "comment" {
			if inner, next, ok := liquidBlock(text, end, "end"+name); ok {
				if name == "raw" {
					add(text[end:inner], end)
				}
				at = next
				continue
			}
		}
		out = append(out, liquidToken{kind: liquidTag, raw: text[start:end], name: name, args: args, start: start, end: end})
	}
	add(text[at:], at)
	return out
}

// liquidBlock は、from のあとの最初の endTag のタグの、始まりと終わりの位置を返す。なければ false を返す。
func liquidBlock(text string, from int, endTag string) (start, end int, ok bool) {
	for _, m := range liquidEndTag.FindAllStringSubmatchIndex(text[from:], -1) {
		if text[from+m[2]:from+m[3]] == endTag {
			return from + m[0], from + m[1], true
		}
	}
	return 0, 0, false
}

// matchLiquidEnd は、tokens[i] のタグを閉じるタグ（end<name>）の番号を返す。同じ名前の入れ子を数える。なければ -1。
func matchLiquidEnd(tokens []liquidToken, i int) int {
	name, open := tokens[i].name, 0
	for j := i; j < len(tokens); j++ {
		if tokens[j].kind != liquidTag {
			continue
		}
		switch tokens[j].name {
		case name:
			open++
		case "end" + name:
			if open--; open == 0 {
				return j
			}
		}
	}
	return -1
}

// liquidArm は、if のタグの1つの枝。
type liquidArm struct {
	condition string
	// isElse は、else の枝（条件がない）。
	isElse bool
	body   []liquidToken
}

// splitLiquidIf は、if から endif までの字句 tokens を枝に分ける。中の if の枝は分けない。
func splitLiquidIf(tokens []liquidToken) []liquidArm {
	var arms []liquidArm
	arm, start, open := liquidArm{condition: tokens[0].args}, 1, 1
	for i := 1; i < len(tokens); i++ {
		if tokens[i].kind != liquidTag {
			continue
		}
		name := tokens[i].name
		switch name {
		case "if":
			open++
		case "endif":
			open--
		}
		if open == 0 || open == 1 && (name == "elsif" || name == "else") {
			arm.body = tokens[start:i]
			arms = append(arms, arm)
			arm, start = liquidArm{condition: tokens[i].args, isElse: name == "else"}, i+1
		}
	}
	return arms
}

// liquidArgs は、タグの key="value" の形の引数を読む。
func liquidArgs(s string) map[string]string {
	out := map[string]string{}
	for _, m := range liquidArg.FindAllStringSubmatch(s, -1) {
		out[m[1]] = m[2] + m[3] + m[4]
	}
	return out
}

// liquidString は、式 s が "..." か '...' の文字列なら、その中身を返す。
func liquidString(s string) (string, bool) {
	m := liquidLiteral.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	return m[1] + m[2], true
}
