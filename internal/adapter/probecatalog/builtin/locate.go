package builtin

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
)

// lineAnchor は、行の定義が指す行を、ソースの中身から探す手がかり。At はその行に含まれる文字列、Before は、その
// 前の行に含まれる文字列（空なら確かめない）。関数の本体の中で、両方を満たす行がちょうど1つあれば、その行を指す。
// 行番号ではなくコードの並びで持つので、関数の外の変更で行がずれたバージョンでも同じ行を指せる（#783）。
type lineAnchor struct {
	At     string
	Before string
}

// 定義を置けなかった理由。errors.Is で見分ける。
var (
	// errFuncNotFound は、関数の宣言がないこと（パッケージかファイルに関数がない）。
	errFuncNotFound = errors.New("function is not declared")
	// errAnchorNotFound は、関数の本体に手がかりを満たす行がないこと。
	errAnchorNotFound = errors.New("no line in the function body matches the anchor")
	// errAnchorAmbiguous は、関数の本体に手がかりを満たす行が2つ以上あること。どれか1つを推測しない。
	errAnchorAmbiguous = errors.New("more than one line in the function body matches the anchor")
	// errVariableMissing は、条件か取り出す式が読む変数が、その位置で見えないこと。
	errVariableMissing = errors.New("an expression reads a variable that is not visible there")
)

// ambiguousError は、手がかりを満たす行が2つ以上あった誤り。errors.Is で errAnchorAmbiguous と見分け、errors.As で
// 候補の行を取り出す。
type ambiguousError struct{ lines []int }

func (e ambiguousError) Error() string {
	return fmt.Sprintf("lines %v: %v", e.lines, errAnchorAmbiguous)
}
func (e ambiguousError) Is(target error) bool { return target == errAnchorAmbiguous }

// variableError は、見えない変数があった誤り。errors.Is で errVariableMissing と見分け、errors.As で名前を取り出す。
type variableError struct{ names []string }

func (e variableError) Error() string        { return fmt.Sprintf("%v: %v", e.names, errVariableMissing) }
func (e variableError) Is(target error) bool { return target == errVariableMissing }

// parsedFile は、読んで構文を解析した Go のファイル。
type parsedFile struct {
	fset  *token.FileSet
	file  *ast.File
	lines []string
}

// parseGo は、Go のソース src の構文を解析する。純粋な関数。
func parseGo(src []byte) (parsedFile, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return parsedFile{}, fmt.Errorf("parse: %w", err)
	}
	return parsedFile{fset: fset, file: f, lines: strings.Split(string(src), "\n")}, nil
}

// funcIn は、f から、レシーバの型 recv（なければ空）の関数 fn の、本体のある宣言を探す。
func (f parsedFile) funcIn(recv, fn string) (*ast.FuncDecl, bool) {
	for _, d := range f.file.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == fn && receiverTypeName(fd) == recv && fd.Body != nil {
			return fd, true
		}
	}
	return nil, false
}

// locateLine は、Go のソース src の、レシーバの型 recv（なければ空）の関数 fn の本体から、a を満たす行を探し、その
// 行番号（1から数える）を返す。満たす行がない、2つ以上ある、関数がないときは、上の理由を包んだ error を返す。
// 純粋な関数。
func locateLine(src []byte, recv, fn string, a lineAnchor) (int, error) {
	f, err := parseGo(src)
	if err != nil {
		return 0, err
	}
	fd, ok := f.funcIn(recv, fn)
	if !ok {
		return 0, errFuncNotFound
	}
	return f.lineIn(fd, a)
}

// lineIn は、f の関数 fd の本体から、a を満たす行を探す。
func (f parsedFile) lineIn(fd *ast.FuncDecl, a lineAnchor) (int, error) {
	first, last := f.fset.Position(fd.Body.Lbrace).Line+1, f.fset.Position(fd.Body.Rbrace).Line-1
	matches := matchingLines(f.lines, first, last, a)
	switch len(matches) {
	case 0:
		return 0, errAnchorNotFound
	case 1:
		return matches[0], nil
	default:
		return 0, ambiguousError{lines: matches}
	}
}

