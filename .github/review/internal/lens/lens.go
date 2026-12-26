// Package lens は、差分からレビューの視点を選び、視点ごとにモデルへ渡す文を作る。
package lens

import (
	"crypto/sha256"
	"fmt"
	"path"
	"regexp"
	"strings"

	"kaidoku-review/internal/claims"
	"kaidoku-review/internal/diff"
)

// Lens は、レビューの視点。ID は指示のファイル（lens/<ID>.md）と渡すファイルの名前、Name は人に見せる名前。
type Lens struct{ ID, Name string }

// Failure と Contract は Go、UI は画面の TypeScript、Claims は PR の文、コメント、文書を見る。
var (
	Failure  = Lens{"failure", "失敗と順番"}
	Contract = Lens{"contract", "差分の外の約束"}
	UI       = Lens{"ui", "画面に出すこと"}
	Claims   = Lens{"claims", "書いてあることの根拠"}
	All      = []Lens{Failure, Contract, UI, Claims}
)

// 選ぶ下限。過去の PR 28本（あとで見つかった見逃し37件）と、最近の300本から決めた（docs/development/review.md）。
const (
	minFailure  = 10
	minContract = 8
)

var (
	comment  = regexp.MustCompile(`^\s*(//|$)`)
	failWord = regexp.MustCompile(`\bgo func|\.Go\(|<-|\bchan\b|sync\.|context\.With|exec\.Command|\.Wait\(|\bdefer\b|\.Close\(|` +
		`os\.(Rename|WriteFile|Remove|Create|OpenFile)|\bStream\b|err != nil`)
	contractWord = regexp.MustCompile(`\b(elf|dwarf|x86asm|unsafe|syscall|unix|exec|io|binary|json|connect|yaml|filepath|os|http|proto|` +
		`link|ringbuf|rpc2|api|proc)\.[A-Z]\w+`)
)

// Select は、差分 files に合う視点を返す。モデルが読めるものを1つも変えていなければ空。
//
//   - Go は、足した行の語を数え、下限に届いた視点のうち、下限に比べて多いほうを1つ選ぶ。
//   - 画面は、コードが、文とコメントのほかに変わっていれば選ぶ。
//   - Claims は、ほかの視点が1つもない PR でだけ選ぶ（トークンを抑えるため）。
func Select(files []diff.File) []Lens {
	failure, contract := 0, 0
	readable, ui := false, false
	for _, f := range files {
		failure += Failure.Score(f)
		contract += Contract.Score(f)
		readable = readable || claims.Readable(f.Name)
		ui = ui || UI.Score(f) > 0
	}
	var out []Lens
	switch f, c := float64(failure)/minFailure, float64(contract)/minContract; {
	case f >= 1 && f >= c:
		out = append(out, Failure)
	case c >= 1:
		out = append(out, Contract)
	}
	if ui {
		out = append(out, UI)
	}
	if readable && len(out) == 0 {
		out = append(out, Claims)
	}
	return out
}

// Score は、ファイル f の変更が、視点 l にどれだけ関係するかを返す。関係しなければ 0。
func (l Lens) Score(f diff.File) int {
	n := 0
	switch {
	case l == UI && ReviewableUI(f.Name) && uiChanged(f):
		return 1 + len(f.Added)
	case (l == Failure || l == Contract) && Reviewable(f.Name):
		word := failWord
		if l == Contract {
			word = contractWord
		}
		for _, a := range f.Added {
			if !comment.MatchString(a.Text) {
				n += len(word.FindAllString(a.Text, -1))
			}
		}
	}
	return n
}

// GoCode は、差分 files の Go の、コメントと空行のほかに変えた行の数を返す。テスト、生成したコードなどは数えない（Reviewable）。
func GoCode(files []diff.File) int {
	n := 0
	for _, f := range files {
		if !Reviewable(f.Name) {
			continue
		}
		for _, a := range f.Added {
			if !comment.MatchString(a.Text) {
				n++
			}
		}
		for _, r := range f.Removed {
			if !comment.MatchString(r) {
				n++
			}
		}
	}
	return n
}

// uiChanged は、画面のコードが、文とコメントのほかに変わったかを返す。
func uiChanged(f diff.File) bool {
	var added, removed strings.Builder
	for _, a := range f.Added {
		added.WriteString(uiCode(a.Text))
	}
	for _, r := range f.Removed {
		removed.WriteString(uiCode(r))
	}
	return added.String() != removed.String()
}

// Reviewable は、name がレビューする Go のコードかを返す。テスト、生成したコード、実験、フェイク実装は除く。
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
// Claims は、テストでなく文の引用で確かめるので、報告の形も own に書いてある。
func (l Lens) Prompt(own, common, dir string) string {
	if l == Claims {
		common = ""
	}
	test := " Go のテスト"
	if l == UI {
		// 準備のエラーで落ちたテストと区別するため、通るテストも書かせる（sandbox の classifyUI）。
		test = " vitest のテスト（.test.tsx。準備が正しいことを確かめて通る it と、落ちる it を1つずつ）"
	}
	return strings.NewReplacer("<DIR>", dir, "<TEST>", test).Replace(own + common)
}

// Diff は、視点に渡す差分のファイルの名前を返す。
func (l Lens) Diff() string {
	switch l {
	case UI, Claims:
		return l.ID + ".diff"
	default:
		return "func.diff"
	}
}

// Version は、指示の文から決まる短い名前を返す。文を変えると変わる。
func Version(texts ...string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(texts, "\x00"))))[:8]
}
