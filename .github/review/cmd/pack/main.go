// pack は、差分から、1つの視点が読むファイルを作って標準出力に書く。型の情報を使い、モデルは使わない。
//
//	pack <ソース> <差分のファイル> <failure|contract|ui> <上限のバイト数>
//
// failure と contract には、変えたメソッドが満たす port の interface の約束を入れる。failure には呼び出し元と port 越しに使う側を、
// contract には変えた行が使っている関数の中身を足す。ui は、画面の TypeScript から集める（ts.go）。上限を超える項目は入れずに、次の
// 項目へ進む。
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
		fmt.Fprintln(os.Stderr, "使い方: pack <ソース> <差分のファイル> <failure|contract|ui> <上限のバイト数>")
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
	if lens == "ui" {
		out := &sheet{lang: "tsx", limit: limit, seen: map[string]bool{}}
		if err := packUI(src, changed, out); err != nil {
			return err
		}
		fmt.Print(out.b.String())
		return nil
	}
	ix, err := load(src, changed)
	if err != nil {
		return err
	}
	out := &sheet{lang: "go", limit: limit, seen: map[string]bool{}}
	ix.contracts(out)
	switch lens {
	case "failure":
		ix.callersOf(out)
		ix.usersThroughPort(out)
	case "contract":
		ix.callees(out)
	default:
		return fmt.Errorf("知らない視点です: %s", lens)
	}
	fmt.Print(out.b.String())
	return nil
}

// changedLines は、差分から、変えたあとのファイルごとに、変えた行の番号を返す。消した行は、その位置の行とみなす。
func changedLines(diff string) map[string][]int {
	hunk := regexp.MustCompile(`^@@ -\S+ \+(\d+)`)
	out := map[string][]int{}
	file, n := "", 0
	for l := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++ "):
			file = strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/")
		case strings.HasPrefix(l, "@@"):
			if m := hunk.FindStringSubmatch(l); m != nil {
				n, _ = strconv.Atoi(m[1])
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
	b     strings.Builder
	lang  string // 囲みに書く言語の名前
	limit int
	seen  map[string]bool
}

func (s *sheet) add(title, body string) {
	if s.seen[title] || s.b.Len()+len(body) > s.limit {
		return
	}
	s.seen[title] = true
	fmt.Fprintf(&s.b, "\n### %s\n```%s\n%s\n```\n", title, s.lang, body)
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
	callers map[*types.Func][]*types.Func
}

func load(src string, changed map[string][]int) (*index, error) {
	ix := &index{src: src, fset: token.NewFileSet(), decls: map[string]*ast.FuncDecl{}, methods: map[types.Object]*ast.Field{},
		called: map[*types.Func]bool{}, callers: map[*types.Func][]*types.Func{}}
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

// link は、f の関数のうち changed の行を含むものを変えた関数とし、関数どうしの呼び出しを記録する。
func (ix *index) link(p *packages.Package, f *ast.File, changed []int) {
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		self, _ := p.TypesInfo.Defs[fd.Name].(*types.Func)
		lo, hi := ix.fset.Position(fd.Pos()).Line, ix.fset.Position(fd.End()).Line
		lines := map[int]bool{}
		for _, l := range changed {
			if lo <= l && l <= hi {
				lines[l] = true
			}
		}
		if len(lines) > 0 && self != nil {
			ix.touched = append(ix.touched, self)
		}
		ast.Inspect(fd, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			if o, ok := p.TypesInfo.Uses[id].(*types.Func); ok {
				o = o.Origin()
				ix.callers[o] = append(ix.callers[o], self)
				if lines[ix.fset.Position(id.Pos()).Line] {
					ix.called[o] = true
				}
			}
			return true
		})
	}
}

func contractTitle(owner string, m types.Object, at string) string {
	return "約束 " + owner + "." + m.Name() + " " + at
}

func (ix *index) contracts(out *sheet) {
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
				if doc := ix.methods[m]; m.Name() == t.Name() && doc != nil {
					out.add(contractTitle(tn.Name(), m, ix.at(m.Pos())), doc.Doc.Text()+ix.show(doc))
				}
			}
		}
	}
}

func (ix *index) callersOf(out *sheet) {
	for _, t := range ix.touched {
		for _, c := range ix.callers[t] {
			ix.addCaller(out, "呼び出し元 ", c, t)
		}
	}
}

// usersThroughPort は、変えたメソッドを port の interface 越しに使うユースケースを足す。
func (ix *index) usersThroughPort(out *sheet) {
	methods := make([]*types.Func, 0, len(ix.methods))
	for o := range ix.methods {
		if m, ok := o.(*types.Func); ok {
			methods = append(methods, m)
		}
	}
	slices.SortFunc(methods, func(a, b *types.Func) int { return int(a.Pos()) - int(b.Pos()) })
	for _, t := range ix.touched {
		if t.Signature().Recv() == nil {
			continue
		}
		for _, m := range methods {
			if m.Name() != t.Name() || !out.seen[contractTitle(ix.owner(m), m, ix.at(m.Pos()))] {
				continue
			}
			for _, c := range ix.callers[m] {
				if c != nil && strings.Contains(c.Pkg().Path(), "/core/usecase") {
					ix.addCaller(out, "port 越しに使う側 ", c, t)
				}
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

func (ix *index) owner(m *types.Func) string {
	for _, tn := range ix.ports {
		if it, ok := tn.Type().Underlying().(*types.Interface); ok {
			for own := range it.Methods() {
				if own == m {
					return tn.Name()
				}
			}
		}
	}
	return ""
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
