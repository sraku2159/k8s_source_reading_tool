// Package record は、レビューの結果を PR のコメントの文と、画面に見えない記録（JSON）にし、記録を読み戻す。
package record

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"kaidoku-review/internal/lens"
	"kaidoku-review/internal/sandbox"
)

// Review は、1回のレビューの結果。
type Review struct {
	Commit string   `json:"commit"`
	Prompt string   `json:"prompt"` // 指示のバージョン（lens.Version）
	Model  string   `json:"model,omitempty"`
	Runs   []Run    `json:"runs"`
	NotRun []string `json:"not_run"` // 動かさなかった視点の ID
}

// Run は、1つの視点の結果。Error が空でなければ、最後まで動いていない。
type Run struct {
	Lens     string    `json:"lens"`
	Error    string    `json:"error,omitempty"`
	Tokens   int       `json:"tokens"`
	USD      float64   `json:"usd"`   // API の値段に直した目安。請求される額ではないので、人には見せない
	Given    []string  `json:"given"` // 渡したファイルと、モデルが読んだファイル
	Findings []Finding `json:"findings"`
}

// Finding は、指摘の候補と、確かめた結果。文とテスト（Detail）は、PR のコメントの記録には入れない。
type Finding struct {
	ID    string `json:"id"`
	File  string `json:"file"`
	Check string `json:"check"`
	Shown bool   `json:"shown"`
	// Grounded は、根拠に写した行が、渡したファイルにあるか。
	Grounded bool   `json:"grounded"`
	Detail   Detail `json:"detail,omitzero"`
}

// Detail は、コメントに書く文と、動かすテスト。
type Detail struct {
	When      string `json:"when,omitempty"`
	Result    string `json:"result,omitempty"`
	Evidence  string `json:"evidence,omitempty"`
	Test      string `json:"test,omitempty"`
	WhyNoTest string `json:"why_no_test,omitempty"`
	Output    string `json:"output,omitempty"` // テストの出力か、動かせなかった理由
}

// Check の値。テストを動かしたあとは sandbox.Outcome になる。
const (
	Pending     = "テストを待っている"
	Unconfirmed = "未確認"
	Ungrounded  = "根拠の行がない"
)

// Settle は、番号を振り、出す指摘を決めた結果を返す。テストが落ちたものはすべて出す。テストで確かめられなかった
// ものは、視点ごとに1件だけ「未確認」として出す。通ったもの、コンパイルできないもの、根拠の行がないものは記録だけにする。
func Settle(r Review) Review {
	r.Runs = slices.Clone(r.Runs)
	n := 0
	for i, run := range r.Runs {
		unconfirmed := false
		fs := slices.Clone(run.Findings)
		for j, f := range fs {
			if f.Check == Pending || f.Check == string(sandbox.NotRunnable) {
				f.Check = Unconfirmed
			}
			if f.Check == Unconfirmed && !f.Grounded {
				f.Check = Ungrounded
			}
			n++
			f.ID = fmt.Sprintf("F%d", n)
			f.Shown = f.Check == string(sandbox.Failed) || f.Check == Unconfirmed && !unconfirmed
			unconfirmed = unconfirmed || f.Check == Unconfirmed
			fs[j] = f
		}
		r.Runs[i].Findings = fs
	}
	return r
}

const mark = "<!-- review-record "

// GitHub のコメントの上限（65,536 文字）に収めるための、コメントの長さ（バイト）と、モデルの文1つの長さ（文字）の上限。
const (
	maxComment = 60_000
	maxText    = 2_000
)

// Comment は、PR に書くコメントの全文を返す。
func Comment(r Review) string {
	var b strings.Builder
	rec := encode(r)
	fmt.Fprintf(&b, "## コードレビュー\n\n%s\n\nレビューした commit: `%s`\n", headline(r), r.Commit)
	for _, run := range r.Runs {
		for _, f := range run.Findings {
			if f.Shown {
				finding(&b, name(run.Lens), f, maxComment-len(rec))
			}
		}
	}
	if anyShown(r) {
		b.WriteString("\n直すか理由を決めたら、この PR に `F1: 直した`、`F1: 誤り`、`F1: 見送り` のどれかから始まる行をコメントしてください（番号は指摘のもの）。理由はそのあとに書きます。\n")
	}
	if len(r.Runs) > 0 {
		b.WriteString("\n| 視点 | 結果 | 出さなかった候補 | トークン |\n| --- | --- | --- | --- |\n")
		for _, run := range r.Runs {
			hidden := 0
			for _, f := range run.Findings {
				if !f.Shown {
					hidden++
				}
			}
			state := "最後まで動いた"
			if run.Error != "" {
				state = "**終わっていない**: " + strings.ReplaceAll(inline(run.Error), "|", "\\|")
			}
			fmt.Fprintf(&b, "| %s | %s | %d件 | %d |\n", name(run.Lens), state, hidden, run.Tokens)
		}
	}
	if len(r.Runs) > 0 && len(r.NotRun) > 0 {
		names := make([]string, len(r.NotRun))
		for i, id := range r.NotRun {
			names[i] = "「" + name(id) + "」"
		}
		fmt.Fprintf(&b, "\n%sは、この差分に合わないので見ていません。\n", strings.Join(names, ""))
	}
	b.WriteString("\n要件、`CLAUDE.md` の決まり、画面の見た目は、どの視点でも見ていません。\n")
	b.WriteString("\n" + rec + "\n")
	return b.String()
}

