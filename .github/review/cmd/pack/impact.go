package main

import (
	"cmp"
	"fmt"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// 影響範囲: 変えたものを使っているのに、差分に入っていない場所を、1か所1行で並べる。中身は渡さず、読む場所を決められるようにする。
// 名前が変わらない変化（並び順など）と、文字列だけでつながるものは、追えない。

const (
	maxPlaces = 12 // 1つの変更について並べる場所の数
	maxLine   = 90 // 1か所に書く行の文字数
)

// place は、差分の外で使っている場所1つ。owner は、それを含む宣言の名前で、文だけの場所では空。
type place struct {
	file, owner, text string
	line              int
	stored            bool // 保存した値（port の Store が扱う型）も扱う
}

// list は、title の変更を使う場所 ps を足す。1つの宣言の中の場所は1つにまとめ、保存した値を扱うものを先に並べる。
func (s *sheet) list(title string, ps []place) {
	var keep []place
	for _, p := range ps {
		if p.owner == "" || !slices.ContainsFunc(keep, func(k place) bool { return k.file == p.file && k.owner == p.owner }) {
			keep = append(keep, p)
		}
	}
	if len(keep) == 0 {
		return
	}
	slices.SortStableFunc(keep, func(a, b place) int { return cmp.Compare(first(a), first(b)) })
	var b strings.Builder
	for _, p := range keep[:min(len(keep), maxPlaces)] {
		mark := ""
		if p.stored {
			mark = "［保存した値］"
		}
		fmt.Fprintf(&b, "%s:%d %s%s| %s\n", p.file, p.line, mark, p.owner, cut(strings.TrimSpace(p.text), maxLine))
	}
	if more := len(keep) - maxPlaces; more > 0 {
		fmt.Fprintf(&b, "（ほかに %d か所）\n", more)
	}
	if s.write("\n### "+title+"\n"+b.String(), title); !s.seen[title] {
		s.over++
	}
}

// maxOverNote は、noteOver が書く文の長さ（バイト）の上限。
const maxOverNote = 100

// noteOver は、上限で入らなかった項目があれば、その数を最後に書く。モデルが、並んだものを全部だと受け取らないようにする。
func (s *sheet) noteOver() {
	if s.over > 0 {
		fmt.Fprintf(&s.b, "\n上限で入らなかった項目が、ほかに %d 個ある。\n", s.over)
	}
}

func first(p place) int {
	if p.stored {
		return 0
	}
	return 1
}

// cut は、s を n 文字までにする。
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// outside は、o を使う、差分の外の場所を返す。stored は、保存した値の型の名前に当たる式。
func (ix *index) outside(o types.Object, changed map[string][]int, stored *regexp.Regexp) []place {
	var ps []place
	for _, u := range ix.uses[o] {
		at := ix.fset.Position(u.pos)
		file, err := filepath.Rel(ix.src, at.Filename)
		// 契約テストは、契約を変えないかぎり直さなくてよい。
		if err != nil || strings.HasPrefix(file, "internal/core/contract/") || slices.Contains(changed[file], at.Line) || slices.Contains(ix.touched, u.in) {
			continue
		}
		p := place{file: file, line: at.Line}
		b, _ := os.ReadFile(at.Filename) // 解析のときに読めたファイル
		if ls := strings.Split(string(b), "\n"); at.Line <= len(ls) {
			p.text = ls[at.Line-1]
		}
		if u.in != nil {
			p.owner = shortName(u.in)
			p.stored = stored.MatchString(u.in.Signature().String())
		}
		ps = append(ps, p)
	}
	return ps
}

// impact は、変えた関数、型、フィールド、定数を使う、差分の外の Go の場所を足す。
func (ix *index) impact(changed map[string][]int, out *sheet) {
	stored := storedTypes(ix.src)
	places := func(o types.Object) []place { return ix.outside(o, changed, stored) }
	var methods []ported
	through := map[*types.Func][]string{}
	for _, p := range ix.ported() {
		if through[p.method] == nil {
			methods = append(methods, p)
		}
		if n := shortName(p.touched); !slices.Contains(through[p.method], n) {
			through[p.method] = append(through[p.method], n)
		}
	}
	// 広く使われているものから並べる。
	slices.SortStableFunc(methods, func(a, b ported) int { return cmp.Compare(len(ix.uses[b.method]), len(ix.uses[a.method])) })
	for _, p := range methods {
		out.list(fmt.Sprintf("%s.%s（変えた %s）を使う場所", p.port, p.method.Name(), strings.Join(through[p.method], "、")), places(p.method))
	}
	for _, o := range ix.redeclared {
		if m, ok := o.(*types.Func); !ok || through[m] == nil {
			out.list("変えた宣言 "+o.Name()+"（"+ix.at(o.Pos())+"）を使う場所", places(o))
		}
	}
	for _, t := range ix.touched {
		out.list("変えた関数 "+shortName(t)+"（"+ix.at(t.Pos())+"）を使う場所", places(t))
	}
}

func shortName(f *types.Func) string {
	if r := f.Signature().Recv(); r != nil {
		return types.TypeString(r.Type(), func(*types.Package) string { return "" }) + "." + f.Name()
	}
	return f.Name()
}

var storePort = regexp.MustCompile(`type (\w+)Store interface`)

// storedTypes は、保存する値の型の名前に当たる式を返す。port の <名前>Store から決める。トレースは画面のほとんどが扱うので除く。
func storedTypes(src string) *regexp.Regexp {
	names := []string{`\x00`} // Store がなければ、何にも当たらない
	files, _ := filepath.Glob(filepath.Join(src, "internal/core/port/*.go"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, m := range storePort.FindAllStringSubmatch(string(b), -1) {
			if m[1] != "Trace" {
				names = append(names, m[1])
			}
		}
	}
	return regexp.MustCompile(`\b(` + strings.Join(names, "|") + `)([A-Z]\w*)?\b`)
}
