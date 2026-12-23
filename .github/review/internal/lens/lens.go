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

// 視点は2つ。どちらも Go の変更だけを見る。
var (
	Failure  = Lens{"failure", "失敗と順番"}
	Contract = Lens{"contract", "差分の外の約束"}
	All      = []Lens{Failure, Contract}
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

// Select は、差分 diff（git diff の出力）に合う視点を返す。なければ空。数えるのは、Reviewable なファイルで足した行だけ。
func Select(diff string) []Lens {
	failure, contract := 0, 0
	reviewable := false
	for l := range strings.SplitSeq(diff, "\n") {
		if name, ok := strings.CutPrefix(l, "+++ b/"); ok {
			reviewable = Reviewable(name)
			continue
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
	return out
}

// Reviewable は、name がレビューする Go のコードかを返す。テスト、生成したコード、実験、偽の実装は除く。
func Reviewable(name string) bool {
	in := func(dir string) bool { return strings.Contains("/"+path.Dir(name)+"/", "/"+dir+"/") }
	return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && !strings.HasSuffix(name, ".pb.go") &&
		!in("internal/gen") && !in("experiments") && !in("testdata") && !in("fake")
}

// Prompt は、視点の指示 own と報告の形 common をつなぎ、<DIR> を dir にした文を返す。
func Prompt(own, common, dir string) string {
	return strings.ReplaceAll(own+common, "<DIR>", dir)
}

// Version は、指示の文から決まる短い名前を返す。文を変えると変わる。
func Version(texts ...string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(texts, "\x00"))))[:8]
}
