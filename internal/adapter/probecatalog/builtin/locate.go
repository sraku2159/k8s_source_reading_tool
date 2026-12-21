package builtin

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// lineAnchor は、行の定義が指す行を、ソースの中身から探す手がかり。At はその行に含まれる文字列、Before は、その
// 前の行に含まれる文字列（空なら確かめない）。関数の本体の中で、両方を満たす行がちょうど1つあれば、その行を指す。
// 行番号ではなくコードの並びで持つので、関数の外の変更で行がずれたバージョンでも同じ行を指せる（#783）。
type lineAnchor struct {
	At     string
	Before string
}

// 行を探せなかった理由。errors.Is で見分ける。
var (
	// errFuncNotFound は、ファイルに関数の宣言がないこと。
	errFuncNotFound = errors.New("function is not declared in the file")
	// errAnchorNotFound は、関数の本体に手がかりを満たす行がないこと。
	errAnchorNotFound = errors.New("no line in the function body matches the anchor")
	// errAnchorAmbiguous は、関数の本体に手がかりを満たす行が2つ以上あること。どれか1つを推測しない。
	errAnchorAmbiguous = errors.New("more than one line in the function body matches the anchor")
)

// locateLine は、Go のソース src の、レシーバの型 recv（なければ空）の関数 fn の本体から、a を満たす行を探し、その
// 行番号（1から数える）を返す。満たす行がない、2つ以上ある、関数がないときは、上の理由を包んだ error を返す。
// 純粋な関数。
func locateLine(src []byte, recv, fn string, a lineAnchor) (int, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return 0, fmt.Errorf("parse: %w", err)
	}
	fd, ok := findFuncDecl(f, recv, fn)
	if !ok || fd.Body == nil {
		return 0, errFuncNotFound
	}
	first, last := fset.Position(fd.Body.Lbrace).Line+1, fset.Position(fd.Body.Rbrace).Line-1
	matches := matchingLines(strings.Split(string(src), "\n"), first, last, a)
	switch len(matches) {
	case 0:
		return 0, errAnchorNotFound
	case 1:
		return matches[0], nil
	default:
		return 0, ambiguousError{lines: matches}
	}
}

// ambiguousError は、手がかりを満たす行が2つ以上あった誤り。errors.Is で errAnchorAmbiguous と見分け、errors.As で
// 候補の行を取り出す。
type ambiguousError struct{ lines []int }

func (e ambiguousError) Error() string {
	return fmt.Sprintf("lines %v: %v", e.lines, errAnchorAmbiguous)
}
func (e ambiguousError) Is(target error) bool { return target == errAnchorAmbiguous }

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

// findFuncDecl は、f の宣言から、レシーバの型の名前が recv で名前が fn の関数を探す。
func findFuncDecl(f *ast.File, recv, fn string) (*ast.FuncDecl, bool) {
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == fn && receiverTypeName(fd) == recv {
			return fd, true
		}
	}
	return nil, false
}

// receiverTypeName は、メソッドのレシーバの型の名前を返す。ポインタと型引数は外す（*Typed[T] は Typed）。
// 関数ならば空を返す。
func receiverTypeName(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return ""
	}
	typ := fd.Recv.List[0].Type
	if s, ok := typ.(*ast.StarExpr); ok {
		typ = s.X
	}
	switch v := typ.(type) {
	case *ast.IndexExpr:
		typ = v.X
	case *ast.IndexListExpr:
		typ = v.X
	}
	if id, ok := typ.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// splitSymbol は、Delve の関数の名前（例: k8s.io/kubernetes/pkg/controller.RealPodControl.createPods、
// k8s.io/client-go/util/workqueue.(*Typed[string]).Add）を、レシーバの型の名前（なければ空）と関数の名前に分ける。
// 分けられない名前なら ok が false。
func splitSymbol(symbol string) (recv, fn string, ok bool) {
	slash := strings.LastIndex(symbol, "/")
	dot := strings.Index(symbol[slash+1:], ".")
	if dot < 0 {
		return "", "", false
	}
	rest := symbol[slash+1+dot+1:]
	i := strings.LastIndex(rest, ".")
	if i < 0 {
		return "", rest, rest != ""
	}
	recv = strings.TrimSuffix(strings.TrimPrefix(rest[:i], "(*"), ")")
	if j := strings.Index(recv, "["); j >= 0 {
		recv = recv[:j]
	}
	return recv, rest[i+1:], rest[i+1:] != ""
}