func headline(r Review) string {
	shown, failed, unfinished := 0, 0, 0
	for _, run := range r.Runs {
		if run.Error != "" {
			unfinished++
		}
		for _, f := range run.Findings {
			if f.Shown {
				shown++
			}
			if f.Check == string(sandbox.Failed) {
				failed++
			}
		}
	}
	count := fmt.Sprintf("指摘 %d件（テストで再現 %d件、未確認 %d件）", shown, failed, shown-failed)
	switch {
	case unfinished > 0 && shown > 0:
		return "**レビューは終わっていません。** 終わった分は、" + count
	case unfinished > 0:
		return "**レビューは終わっていません。** 指摘がないという意味ではありません。"
	case len(r.Runs) == 0:
		return "**レビューしていません。** この差分に合う視点がありません。"
	case shown > 0:
		return count
	default:
		return "指摘なし"
	}
}

// finding は、指摘を1つ書く。テストは、書いた全体が limit バイトに収まるときだけ入れる。
func finding(b *strings.Builder, lensName string, f Finding, limit int) {
	fmt.Fprintf(b, "\n### %s `%s`\n\n%s。%s\n\n", f.ID, strings.ReplaceAll(inline(f.File), "`", ""), lensName, checkText(f))
	fmt.Fprintf(b, "- 起きる条件: %s\n- 起きる結果: %s\n- 根拠: %s\n", inline(f.Detail.When), inline(f.Detail.Result), inline(f.Detail.Evidence))
	if f.Check != string(sandbox.Failed) {
		return
	}
	test := fmt.Sprintf("\n<details><summary>いまのコードで落ちるテスト</summary>\n\n%s\n%s\n</details>\n", block(language(f), f.Detail.Test), block("text", f.Detail.Output))
	if b.Len()+len(test) > limit {
		test = "\nテストは長いので省きました。`verify` ジョブのログにあります。\n"
	}
	b.WriteString(test)
}

func language(f Finding) string {
	if at, err := sandbox.Place(f.Detail.Test); err == nil && at.UI() {
		return "tsx"
	}
	return "go"
}

func checkText(f Finding) string {
	if f.Check == string(sandbox.Failed) {
		return "付けたテストが、いまのコードで落ちました（テストの期待が正しいかは、読んで確かめてください）"
	}
	why := f.Detail.WhyNoTest
	if f.Detail.Test != "" {
		why = "付けたテストを動かせませんでした。" + f.Detail.Output
	}
	return "**未確認**: " + inline(why)
}

// inline は、モデルが書いた文を、コメントの1行に入れられる形にする。改行をなくし、記録との取り違えと、人への通知を防ぐ。
func inline(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText]) + "…"
	}
	s = strings.ReplaceAll(s, "<!--", "< !--")
	return mention.ReplaceAllString(s, "@\u200b$1")
}

var mention = regexp.MustCompile(`@(\w)`)

// block は、s を、s の中のどの ` の並びより長い囲みに入れる。
func block(kind, s string) string {
	fence := "```"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	return fence + kind + "\n" + strings.ReplaceAll(strings.TrimSpace(s), "<!--", "< !--") + "\n" + fence + "\n"
}

func anyShown(r Review) bool {
	return slices.ContainsFunc(r.Runs, func(run Run) bool {
		return slices.ContainsFunc(run.Findings, func(f Finding) bool { return f.Shown })
	})
}

func name(id string) string {
	for _, l := range lens.All {
		if l.ID == id {
			return l.Name
		}
	}
	return id
}

// encode は、記録を HTML のコメントにする。json.Marshal は < と > を \u003c の形にするので、コメントは途中で閉じない。
func encode(r Review) string {
	r.Runs = slices.Clone(r.Runs)
	for i, run := range r.Runs {
		r.Runs[i].Findings = slices.Clone(run.Findings)
		for j := range run.Findings {
			r.Runs[i].Findings[j].Detail = Detail{}
		}
	}
	j, err := json.Marshal(r)
	if err != nil {
		panic(err) // 文字列と数だけなので、起きない
	}
	return mark + string(j) + " -->"
}

// Decode は、コメントの文から記録を読む。
func Decode(body string) (Review, bool) {
	i := strings.LastIndex(body, mark)
	if i < 0 {
		return Review{}, false
	}
	var r Review
	if json.NewDecoder(strings.NewReader(body[i+len(mark):])).Decode(&r) != nil || r.Commit == "" {
		return Review{}, false
	}
	return r, true
}

// Pack は、Detail を含むレビューの結果を、ジョブの間で渡せる1行の文字列にする。
func Pack(r Review) (string, error) {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if err := json.NewEncoder(z).Encode(r); err != nil {
		return "", err
	}
	if err := z.Close(); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b.Bytes()), nil
}

// Unpack は、Pack の逆。
func Unpack(s string) (Review, error) {
	var r Review
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return r, err
	}
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return r, err
	}
	return r, json.NewDecoder(z).Decode(&r)
}