// matchingLines は、lines（ファイルの行）の first 行目から last 行目まで（1から数える）で、a を満たす行の番号を返す。
func matchingLines(lines []string, first, last int, a lineAnchor) []int {
	var out []int
	for n := first; n <= last && n <= len(lines); n++ {
		if !strings.Contains(lines[n-1], a.At) {
			continue
		}
		if a.Before != "" && (n < 2 || !strings.Contains(lines[n-2], a.Before)) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// missingVariables は、exprs（条件と取り出す式）が読む変数のうち、visible にないものを、式に出てくる順に返す。
// 解析できない式は誤りにする。純粋な関数。
func missingVariables(exprs []string, visible []string) ([]string, error) {
	var out []string
	for _, e := range exprs {
		if e == "" {
			continue
		}
		names, err := rootIdents(e)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			if !slices.Contains(visible, n) && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

// visibleAtEntry は、関数の入口で見える名前（レシーバと引数）を返す。withResults なら、名前のある戻り値も足す
// （戻りで見える名前）。
func visibleAtEntry(fd *ast.FuncDecl, withResults bool) []string {
	var out []string
	if fd.Recv != nil {
		out = append(out, fieldNames(fd.Recv)...)
	}
	out = append(out, fieldNames(fd.Type.Params)...)
	if withResults && fd.Type.Results != nil {
		out = append(out, fieldNames(fd.Type.Results)...)
	}
	return out
}

// visibleAtLine は、関数の本体の line 行目で見える名前（レシーバ、引数、名前のある戻り値、その行より前で宣言され、
// その行を囲むスコープにあるローカル変数）を返す。
func (f parsedFile) visibleAtLine(fd *ast.FuncDecl, line int) []string {
	return append(visibleAtEntry(fd, true), localsAt(f.fset, fd, line)...)
}

// localsAt は、関数の本体で line より前の行で宣言され、line を囲むスコープにあるローカル変数の名前を返す。
// 短い変数の宣言（:=）、var、range の変数を数える。関数リテラルの引数は数えない。
func localsAt(fset *token.FileSet, fd *ast.FuncDecl, line int) []string {
	var out []string
	var stack []ast.Node
	declare := func(names []*ast.Ident, scope ast.Node) {
		if scope == nil || fset.Position(scope.Pos()).Line > line || fset.Position(scope.End()).Line < line {
			return
		}
		for _, n := range names {
			if n.Name != "_" && fset.Position(n.Pos()).Line < line {
				out = append(out, n.Name)
			}
		}
	}
	enclosing := func() ast.Node {
		for i := len(stack) - 1; i >= 0; i-- {
			switch stack[i].(type) {
			case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause, *ast.IfStmt, *ast.ForStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt:
				return stack[i]
			}
		}
		return nil
	}
	idents := func(exprs ...ast.Expr) []*ast.Ident {
		var ids []*ast.Ident
		for _, e := range exprs {
			if id, ok := e.(*ast.Ident); ok {
				ids = append(ids, id)
			}
		}
		return ids
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		switch v := n.(type) {
		case *ast.AssignStmt:
			if v.Tok == token.DEFINE {
				declare(idents(v.Lhs...), enclosing())
			}
		case *ast.ValueSpec:
			declare(v.Names, enclosing())
		case *ast.RangeStmt:
			if v.Tok == token.DEFINE {
				declare(idents(v.Key, v.Value), v.Body)
			}
		}
		stack = append(stack, n)
		return true
	})
	return out
}

func fieldNames(fl *ast.FieldList) []string {
	var out []string
	for _, f := range fl.List {
		for _, n := range f.Names {
			out = append(out, n.Name)
		}
	}
	return out
}

// rootIdents は、式が読む変数の名前（セレクタや添字の根元）を返す。組み込みの関数（string、len）、定数（nil、
// true、false）、Delve が読める runtime の変数（runtime.curg）、型アサーションの型は除く。
func rootIdents(expr string) ([]string, error) {
	e, err := parser.ParseExpr(expr)
	if err != nil {
		return nil, fmt.Errorf("expression %q: %w", expr, err)
	}
	var out []string
	var walk func(ast.Expr) error
	walk = func(e ast.Expr) error {
		switch v := e.(type) {
		case *ast.Ident:
			if !slices.Contains([]string{"runtime", "nil", "true", "false"}, v.Name) {
				out = append(out, v.Name)
			}
		case *ast.TypeAssertExpr:
			return walk(v.X)
		case *ast.SelectorExpr:
			return walk(v.X)
		case *ast.IndexExpr:
			return errors.Join(walk(v.X), walk(v.Index))
		case *ast.CallExpr:
			var errs []error
			if id, ok := v.Fun.(*ast.Ident); !ok || (id.Name != "string" && id.Name != "len") {
				errs = append(errs, walk(v.Fun))
			}
			for _, a := range v.Args {
				errs = append(errs, walk(a))
			}
			return errors.Join(errs...)
		case *ast.BinaryExpr:
			return errors.Join(walk(v.X), walk(v.Y))
		case *ast.ParenExpr:
			return walk(v.X)
		case *ast.BasicLit:
		default:
			return fmt.Errorf("expression %q has an unsupported node %T", expr, e)
		}
		return nil
	}
	if err := walk(e); err != nil {
		return nil, err
	}
	return out, nil
}

// hasField は、f に構造体 typ の宣言があり、項目 field（埋め込んだ項目は型の名前）を直接持つかを返す。
func (f parsedFile) hasField(typ, field string) bool {
	for _, d := range f.file.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, sp := range g.Specs {
			ts, ok := sp.(*ast.TypeSpec)
			if !ok || ts.Name.Name != typ {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			return ok && slices.ContainsFunc(st.Fields.List, func(x *ast.Field) bool {
				if len(x.Names) == 0 {
					return typeName(x.Type) == field
				}
				return slices.ContainsFunc(x.Names, func(n *ast.Ident) bool { return n.Name == field })
			})
		}
	}
	return false
}

// embeds は、f に型 typ の宣言があるか（declared）と、それがほかの型を埋め込むか（embedding）を返す。
func (f parsedFile) embeds(typ string) (declared, embedding bool) {
	for _, d := range f.file.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, sp := range g.Specs {
			ts, ok := sp.(*ast.TypeSpec)
			if !ok || ts.Name.Name != typ {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			return true, ok && slices.ContainsFunc(st.Fields.List, func(x *ast.Field) bool { return len(x.Names) == 0 })
		}
	}
	return false, false
}

// receiverTypeName は、メソッドのレシーバの型の名前を返す。ポインタと型引数は外す（*Typed[T] は Typed）。
// 関数ならば空を返す。
func receiverTypeName(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return ""
	}
	return typeName(fd.Recv.List[0].Type)
}

// typeName は、型の式から、ポインタ、型引数、パッケージの名前を外した型の名前を返す。名前のない型なら空を返す。
func typeName(typ ast.Expr) string {
	switch v := typ.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.StarExpr:
		return typeName(v.X)
	case *ast.IndexExpr:
		return typeName(v.X)
	case *ast.IndexListExpr:
		return typeName(v.X)
	case *ast.SelectorExpr:
		return v.Sel.Name
	}
	return ""
}

// splitSymbol は、Delve の関数の名前（例: k8s.io/kubernetes/pkg/controller.RealPodControl.createPods、
// k8s.io/client-go/util/workqueue.(*Typed[string]).Add）を、パッケージのパス、レシーバの型の名前（なければ空）、
// 関数の名前に分ける。分けられない名前なら ok が false。
func splitSymbol(symbol string) (pkg, recv, fn string, ok bool) {
	slash := strings.LastIndex(symbol, "/")
	dot := strings.Index(symbol[slash+1:], ".")
	if dot < 0 {
		return "", "", "", false
	}
	pkg, rest := symbol[:slash+1+dot], symbol[slash+1+dot+1:]
	i := strings.LastIndex(rest, ".")
	if i < 0 {
		return pkg, "", rest, rest != ""
	}
	recv = strings.TrimSuffix(strings.TrimPrefix(rest[:i], "(*"), ")")
	if j := strings.Index(recv, "["); j >= 0 {
		recv = recv[:j]
	}
	return pkg, recv, rest[i+1:], rest[i+1:] != ""
}

// packageDirs は、パッケージのパスを、リポジトリの中のディレクトリの候補に直す（前から順に試す）。Kubernetes の
// リポジトリでは、k8s.io/kubernetes の下はリポジトリの直下、ほかの k8s.io のモジュールは staging/src/k8s.io の下、
// etcd のクライアントは vendor の下。etcd のリポジトリでは、モジュールごとのディレクトリ（server、api、client/v3、
// pkg）。どの候補にもならないパスなら空を返す。純粋な関数。
func packageDirs(pkg string) []string {
	if rest, ok := strings.CutPrefix(pkg, "k8s.io/kubernetes/"); ok {
		return []string{rest}
	}
	if strings.HasPrefix(pkg, "k8s.io/") {
		return []string{"staging/src/" + pkg}
	}
	for _, m := range []struct{ module, dir string }{
		{"go.etcd.io/etcd/server/v3", "server"},
		{"go.etcd.io/etcd/api/v3", "api"},
		{"go.etcd.io/etcd/client/v3", "client/v3"},
		{"go.etcd.io/etcd/pkg/v3", "pkg"},
	} {
		if rest, ok := strings.CutPrefix(pkg, m.module); ok && (rest == "" || rest[0] == '/') {
			return []string{"vendor/" + pkg, m.dir + rest}
		}
	}
	return nil
}

// rootModule は、リポジトリの直下が1つのモジュールだった etcd の、パッケージのパスの頭 path と、直下の go.mod に書いて
// あるモジュールのパス goMod（空なら go.mod がない）。
type rootModule struct{ path, goMod string }

var rootModules = []rootModule{
	{path: "go.etcd.io/etcd", goMod: "go.etcd.io/etcd"}, // 3.4
	{path: "github.com/coreos/etcd"},                    // 3.3 以前
}

// rootModuleDir は、pkg が rootModules のパッケージなら、そのモジュールとリポジトリの中のディレクトリを返す。
// モジュールごとのディレクトリのパッケージ（packageDirs が候補を返すもの）には false を返す。純粋な関数。
func rootModuleDir(pkg string) (rootModule, string, bool) {
	if len(packageDirs(pkg)) > 0 {
		return rootModule{}, "", false
	}
	for _, m := range rootModules {
		if dir, ok := strings.CutPrefix(pkg, m.path+"/"); ok {
			return m, dir, true
		}
	}
	return rootModule{}, "", false
}

// modulePath は、go.mod の中身 b の module の行のパスを返す。なければ空を返す。純粋な関数。
func modulePath(b []byte) string {
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
			return strings.Trim(f[1], `"`)
		}
	}
	return ""
}
