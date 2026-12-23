// Package golocals は、Go のソースから、関数のローカル変数を宣言した行と、見える範囲を読む。観測する箇所の一覧
// （internal/adapter/probecatalog）と、デバッグ情報に宣言の行がないバイナリの記録（internal/adapter/tracer/ebpf）が共有する。
package golocals

import (
	"go/ast"
	"go/token"
)

// Local は、ローカル変数の宣言1つ。行は1から数える。
type Local struct {
	Name string
	// Line は変数の名前がある行。End は、宣言の文の最後の行（range では、range の右の式の最後の行）。複数の行にまたがる文では、
	// End の行を過ぎるまで代入が終わらない。
	Line, End int
	// From と To は、宣言が見えるスコープ（ブロック、if、for、case など）の最初と最後の行。
	From, To int
}

// Covers は、line 行がスコープの中にあるか。
func (l Local) Covers(line int) bool { return l.From <= line && line <= l.To }

// VisibleAt は、line 行の最初で、宣言した変数に値があるか。宣言の文の行では、まだ代入していないので false。
func (l Local) VisibleAt(line int) bool { return l.End < line && l.Covers(line) }

// In は、型 typ の関数の本体 body で宣言しているローカル変数を、宣言の順に返す。短い変数の宣言（:=）、var、range の変数を
// 数える。中の関数リテラルは別の関数なので、その中の宣言は入れない。純粋な関数。
func In(fset *token.FileSet, typ *ast.FuncType, body *ast.BlockStmt) []Local {
	var out []Local
	var stack []ast.Node
	// known は、スコープごとの、もう宣言した名前。:= の左の名前が同じスコープにあれば、新しい変数ではなく代入になる
	// （https://go.dev/ref/spec#Short_variable_declarations）。引数と戻り値は、本体と同じスコープにある。
	type key struct {
		scope ast.Node
		name  string
	}
	known := map[key]bool{}
	for _, fields := range []*ast.FieldList{typ.Params, typ.Results} {
		if fields == nil {
			continue
		}
		for _, f := range fields.List {
			for _, id := range f.Names {
				known[key{body, id.Name}] = true
			}
		}
	}
	declare := func(scope ast.Node, end token.Pos, exprs ...ast.Expr) {
		if scope == nil {
			return
		}
		from, to := fset.Position(scope.Pos()).Line, fset.Position(scope.End()).Line
		for _, e := range exprs {
			if id, ok := e.(*ast.Ident); ok && id.Name != "_" && !known[key{scope, id.Name}] {
				known[key{scope, id.Name}] = true
				out = append(out, Local{Name: id.Name, Line: fset.Position(id.Pos()).Line, End: fset.Position(end).Line, From: from, To: to})
			}
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch v := n.(type) {
		case nil:
			stack = stack[:len(stack)-1]
			return true
		case *ast.FuncLit:
			return false
		case *ast.AssignStmt:
			if v.Tok == token.DEFINE {
				declare(enclosing(stack), v.End(), v.Lhs...)
			}
		case *ast.ValueSpec:
			for _, id := range v.Names {
				declare(enclosing(stack), v.End(), id)
			}
		case *ast.RangeStmt:
			if v.Tok == token.DEFINE {
				declare(v, v.X.End(), v.Key, v.Value)
			}
		}
		stack = append(stack, n)
		return true
	})
	return out
}

// Captured は、関数リテラル lit が、外側の関数 outer から受け取る変数（引数と戻り値を含む）の名前を返す。純粋な関数。
// file は、名前の解決をして（parser.SkipObjectResolution を付けずに）読んだものを使う。型は調べないので、構造体のリテラルの
// フィールドの名前が外側の変数と同じなら、その名前も返す。
func Captured(outer ast.Node, lit *ast.FuncLit) map[string]bool {
	out := map[string]bool{}
	inside := func(n ast.Node, p token.Pos) bool { return n.Pos() <= p && p < n.End() }
	ast.Inspect(lit.Body, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Obj != nil && id.Obj.Kind == ast.Var {
			if at := id.Obj.Pos(); inside(outer, at) && !inside(lit, at) {
				out[id.Name] = true
			}
		}
		return true
	})
	return out
}

// enclosing は、外から内の順のノードの並び stack のうち、いちばん内側のスコープを返す。なければ nil。
func enclosing(stack []ast.Node) ast.Node {
	for i := len(stack) - 1; i >= 0; i-- {
		switch stack[i].(type) {
		case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause, *ast.IfStmt, *ast.ForStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt:
			return stack[i]
		}
	}
	return nil
}
