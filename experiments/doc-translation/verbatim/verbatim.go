// Package verbatim は、訳さずに原文のまま残す部分を説明文から取り出し、訳文に残っているかを確かめる。
package verbatim

import (
	"regexp"
	"sort"
	"strings"
)

// listMarker は --feature-gates の説明文の末尾にある、機械的に作られた一覧の始まりである。
// component-base の featuregate が "Options are:" の直後に改行と一覧を続ける。
const listMarker = "Options are:\n"

// Split は説明文を、訳す部分と、原文のままつなぎ直す末尾の一覧に分ける。text+tail は元の説明文に戻る。
func Split(usage string) (text, tail string) {
	i := strings.Index(usage, listMarker)
	if i < 0 {
		return usage, ""
	}
	cut := i + len(listMarker) - 1 // 改行の直前で切り、改行から後ろを一覧にする
	return usage[:cut], usage[cut:]
}

type rule struct {
	name  string
	re    *regexp.Regexp
	group int // 0 なら一致の全体、1 なら1つ目のグループを語とする
}

var rules = []rule{
	// 訳文にも同じ規則を当てるので、URL とパスは日本語の文字と隣り合っても切れるようにする（原文は ASCII だけ）。
	{"url", regexp.MustCompile(`https?://[^\s'"<>\x{80}-\x{10FFFF}]+`), 0},
	{"single-quoted", regexp.MustCompile(`(?:^|[^A-Za-z0-9])('[^'\s]+')`), 1},
	{"double-quoted", regexp.MustCompile(`"[^"\n]{1,80}"`), 0},
	{"flag", regexp.MustCompile(`(?:^|[^A-Za-z0-9-])(--[a-z0-9][a-z0-9.-]*[a-z0-9](?:=[^\s,;)]+)?)`), 1},
	{"path", regexp.MustCompile(`(?:^|[\s(\[,='"\x{80}-\x{10FFFF}])((?:~|\.{1,2})?/[A-Za-z0-9_.\-/*{}$<>]+)`), 1},
	{"code", regexp.MustCompile(`[A-Za-z0-9_.\-/<>*]+(?:[=:][A-Za-z0-9_.\-/<>*,|]+)+`), 0},
	{"list", regexp.MustCompile(`(?:[A-Z][A-Za-z0-9]*|[a-z0-9]+(?:-[a-z0-9]+)+)(?:, (?:[A-Z][A-Za-z0-9]*|[a-z0-9]+(?:-[a-z0-9]+)+)){2,}`), 0},
	{"kebab-name", regexp.MustCompile(`\b(?:kube-[a-z0-9]+(?:-[a-z0-9]+)*|[a-z0-9]+(?:-[a-z0-9]+)*-(?:controller|plugin|signer))\b`), 0},
	// authentication.k8s.io や spec.expirationSeconds のような、点でつないだ識別子。e.g. と i.e. は除く。
	{"dotted", regexp.MustCompile(`\b[A-Za-z0-9-]*[A-Za-z][A-Za-z0-9-]*(?:\.[A-Za-z0-9-]+)+\b`), 0},
	{"duration", regexp.MustCompile(`\b\d+(?:\.\d+)?(?:ns|us|ms|s|m|h)(?:\d+(?:\.\d+)?(?:ns|us|ms|s|m|h))*\b`), 0},
	{"alnum", regexp.MustCompile(`\b(?:[A-Za-z]+[0-9]+[A-Za-z0-9]*|[0-9]+[A-Za-z]+[A-Za-z0-9]*)\b`), 0},
	{"number", regexp.MustCompile(`\b\d+(?:[.-]\d+)*\b`), 0},
	// SO_REUSEADDR、TIME_WAIT も1語にする。複数形の s（APIs、CIDRs）は語に含めない。日本語の訳では複数形を落としてよいため。
	{"all-caps", regexp.MustCompile(`\b([A-Z][A-Z0-9_]+)s?\b`), 1},
	{"camel-case", regexp.MustCompile(`\b[A-Za-z0-9]*[a-z][A-Z][A-Za-z0-9]*\b`), 0},
}

type span struct{ start, end int }

// notToken は all-caps の規則に当たるが、英語の強調で、訳してよい語である。
var notToken = map[string]bool{"MUST": true, "NOT": true, "SHOULD": true, "MAY": true, "WARNING": true, "NOTE": true}

// notDotted は dotted の規則に当たるが、英語の略語で、訳してよい語である。
var notDotted = map[string]bool{"e.g": true, "i.e": true}

// Tokens は原文のまま残す語を、現れた順に返す。重なる候補は、先に始まるもの、同じ位置なら長いものを選ぶ。
func Tokens(s string) []string {
	var out []string
	for _, sp := range Spans(s) {
		out = append(out, s[sp[0]:sp[1]])
	}
	return out
}

// Spans は Tokens が返す語の、s の中での位置（バイトの始まりと終わり）を返す。
func Spans(s string) [][2]int {
	var spans []span
	for _, r := range rules {
		for _, m := range r.re.FindAllStringSubmatchIndex(s, -1) {
			start, end := m[2*r.group], m[2*r.group+1]
			if start < 0 {
				continue
			}
			end = trimTrailing(s, start, end)
			if r.name == "all-caps" && notToken[s[start:end]] {
				continue
			}
			if r.name == "dotted" && notDotted[strings.ToLower(s[start:end])] {
				continue
			}
			if end > start {
				spans = append(spans, span{start, end})
			}
		}
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end > spans[j].end
	})
	var out [][2]int
	last := -1
	for _, sp := range spans {
		if sp.start < last {
			continue
		}
		out = append(out, [2]int{sp.start, sp.end})
		last = sp.end
	}
	return out
}

// trimTrailing は語の末尾についた文の句読点（. , ; :）と、対になっていない閉じ括弧を外す。
func trimTrailing(s string, start, end int) int {
	for end > start {
		c := s[end-1]
		switch {
		case c == '.' || c == ',' || c == ';' || c == ':':
			end--
		case c == ')' && strings.Count(s[start:end], "(") < strings.Count(s[start:end], ")"):
			end--
		default:
			return end
		}
	}
	return end
}

// Missing は、原文の語のうち、訳文から同じ規則で取り出した語の中に、原文と同じ回数以上現れないものを、原文に現れた順に返す。
// 訳文も Tokens で語に区切るので、より長い語の一部（"10" の中の "1"、"--foo-bar" の中の "--foo"）は数えない。
func Missing(src, dst string) []string {
	want := map[string]int{}
	var order []string
	for _, t := range Tokens(src) {
		if want[t] == 0 {
			order = append(order, t)
		}
		want[t]++
	}
	got := map[string]int{}
	for _, t := range Tokens(dst) {
		got[t]++
	}
	var out []string
	for _, t := range order {
		if got[t] < want[t] {
			out = append(out, t)
		}
	}
	return out
}
