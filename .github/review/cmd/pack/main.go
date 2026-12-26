// pack は、差分から、1つの視点が読むファイルを作って標準出力に書く。型の情報を使い、モデルは使わない。
//
//	pack <ソース> <差分のファイル> <failure|contract|ui|impact-go|impact-ui> <上限のバイト数>
//
// failure と contract には、変えたメソッドが満たす port の interface の約束を入れる。failure には呼び出し元と port 越しに使う側を、
// contract には変えた行が使っている関数の中身を足す。ui は、画面の TypeScript から集める（ts.go）。impact-go と impact-ui は、変えたものを
// 使う、差分の外の場所を1行ずつ並べる（impact.go、impactui.go）。上限を超える項目は入れずに、次の項目へ進む。
package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/printer"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
)

func main() {
	if len(os.Args) != 5 {
		fmt.Fprintln(os.Stderr, "使い方: pack <ソース> <差分のファイル> <failure|contract|ui|impact-go|impact-ui> <上限のバイト数>")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2], os.Args[3], os.Args[4]); err != nil {
		fmt.Fprintln(os.Stderr, "pack:", err)
		os.Exit(1)
	}
}

func run(dir, diffFile, lens, limitArg string) error {
	src, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	diff, err := os.ReadFile(diffFile)
	if err != nil {
		return err
	}
	limit, err := strconv.Atoi(limitArg)
	if err != nil {
		return err
	}
	changed := changedLines(string(diff))
	out := &sheet{lang: "go", limit: limit, seen: map[string]bool{}}
	if lens == "ui" || lens == "impact-ui" {
		out.lang = "tsx"
		if lens == "ui" {
			err = packUI(src, changed, out)
		} else {
			out.limit -= maxOverNote
			err = packImpactUI(src, string(diff), changed, out)
			out.noteOver()
		}
		if err != nil {
			return err
		}
		fmt.Print(out.b.String())
		return nil
	}
	ix, err := load(src, changed)
	if err != nil {
		return err
	}
	switch lens {
	case "failure":
		ix.usersThroughPort(out)
		ix.contracts(out)
		ix.callersOf(out)
	case "contract":
		ix.contracts(out)
		ix.callees(out)
	case "impact-go":
		out.limit -= maxOverNote
		ix.impact(changed, out)
		out.noteOver()
	default:
		return fmt.Errorf("知らない視点です: %s", lens)
	}
	fmt.Print(out.b.String())
	return nil
}

// changedLines は、差分から、変えたあとのファイルごとに、変えた行の番号を返す。消した行は、そのすぐあとの行とみなす。
func changedLines(diff string) map[string][]int {
	hunk := regexp.MustCompile(`^@@ -\S+ \+(\d+)(,0)?`)
	out := map[string][]int{}
	file, n, body := "", 0, false // body は、ファイルの見出しを過ぎたか。見出しの --- と +++ を、消した行や足した行と取り違えない
	for l := range strings.SplitSeq(diff, "\n") {
		switch m := hunk.FindStringSubmatch(l); {
		case strings.HasPrefix(l, "diff --git "):
			body = false
		case m != nil:
			n, _ = strconv.Atoi(m[1])
			if m[2] != "" {
				n++ // 行が残らない変更では、1つ前の行の番号が書いてある
			}
			body = true
		case !body:
			if name, ok := strings.CutPrefix(l, "+++ "); ok {
				file = strings.TrimPrefix(name, "b/")
			}
		case strings.HasPrefix(l, "+"):
			out[file] = append(out[file], n)
			n++
		case strings.HasPrefix(l, "-"):
			out[file] = append(out[file], n)
		default:
			n++
		}
	}
	return out
}

// sheet は、上限の中で項目を足していく出力。
type sheet struct {
	over  int // list の項目のうち、上限で入らなかった数
	b     strings.Builder
	lang  string // 囲みに書く言語の名前
	limit int
	seen  map[string]bool
}

func (s *sheet) add(title, body string) {
	s.write(fmt.Sprintf("\n### %s\n```%s\n%s\n```\n", title, s.lang, body), title)
}

// write は、まだない項目 title の全体 text を、上限に入れば書く。
func (s *sheet) write(text, title string) {
	if s.seen[title] || s.b.Len()+len(text) > s.limit {
		return
	}
	s.seen[title] = true
	s.b.WriteString(text)
}

