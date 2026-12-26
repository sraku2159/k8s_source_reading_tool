package domain

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"strings"
)

// MaxExtractions は、1つの観測する箇所に書ける取り出す式の数の上限。eBPF の追跡が1回の観測で読める量に合わせる
// （docs/decisions/0008-probe-expressions.md の「上限」）。
const MaxExtractions = 16

// ValidateExprs は、Condition と Extract の式が観測の式の文法（api/expr/v1/grammar.ebnf）に収まるか、取り出す式が MaxExtractions 個以下かを確かめる。収まらないときは ErrInvalidArgument を
// 包んだエラーを返す。見るのは構文だけで、名前がその位置で見えるか、型に合うかは追跡の実装が確かめる。
func (p Probe) ValidateExprs() error {
	if len(p.Extract) > MaxExtractions {
		return fmt.Errorf("probe %q: %d extractions, more than %d: %w", p.ID, len(p.Extract), MaxExtractions, ErrInvalidArgument)
	}
	if err := ValidateCondition(p.Condition); err != nil {
		return fmt.Errorf("probe %q: condition: %w", p.ID, err)
	}
	for _, x := range p.Extract {
		if err := ValidateExtraction(x.Expr); err != nil {
			return fmt.Errorf("probe %q: extraction %q: %w", p.ID, x.Name, err)
		}
	}
	return nil
}

// ValidateCondition は、条件の式が文法に収まるかを確かめる。空の式（常に観測する）は収まる。
func ValidateCondition(expr string) error {
	if expr == "" {
		return nil
	}
	e, err := parseExpr(expr)
	if err != nil {
		return err
	}
	return checkExpr(expr, condition(e))
}

// ValidateExtraction は、取り出す式が文法に収まるかを確かめる。空の式は収まらない。
func ValidateExtraction(expr string) error {
	e, err := parseExpr(expr)
	if err != nil {
		return err
	}
	return checkExpr(expr, value(e))
}

// parseExpr は、式を Go の式の構文で読む。文法は Go の式の構文の部分集合だが、Go の構文はコメントと改行を受け付け、
// 改行の位置で結果も変わる（行の終わりに ; を補う）。ほかの言語でも同じ結果にするため、文法はどちらも書けないとし、
// 読む前に断る（api/expr/v1/grammar.ebnf の「字句」）。
func parseExpr(expr string) (ast.Expr, error) {
	if err := checkLexical(expr); err != nil {
		return nil, err
	}
	e, err := parser.ParseExpr(expr)
	if err != nil {
		return nil, fmt.Errorf("expression %q does not parse: %v: %w", expr, err, ErrInvalidArgument)
	}
	return e, nil
}

// checkLexical は、式が改行、復帰、コメントを含まないかを確かめる。字句のエラーは parser.ParseExpr に任せる。
func checkLexical(expr string) error {
	if strings.ContainsAny(expr, "\n\r") {
		return fmt.Errorf("expression %q contains a line break, which the probe expression grammar does not allow (api/expr/v1/grammar.ebnf): %w",
			expr, ErrInvalidArgument)
	}
	src := []byte(expr)
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(src)), src, nil, scanner.ScanComments)
	for {
		_, tok, _ := s.Scan()
		switch tok {
		case token.EOF:
			return nil
		case token.COMMENT:
			return fmt.Errorf("expression %q contains a comment, which the probe expression grammar does not allow (api/expr/v1/grammar.ebnf): %w",
				expr, ErrInvalidArgument)
		}
	}
}

func checkExpr(expr string, bad ast.Node) error {
	if bad == nil {
		return nil
	}
	return fmt.Errorf("expression %q uses %s, which the probe expression grammar does not allow (api/expr/v1/grammar.ebnf): %w",
		expr, describe(bad), ErrInvalidArgument)
}

// 以下の関数は、文法の規則ごとに、文法に収まらない最初の部分を返す。収まれば nil を返す。

// condition は 条件 = 比較 | 条件 "&&" 条件 | 条件 "||" 条件 | "(" 条件 ")"
func condition(e ast.Expr) ast.Node {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return condition(e.X)
	case *ast.BinaryExpr:
		switch e.Op {
		case token.LAND, token.LOR:
			return first(condition(e.X), condition(e.Y))
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return first(value(e.X), value(e.Y))
		}
	}
	return value(e)
}

