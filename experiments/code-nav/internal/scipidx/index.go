// Package scipidx は SCIP の索引を読み込み、定義、参照、実装、呼び出し元の問い合わせに答える。
package scipidx

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/scip-code/scip/bindings/go/scip"
)

const none = -1

type occ struct {
	sym       int32
	line      int32
	startCol  int32
	endLine   int32
	endCol    int32
	def       bool
	encStart  int32 // 囲んでいる構文の範囲（なければ none）
	encEnd    int32
	encEndCol int32
}

type document struct {
	path string
	occs []occ // 位置の順
}

type ref struct {
	doc int32
	occ int32
}

// Index は読み込んだ索引である。
type Index struct {
	symbols map[string]int32
	names   []string
	docs    []document
	byPath  map[string]int32
	defs    map[int32][]ref
	refs    map[int32][]ref
	// implementers は、interface（またはそのメソッド）から、それを実装するシンボルへの対応。
	implementers map[int32][]int32
	// Stats は読み込んだ量である。
	Stats Stats
}

// Stats は索引の大きさの目安である。
type Stats struct {
	Documents     int
	Symbols       int
	Occurrences   int
	WithEnclosing int // enclosing_range を持つ定義の出現の数
	Relationships int
}

func (x *Index) intern(s string) int32 {
	if id, ok := x.symbols[s]; ok {
		return id
	}
	id := int32(len(x.names))
	x.symbols[s] = id
	x.names = append(x.names, s)
	return id
}

// Load は r から SCIP の索引を読み込む。
func Load(ctx context.Context, r io.Reader) (*Index, error) {
	x := &Index{
		symbols:      map[string]int32{},
		byPath:       map[string]int32{},
		defs:         map[int32][]ref{},
		refs:         map[int32][]ref{},
		implementers: map[int32][]int32{},
	}
	addRels := func(si *scip.SymbolInformation) {
		for _, rel := range si.Relationships {
			if rel.IsImplementation {
				from := x.intern(si.Symbol)
				to := x.intern(rel.Symbol)
				x.implementers[to] = append(x.implementers[to], from)
				x.Stats.Relationships++
			}
		}
	}
	v := scip.IndexVisitor{
		VisitDocument: func(_ context.Context, d *scip.Document) error {
			di := int32(len(x.docs))
			doc := document{path: d.RelativePath, occs: make([]occ, 0, len(d.Occurrences))}
			for _, o := range d.Occurrences {
				if o.Symbol == "" || strings.HasPrefix(o.Symbol, "local ") {
					continue
				}
				r, ok := o.SourceRange()
				if !ok {
					continue
				}
				oc := occ{
					sym:      x.intern(o.Symbol),
					line:     r.Start.Line,
					startCol: r.Start.Character,
					endLine:  r.End.Line,
					endCol:   r.End.Character,
					def:      o.SymbolRoles&int32(scip.SymbolRole_Definition) != 0,
					encStart: none, encEnd: none,
				}
				if er, ok := o.EnclosingSourceRange(); ok {
					oc.encStart, oc.encEnd, oc.encEndCol = er.Start.Line, er.End.Line, er.End.Character
					if oc.def {
						x.Stats.WithEnclosing++
					}
				}
				doc.occs = append(doc.occs, oc)
			}
			slices.SortFunc(doc.occs, func(a, b occ) int {
				if a.line != b.line {
					return int(a.line - b.line)
				}
				return int(a.startCol - b.startCol)
			})
			for i, oc := range doc.occs {
				rf := ref{di, int32(i)}
				if oc.def {
					x.defs[oc.sym] = append(x.defs[oc.sym], rf)
				} else {
					x.refs[oc.sym] = append(x.refs[oc.sym], rf)
				}
			}
			for _, si := range d.Symbols {
				addRels(si)
			}
			x.Stats.Occurrences += len(doc.occs)
			x.byPath[doc.path] = di
			x.docs = append(x.docs, doc)
			return nil
		},
		VisitExternalSymbol: func(_ context.Context, si *scip.SymbolInformation) error {
			addRels(si)
			return nil
		},
	}
	if err := v.ParseStreaming(ctx, r); err != nil {
		return nil, err
	}
	x.Stats.Documents = len(x.docs)
	x.Stats.Symbols = len(x.names)
	return x, nil
}

// Loc は "パス:行"（1始まり）である。
type Loc = string

func (x *Index) loc(rf ref) Loc {
	d := x.docs[rf.doc]
	return fmt.Sprintf("%s:%d", d.path, d.occs[rf.occ].line+1)
}

// SymbolAt は、path の line 行 col 列（1始まり）にあるシンボルを返す。
func (x *Index) SymbolAt(path string, line, col int) (string, bool) {
	di, ok := x.byPath[path]
	if !ok {
		return "", false
	}
	l, c := int32(line-1), int32(col-1)
	for _, o := range x.docs[di].occs {
		if o.line == l && o.startCol <= c && c < o.endCol {
			return x.names[o.sym], true
		}
	}
	return "", false
}

func (x *Index) locs(rs []ref) []Loc {
	out := make([]Loc, 0, len(rs))
	for _, r := range rs {
		out = append(out, x.loc(r))
	}
	return out
}

// Definition はシンボルの定義の位置を返す。
func (x *Index) Definition(sym string) []Loc {
	return x.locs(x.defs[x.symbols[sym]])
}

// References はシンボルの参照の位置（定義を除く）を返す。
func (x *Index) References(sym string) []Loc {
	return x.locs(x.refs[x.symbols[sym]])
}

// Implementations は、interface かそのメソッドを実装するシンボルの定義の位置を返す。
func (x *Index) Implementations(sym string) []Loc {
	id, ok := x.symbols[sym]
	if !ok {
		return nil
	}
	var out []Loc
	for _, impl := range x.implementers[id] {
		out = append(out, x.locs(x.defs[impl])...)
	}
	return out
}

// IsCallable は、SCIP のシンボルが関数かメソッドを表すかを返す（記述子が "()." で終わる）。
func IsCallable(sym string) bool { return strings.HasSuffix(sym, ").") }

// Caller は呼び出し元の関数と、参照の位置である。
type Caller struct {
	Func string
	At   Loc
}

// IncomingCalls は、シンボルの参照を、それを囲む関数かメソッドの定義に対応づけて返す。
// 囲む関数は、定義の出現の enclosing_range で決める。enclosing_range がない索引では、
// 同じファイルで参照より前にある最後の関数の定義を囲む関数とみなす。
func (x *Index) IncomingCalls(sym string) []Caller {
	var out []Caller
	for _, r := range x.refs[x.symbols[sym]] {
		d := x.docs[r.doc]
		at := d.occs[r.occ]
		caller := ""
		for i := int(r.occ) - 1; i >= 0; i-- {
			o := d.occs[i]
			if !o.def || !IsCallable(x.names[o.sym]) {
				continue
			}
			if o.encStart == none || (o.encStart <= at.line && at.line <= o.encEnd) {
				caller = x.names[o.sym]
				break
			}
		}
		out = append(out, Caller{Func: caller, At: x.loc(r)})
	}
	return out
}
