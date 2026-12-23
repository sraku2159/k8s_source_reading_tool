// Package lens は、差分からレビューの視点を選び、視点ごとにモデルへ渡す文を作る。
package lens

import (
	"crypto/sha256"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Lens は、レビューの視点。ID は指示のファイル（lens/<ID>.md）と渡すファイルの名前、Name は人に見せる名前。
type Lens struct{ ID, Name string }

// 視点は3つ。Failure と Contract は Go、UI は画面の TypeScript の変更だけを見る。
var (
	Failure  = Lens{"failure", "失敗と順番"}
	Contract = Lens{"contract", "差分の外の約束"}
	UI       = Lens{"ui", "画面に出すこと"}
	All      = []Lens{Failure, Contract, UI}
)

// 選ぶ下限。過去の PR 28本（あとで見つかった見逃し37件）と、最近の300本から決めた（docs/development/review.md）。
const (
	minFailure  = 10
	minContract = 8
)

var (
	comment  = regexp.MustCompile(`^\+\s*(//|$)`)
	failWord = regexp.MustCompile(`\bgo func|\.Go\(|<-|\bchan\b|sync\.|context\.With|exec\.Command|\.Wait\(|\bdefer\b|\.Close\(|` +
		`os\.(Rename|WriteFile|Remove|Create|OpenFile)|\bStream\b|err != nil`)
	contractWord = regexp.MustCompile(`\b(elf|dwarf|x86asm|unsafe|syscall|unix|exec|io|binary|json|connect|yaml|filepath|os|http|proto|` +
		`link|ringbuf|rpc2|api|proc)\.[A-Z]\w+`)
)

// Select は、差分 diff（git diff の出力）に合う視点を返す。なければ空。Go の視点は、Reviewable なファイルで足した行の語を数えて選ぶ。
// 画面の視点は、ReviewableUI なファイルのコードが、文とコメントのほかに変わっていれば選ぶ。
func Select(diff string) []Lens {
	failure, contract := 0, 0
	reviewable, ui := false, false
	var added, removed strings.Builder
	for l := range strings.SplitSeq(diff, "\n") {
		if name, ok := strings.CutPrefix(l, "+++ b/"); ok {
			reviewable, ui = Reviewable(name), ReviewableUI(name)
			continue
		}
		// 消したファイルの行は、ほかのファイルの変更として見える。ここで数えなくてよい。
		if strings.HasPrefix(l, "+++ ") {
			reviewable, ui = false, false
			continue
		}
		switch {
		case ui && strings.HasPrefix(l, "+"):
			added.WriteString(uiCode(l[1:]))
		case ui && strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "--- "):
			removed.WriteString(uiCode(l[1:]))
		}
		if !reviewable || !strings.HasPrefix(l, "+") || comment.MatchString(l) {
			continue
		}
		failure += len(failWord.FindAllString(l, -1))
		contract += len(contractWord.FindAllString(l, -1))
	}
	var out []Lens
	if failure >= minFailure {
		out = append(out, Failure)
	}
	if contract >= minContract {
		out = append(out, Contract)
	}
	if added.String() != removed.String() {
		out = append(out, UI)
	}
	return out
}

// Reviewable は、name がレビューする Go のコードかを返す。テスト、生成したコード、実験、偽の実装は除く。
func Reviewable(name string) bool {
	in := func(dir string) bool { return strings.Contains("/"+path.Dir(name)+"/", "/"+dir+"/") }
	return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && !strings.HasSuffix(name, ".pb.go") &&
		!in("internal/gen") && !in("experiments") && !in("testdata") && !in("fake")
}

// ReviewableUI は、name がレビューする画面のコードかを返す。テスト、テストの道具、生成したコードは除く。
func ReviewableUI(name string) bool {
	return strings.HasPrefix(name, "ui/src/") && (strings.HasSuffix(name, ".ts") || strings.HasSuffix(name, ".tsx")) &&
		!strings.Contains(name, ".test.") && !strings.HasPrefix(name, "ui/src/gen/") && !strings.HasPrefix(name, "ui/src/testing/")
}

var (
	uiComment = regexp.MustCompile(`^\s*(//|/\*|\*|\{/\*)`)
	uiString  = regexp.MustCompile(`"[^"]*[^\x00-\x7f"][^"]*"`) // 日本語の文字列。英数字だけの文字列は、種類の名前などの値なので残す
	uiText    = regexp.MustCompile(`[^\x21-\x7e]+`)             // 日本語の文と空白
)

// uiCode は、画面のソースの1行から、コメント、日本語の文、空白を除く。折り返しが変わっただけの行は、続けて並べると
// 同じになる。
func uiCode(l string) string {
	if uiComment.MatchString(l) {
		return ""
	}
	return uiText.ReplaceAllString(uiString.ReplaceAllString(l, `""`), "")
}

// Prompt は、視点の指示 own と報告の形 common をつなぎ、<DIR> を dir に、<TEST> を視点が書くテストの種類にした文を返す。
func (l Lens) Prompt(own, common, dir string) string {
	test := " Go のテスト"
	if l == UI {
		// 準備の誤りで落ちたテストと区別するため、通るテストも書かせる（sandbox の classifyUI）。
		test = " vitest のテスト（.test.tsx。準備が正しいことを確かめて通る it と、落ちる it を1つずつ）"
	}
	return strings.NewReplacer("<DIR>", dir, "<TEST>", test).Replace(own + common)
}

// Diff は、視点に渡す差分のファイルの名前を返す。
func (l Lens) Diff() string {
	if l == UI {
		return "ui.diff"
	}
	return "func.diff"
}

// Version は、指示の文から決まる短い名前を返す。文を変えると変わる。
func Version(texts ...string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(texts, "\x00"))))[:8]
}