// value は 値 = 項 | 値 ("+" | "-") 項
func value(e ast.Expr) ast.Node {
	if b, ok := e.(*ast.BinaryExpr); ok {
		if b.Op != token.ADD && b.Op != token.SUB {
			return b
		}
		return first(value(b.X), term(b.Y))
	}
	return term(e)
}

// term は 項 = 道筋 | "len(" 道筋 ")" | "string(" 道筋 ")" | 定数
func term(e ast.Expr) ast.Node {
	switch e := e.(type) {
	case *ast.CallExpr:
		f, ok := e.Fun.(*ast.Ident)
		if !ok || (f.Name != "len" && f.Name != "string") || len(e.Args) != 1 || e.Ellipsis.IsValid() {
			return e
		}
		return exprPath(e.Args[0])
	case *ast.BasicLit:
		if e.Kind != token.INT && e.Kind != token.STRING {
			return e
		}
		return nil
	case *ast.Ident:
		if constantNames[e.Name] {
			return nil
		}
	}
	return exprPath(e)
}

// constantNames は、定数として書ける名前。道筋の始まりにはならない。
var constantNames = map[string]bool{"true": true, "false": true, "nil": true}

// reservedNames は、道筋の始まりにならない名前（定数の名前と、関数として書くもの）。
var reservedNames = map[string]bool{"true": true, "false": true, "nil": true, "len": true, "string": true, "_": true}

// exprPath は 道筋 = 始まり { "." 名前 | "[" 添字 "]" | ".(" 型 ")" }。始まりは変数の名前か runtime.curg で、構文の上では
// どちらも名前から始まる。変数の添字は、構文の上では map の添字と見分けられないので、追跡の実装が型で断る。
func exprPath(e ast.Expr) ast.Node {
	switch e := e.(type) {
	case *ast.Ident:
		if reservedNames[e.Name] {
			return e
		}
		return nil
	case *ast.SelectorExpr:
		return exprPath(e.X)
	case *ast.IndexExpr:
		return first(exprPath(e.X), index(e.Index))
	case *ast.TypeAssertExpr:
		if e.Type == nil {
			return e // x.(type) は型の switch の中だけ
		}
		return first(exprPath(e.X), typeName(e.Type))
	}
	return e
}

// index は 添字 = 整数の定数 | 道筋
func index(e ast.Expr) ast.Node {
	if l, ok := e.(*ast.BasicLit); ok {
		if l.Kind != token.INT {
			return l
		}
		return nil
	}
	return exprPath(e)
}

// typeName は、型の確かめに書ける型（名前、パッケージの名前.名前、それらへのポインタ）。
func typeName(e ast.Expr) ast.Node {
	switch e := e.(type) {
	case *ast.StarExpr:
		return typeName(e.X)
	case *ast.Ident:
		return nil
	case *ast.SelectorExpr:
		if _, ok := e.X.(*ast.Ident); ok {
			return nil
		}
	}
	return e
}

func first(nodes ...ast.Node) ast.Node {
	for _, n := range nodes {
		if n != nil {
			return n
		}
	}
	return nil
}

// describe は、文法に収まらない部分をエラーの文に入れる短い説明。
func describe(n ast.Node) string {
	switch n := n.(type) {
	case *ast.BinaryExpr:
		return fmt.Sprintf("the operator %s here", n.Op)
	case *ast.UnaryExpr:
		return fmt.Sprintf("the unary operator %s", n.Op)
	case *ast.StarExpr:
		return "a pointer dereference (*)"
	case *ast.CallExpr:
		return "a call other than len() or string()"
	case *ast.SliceExpr:
		return "a slice expression"
	case *ast.BasicLit:
		return fmt.Sprintf("the literal %s", n.Value)
	case *ast.Ident:
		return fmt.Sprintf("the name %q as a value", n.Name)
	case *ast.CompositeLit:
		return "a composite literal"
	case *ast.FuncLit:
		return "a function literal"
	case *ast.TypeAssertExpr:
		return "a type switch"
	case *ast.ParenExpr:
		return "parentheses inside a value"
	default:
		return fmt.Sprintf("%T", n)
	}
}
