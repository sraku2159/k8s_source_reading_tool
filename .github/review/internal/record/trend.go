package record

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// 見直しを始める条件（docs/development/review.md の「見直し」）。
const (
	missLimit    = 10   // 見逃しの数
	window       = 20   // 平均を取る PR の数と、割合を取る指摘の数
	usdLimit     = 0.12 // 1つの PR の平均の費用（API の値段での目安）
	mistakeLimit = 4    // 直近の window 件の指摘のうち、誤りの数
)

// Miss は、あとで直した不具合。Origin は不具合を入れた PR、Fix は直した PR、Files は Fix が変えたファイル。
// Review は Origin のレビューの記録で、なければ nil。
type Miss struct {
	Origin, Fix int
	Files       []string
	Review      *Review
}

// Reason は、見逃した理由を記録から仮に決める。「視点がない」は記録から決められないので、見直しで人が確かめる。
func (m Miss) Reason() string {
	if m.Review == nil {
		return "新しいレビューの記録がない"
	}
	if len(m.Review.Runs) == 0 {
		return "視点が選ばれなかった"
	}
	if slices.ContainsFunc(m.Review.Runs, func(r Run) bool { return r.Error != "" }) {
		return "レビューが終わっていなかった"
	}
	for _, r := range m.Review.Runs {
		if slices.ContainsFunc(m.Files, func(f string) bool { return slices.Contains(r.Given, f) }) {
			return "渡したのに気づかなかった"
		}
	}
	return "必要なファイルを渡していない"
}

// Outcome は、人が指摘に付けた結果。
type Outcome string

// 指摘の結果。
const (
	Fixed    Outcome = "直した"
	Mistaken Outcome = "誤り"
	Declined Outcome = "見送り"
)

var outcomeLine = regexp.MustCompile(`(?m)^\s*(F\d+)\s*[:：]\s*(直した|誤り|見送り)`)

// Outcomes は、コメントの文から、指摘の番号ごとの結果を読む。
func Outcomes(body string) map[string]Outcome {
	out := map[string]Outcome{}
	for _, m := range outcomeLine.FindAllStringSubmatch(body, -1) {
		out[m[1]] = Outcome(m[2])
	}
	return out
}

var originLine = regexp.MustCompile(`(?m)^\s*(?:[-*]\s*)?元の PR\s*[:：]\s*(#\d+(?:[\s、,]+#\d+)*)`)

// Origins は、直しの PR の本文の「元の PR: #番号」から、不具合を入れた PR の番号を読む。
func Origins(body string) []int {
	var out []int
	for _, m := range originLine.FindAllStringSubmatch(body, -1) {
		for _, w := range regexp.MustCompile(`\d+`).FindAllString(m[1], -1) {
			var n int
			if _, err := fmt.Sscan(w, &n); err == nil && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// Reasons は、見直しを始める理由を返す。なければ空。reviews と outcomes は新しい順。記録のない見逃しは数えない。
func Reasons(misses []Miss, reviews []Review, outcomes []Outcome) []string {
	var out []string
	counted := 0
	for _, m := range misses {
		if m.Review != nil {
			counted++
		}
	}
	if counted >= missLimit {
		out = append(out, fmt.Sprintf("見逃しが %d 件になった（上限 %d 件）", counted, missLimit))
	}
	if len(reviews) >= window {
		sum := 0.0
		for _, r := range reviews[:window] {
			for _, run := range r.Runs {
				sum += run.USD
			}
		}
		if avg := sum / window; avg > usdLimit {
			out = append(out, fmt.Sprintf("直近 %d 本の PR の平均の費用が %.2f ドルになった（上限 %.2f ドル）", window, avg, usdLimit))
		}
	}
	mistaken := 0
	for _, o := range outcomes[:min(window, len(outcomes))] {
		if o == Mistaken {
			mistaken++
		}
	}
	if mistaken >= mistakeLimit {
		out = append(out, fmt.Sprintf("直近 %d 件の指摘のうち、誤りが %d 件になった（上限 %d 件）", min(window, len(outcomes)), mistaken, mistakeLimit))
	}
	return out
}

// TuningMark は、見直しの Issue の本文に入れる目じるし。
const TuningMark = "<!-- review-tuning -->"

// TuningIssue は、見直しの Issue の本文を返す。
func TuningIssue(reasons []string, misses []Miss) string {
	var b strings.Builder
	b.WriteString(TuningMark + "\n## 目的\n\nコードレビュー（`.github/review`）の視点の選び方、渡すファイル、指示を、たまった記録でまとめて見直す。\n\n## 始めた理由\n\n")
	for _, r := range reasons {
		b.WriteString("- " + r + "\n")
	}
	b.WriteString("\n## 見逃し\n\n")
	if len(misses) == 0 {
		b.WriteString("なし\n")
	} else {
		b.WriteString("理由は記録から仮に付けたもの。「視点がない」は機械では分からないので、読んで確かめる。\n\n| 元の PR | 直した PR | 仮の理由 |\n| --- | --- | --- |\n")
		for _, m := range misses {
			fmt.Fprintf(&b, "| #%d | #%d | %s |\n", m.Origin, m.Fix, m.Reason())
		}
	}
	b.WriteString("\n## 完了の条件\n\n- [ ] 見逃しの理由を確かめた\n- [ ] 直す案を、直すのに使っていない見逃しと、不具合の見つかっていない PR で比べた\n- [ ] 上限の中で見つける数が増えたときだけ、変更を PR にした\n\n進め方は `docs/development/review.md` の「見直し」にある。\n")
	return b.String()
}
