package golocals

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"testing"
)

const source = `package p

func f(n int) {
	a := n
	if b := a; b > 0 {
		c, _ := b, a
		_ = c
	}
	for i, x := range []int{a} {
		var y, x int
		_, _, _ = i, x, y
	}
	g := func() {
		hidden := a
		_ = hidden
	}
	c, a := 1, 2 // a は代入
	n, d := c, a // n は引数への代入
	g()
	_, _ = d, n
	e := max(
		n,
		d)
	_ = e
}
`

func TestIn(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	fd := f.Decls[0].(*ast.FuncDecl)
	locals := In(fset, fd.Type, fd.Body)
	for line, want := range map[int][]string{
		4:  nil, // 宣言と同じ行では、まだ値がない
		5:  {"a"},
		6:  {"a", "b"},
		7:  {"a", "b", "c"},
		9:  {"a"},
		11: {"a", "i", "x", "y", "x"},
		17: {"a", "g"},
		20: {"a", "g", "c", "d"},
		23: {"a", "g", "c", "d"}, // e の代入は終わっていない
		24: {"a", "g", "c", "d", "e"},
	} {
		var got []string
		for _, l := range locals {
			if l.VisibleAt(line) {
				got = append(got, l.Name)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("line %d: %v are visible, want %v", line, got, want)
		}
	}
}

func TestCaptured(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]bool
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok {
			got = Captured(f.Decls[0], lit)
		}
		return true
	})
	if want := map[string]bool{"a": true}; !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