// index は、ソースの型の情報から集めた、変えた関数とそのまわり。
type index struct {
	src     string
	fset    *token.FileSet
	decls   map[string]*ast.FuncDecl // types.Func.FullName から宣言
	ports   []*types.TypeName        // port の interface
	methods map[types.Object]*ast.Field
	touched []*types.Func
	called  map[*types.Func]bool // 変えた行が使っている関数
	uses    map[types.Object][]use
	// redeclared は、変えた行で宣言している型、フィールド、定数、変数。
	redeclared []types.Object
}

// use は、宣言を使う場所1つ。in は、それを含む関数で、関数の外なら nil。
type use struct {
	pos token.Pos
	in  *types.Func
}

func load(src string, changed map[string][]int) (*index, error) {
	ix := &index{src: src, fset: token.NewFileSet(), decls: map[string]*ast.FuncDecl{}, methods: map[types.Object]*ast.Field{},
		called: map[*types.Func]bool{}, uses: map[types.Object][]use{}}
	pkgs, err := packages.Load(&packages.Config{Dir: src, Fset: ix.fset, Env: append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off"),
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo |
			packages.NeedImports | packages.NeedDeps}, "./internal/...", "./cmd/...")
	if err != nil {
		return nil, err
	}
	packages.Visit(pkgs, nil, func(p *packages.Package) {
		if p.TypesInfo == nil {
			return
		}
		for _, f := range p.Syntax {
			ix.declare(p, f)
			if strings.Contains(p.PkgPath, "/internal/core/port") {
				ix.declarePorts(p, f)
			}
		}
	})
	for _, p := range pkgs {
		for _, f := range p.Syntax {
			name, err := filepath.Rel(src, ix.fset.Position(f.Pos()).Filename)
			if err != nil || strings.HasSuffix(name, "_test.go") || strings.Contains(name, "/gen/") {
				continue
			}
			ix.link(p, f, changed[name])
		}
	}
	return ix, nil
}

func (ix *index) declare(p *packages.Package, f *ast.File) {
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			if o, ok := p.TypesInfo.Defs[fd.Name].(*types.Func); ok {
				ix.decls[o.FullName()] = fd
			}
		}
	}
}

func (ix *index) declarePorts(p *packages.Package, f *ast.File) {
	ast.Inspect(f, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok {
			return true
		}
		it, ok := ts.Type.(*ast.InterfaceType)
		if !ok {
			return true
		}
		if tn, ok := p.TypesInfo.Defs[ts.Name].(*types.TypeName); ok {
			ix.ports = append(ix.ports, tn)
		}
		for _, m := range it.Methods.List {
			for _, name := range m.Names {
				ix.methods[p.TypesInfo.Defs[name]] = m
			}
		}
		return true
	})
}

// link は、f の宣言のうち changed の行を含むものを変えたものとし、宣言どうしの使い方を記録する。
func (ix *index) link(p *packages.Package, f *ast.File, changed []int) {
	on := func(pos token.Pos) bool { return slices.Contains(changed, ix.fset.Position(pos).Line) }
	for _, d := range f.Decls {
		var in *types.Func
		if fd, ok := d.(*ast.FuncDecl); ok {
			in, _ = p.TypesInfo.Defs[fd.Name].(*types.Func)
			lo, hi := ix.fset.Position(fd.Pos()).Line, ix.fset.Position(fd.End()).Line
			if in != nil && slices.ContainsFunc(changed, func(l int) bool { return lo <= l && l <= hi }) {
				ix.touched = append(ix.touched, in)
			}
		}
		ast.Inspect(d, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			if o := p.TypesInfo.Defs[id]; o != nil && in == nil && on(id.Pos()) {
				ix.redeclared = append(ix.redeclared, o)
			}
			o := p.TypesInfo.Uses[id]
			if fn, ok := o.(*types.Func); ok {
				o = fn.Origin()
				if in != nil && on(id.Pos()) {
					ix.called[fn.Origin()] = true
				}
			}
			if o != nil {
				ix.uses[o] = append(ix.uses[o], use{id.Pos(), in})
			}
			return true
		})
	}
}

// ported は、変えたメソッド touched と、それが満たす port の interface（名前は port）のメソッド method の組。
type ported struct {
	touched, method *types.Func
	port            string
}

func (ix *index) ported() []ported {
	var out []ported
	for _, t := range ix.touched {
		recv := t.Signature().Recv()
		if recv == nil {
			continue
		}
		for _, tn := range ix.ports {
			it, ok := tn.Type().Underlying().(*types.Interface)
			if !ok || it.NumMethods() == 0 ||
				!types.Implements(recv.Type(), it) && !types.Implements(types.NewPointer(recv.Type()), it) {
				continue
			}
			for m := range it.Methods() {
				if m.Name() == t.Name() {
					out = append(out, ported{t, m, tn.Name()})
				}
			}
		}
	}
	return out
}

func (ix *index) contracts(out *sheet) {
	for _, p := range ix.ported() {
		if doc := ix.methods[p.method]; doc != nil {
			out.add("約束 "+p.port+"."+p.method.Name()+" "+ix.at(p.method.Pos()), doc.Doc.Text()+ix.show(doc))
		}
	}
}

func (ix *index) callersOf(out *sheet) {
	for _, t := range ix.touched {
		for _, u := range ix.uses[t] {
			ix.addCaller(out, "呼び出し元 ", u.in, t)
		}
	}
}

// usersThroughPort は、変えたメソッドを port の interface 越しに使うユースケースを足す。
func (ix *index) usersThroughPort(out *sheet) {
	for _, p := range ix.ported() {
		for _, u := range ix.uses[p.method] {
			if u.in != nil && strings.Contains(u.in.Pkg().Path(), "/core/usecase") {
				ix.addCaller(out, "port 越しに使う側 ", u.in, p.touched)
			}
		}
	}
}

func (ix *index) addCaller(out *sheet, kind string, caller, callee *types.Func) {
	if caller == nil || slices.Contains(ix.touched, caller) {
		return
	}
	if fd, ok := ix.decls[caller.FullName()]; ok {
		out.add(kind+ix.at(fd.Pos())+" → "+callee.Name(), ix.show(fd))
	}
}

// wellKnown は、中身を渡さない標準のパッケージ。
var wellKnown = regexp.MustCompile(`^(fmt|errors|strings|strconv|sort|slices|maps|testing|log|cmp|math|time|sync|unicode)$`)

// maxBody は、使っている関数の中身を渡す行数の上限。
const maxBody = 90

func (ix *index) callees(out *sheet) {
	var fs []*types.Func
	for o := range ix.called {
		if o.Pkg() != nil && !wellKnown.MatchString(o.Pkg().Path()) && !slices.Contains(ix.touched, o) {
			fs = append(fs, o)
		}
	}
	// 上限で切れるときに外のライブラリを残すため、先に並べる。
	own := func(o *types.Func) int {
		if strings.Contains(o.Pkg().Path(), "k8s_source_reading_tool") {
			return 1
		}
		return 0
	}
	slices.SortFunc(fs, func(a, b *types.Func) int {
		if d := own(a) - own(b); d != 0 {
			return d
		}
		return strings.Compare(a.FullName(), b.FullName())
	})
	for _, o := range fs {
		fd, ok := ix.decls[o.FullName()]
		if !ok {
			continue
		}
		body := ix.show(fd)
		if ls := strings.Split(body, "\n"); len(ls) > maxBody {
			body = strings.Join(ls[:maxBody], "\n") + "\n// …"
		}
		out.add("使っているもの "+o.FullName()+" "+ix.at(fd.Pos()), body)
	}
}

// at は、pos を「パス:行」で返す。ソースの外は、GOROOT かモジュールの名前から始める。
func (ix *index) at(pos token.Pos) string {
	p := ix.fset.Position(pos)
	name := p.Filename
	if r, err := filepath.Rel(ix.src, name); err == nil && !strings.HasPrefix(r, "..") {
		name = r
	} else if _, mod, ok := strings.Cut(name, "/mod/"); ok && !strings.HasPrefix(mod, "golang.org/toolchain@") {
		name = mod
	} else if i := strings.Index(name, "/src/"); i >= 0 {
		name = "GOROOT" + name[i:]
	}
	return fmt.Sprintf("%s:%d", name, p.Line)
}

func (ix *index) show(n ast.Node) string {
	var b bytes.Buffer
	_ = printer.Fprint(&b, ix.fset, n)
	return b.String()
}
