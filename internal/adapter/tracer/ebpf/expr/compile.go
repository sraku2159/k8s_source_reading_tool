package expr

import (
	"debug/dwarf"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Program は、1つの観測する箇所の式を、1つの観測するアドレスのために翻訳したもの。Ops をカーネルで実行し、
// その結果（Frame）を Eval でユーザー空間で評価する。
type Program struct {
	Ops        []Op
	NumSlots   int
	NumStrings int

	cond    *node // nil なら常に観測する
	extract []*node
	goid    *node      // 今の goroutine の ID（runtime.curg.goid）。g の型が分からなければ nil
	frame   *framePlan // 観測した関数のフレームの値（0009）。テストの Compile で作ったときは nil
}

// CompileWithValues は、条件と取り出す式を、アドレスで見える変数 vars（宣言の順。同じ名前は後のものが内側）で翻訳し、
// vars の値をイベントに記録する手順も作る（Values で読む）。文法の外の式、見えない名前、ないフィールド、型に
// 合わない演算、上限を超える式は domain.ErrInvalidArgument を包んだエラーで断る。変数がそのアドレスで場所を持たない
// ときは断らず、その値を読めない値にする。値の手順は、条件と取り出す式の残りの上限の中で作り、収まらない変数は
// 読めない値にする（値のために断ることはない）。
func CompileWithValues(b *binfo.Binary, vars []binfo.Var, condition string, extract []string, opts ...ValuesOption) (*Program, error) {
	c, err := compileExprs(b, vars, condition, extract)
	if err != nil {
		return nil, err
	}
	var o valuesOptions
	for _, opt := range opts {
		opt(&o)
	}
	c.frameValues(vars, o.deep)
	return c.p, nil
}

// ValuesOption は、CompileWithValues が値を記録する手順の選び方。
type ValuesOption func(*valuesOptions)

type valuesOptions struct{ deep bool }

// Deep は、ポインタの先をディープコピーする（詳しく記録する関数の観測。deep.go）。
func Deep() ValuesOption { return func(o *valuesOptions) { o.deep = true } }

// compileExprs は、条件と取り出す式を、vars のうち見える変数で翻訳する。Go 1.8 以前のデバッグ情報には変数のスコープがなく、同じ
// 名前の変数がすべて見え、どれがそのアドレスの変数かは分からない（binfo.Unnumbered）。初めの1つで翻訳できないときは、ほかの同じ名前の
// 変数を試し、翻訳できるものが1つだけなら、それを使う（式は、参照先のソースのその行で書いた型に合うはずなので）。2つ以上あれば、
// 決められないので断る。
func compileExprs(b *binfo.Binary, vars []binfo.Var, condition string, extract []string) (*compiler, error) {
	if len(extract) > domain.MaxExtractions {
		return nil, invalid("%d extractions, more than %d", len(extract), domain.MaxExtractions)
	}
	scope := scopeOf(vars)
	c, err := compileIn(b, scope, condition, extract)
	if err == nil {
		return c, nil
	}
	var found []*compiler
	for _, v := range vars {
		name, numbered := binfo.Unnumbered(v.Name)
		if !numbered || v.Unassigned {
			continue
		}
		other := maps.Clone(scope)
		other[name] = v
		if c, err := compileIn(b, other, condition, extract); err == nil {
			found = append(found, c)
		}
	}
	switch len(found) {
	case 0:
		return nil, err
	case 1:
		return found[0], nil
	}
	return nil, invalid("%d variables with the same name fit the expressions, and the debug info has no scopes to choose one", len(found))
}

// scopeOf は、式で書く名前から変数への表を作る。同じ名前の変数は、内側のスコープのものを使う。ただし、まだ代入していない変数
// より、値のある変数を使う。
func scopeOf(vars []binfo.Var) map[string]binfo.Var {
	scope := make(map[string]binfo.Var, len(vars))
	for _, v := range vars {
		if outer, ok := scope[v.Name]; ok && v.Unassigned && !outer.Unassigned {
			continue
		}
		scope[v.Name] = v
	}
	return scope
}

func compileIn(b *binfo.Binary, scope map[string]binfo.Var, condition string, extract []string) (*compiler, error) {
	c := &compiler{b: b, vars: scope, p: &Program{}, memo: map[Op]uint8{}}
	if condition != "" {
		if err := domain.ValidateCondition(condition); err != nil {
			return nil, err
		}
		n, err := c.compile(condition)
		if err != nil {
			return nil, fmt.Errorf("condition %q: %w", condition, err)
		}
		if n.vt != vBool {
			return nil, invalid("condition %q is not a boolean", condition)
		}
		c.p.cond = n
	}
	for _, x := range extract {
		if err := domain.ValidateExtraction(x); err != nil {
			return nil, err
		}
		n, err := c.compile(x)
		if err != nil {
			return nil, fmt.Errorf("extraction %q: %w", x, err)
		}
		if n.vt != vInt && n.vt != vBool && n.vt != vString {
			return nil, invalid("extraction %q is not a string, an integer or a boolean", x)
		}
		c.p.extract = append(c.p.extract, n)
	}
	// イベントの goroutine の ID も、同じ手順で読む。読めない対象でも観測はできるので、エラーにしない。
	if n, err := c.compile("runtime.curg.goid"); err == nil && n.vt == vInt {
		c.p.goid = n
	}
	return c, nil
}

func invalid(format string, args ...any) error {
	return fmt.Errorf(format+": %w", append(args, domain.ErrInvalidArgument)...)
}

// unsized は、大きさがデバッグ情報から分からない型 t の値を、式で読もうとしたエラー。
func unsized(t dwarf.Type) error { return invalid("the size of %s is not in the debug information", t) }

type compiler struct {
	b     *binfo.Binary
	vars  map[string]binfo.Var
	p     *Program
	memo  map[Op]uint8 // 同じ命令は1度だけ実行する（Dst を 0 にした命令から、置いた場所へ）
	keys  []Op         // memo に足した順の鍵（取り消すとき用）
	reads int          // 今の道筋のメモリの読み出しの回数
}

// mark は、読む手順の今の長さ。undo で戻す（上限に収まらなかった手順を取り消す）。
type mark struct{ ops, slots, strings, keys int }

func (c *compiler) mark() mark {
	return mark{len(c.p.Ops), c.p.NumSlots, c.p.NumStrings, len(c.keys)}
}

func (c *compiler) undo(m mark) {
	for _, k := range c.keys[m.keys:] {
		delete(c.memo, k)
	}
	c.p.Ops, c.p.NumSlots, c.p.NumStrings, c.keys = c.p.Ops[:m.ops], m.slots, m.strings, c.keys[:m.keys]
}

// emit は命令を足し、結果を置いた場所（OpBytes なら文字列の番号）を返す。
func (c *compiler) emit(o Op) (uint8, error) {
	if o.Code == OpLoad || o.Code == OpBytes {
		if c.reads++; c.reads > MaxReadsPerPath {
			return 0, invalid("a path reads memory more than %d times", MaxReadsPerPath)
		}
	}
	if d, ok := c.memo[o]; ok {
		return d, nil
	}
	if len(c.p.Ops) >= MaxOps {
		return 0, invalid("more than %d read steps", MaxOps)
	}
	key := o
	if o.Code == OpBytes {
		if c.p.NumStrings >= MaxStrings {
			return 0, invalid("more than %d strings", MaxStrings)
		}
		o.Dst = uint8(c.p.NumStrings)
		c.p.NumStrings++
	} else {
		if c.p.NumSlots >= MaxSlots {
			return 0, invalid("more than %d values", MaxSlots)
		}
		o.Dst = uint8(c.p.NumSlots)
		c.p.NumSlots++
	}
	c.p.Ops = append(c.p.Ops, o)
	c.memo[key] = o.Dst
	c.keys = append(c.keys, key)
	return o.Dst, nil
}

func (c *compiler) compile(src string) (*node, error) {
	e, err := parser.ParseExpr(src)
	if err != nil {
		return nil, invalid("%v", err)
	}
	return c.expr(e)
}

// expr は、文法の条件、比較、値、項を、評価のツリーに直す（文法に収まることは domain が確かめてある）。
func (c *compiler) expr(e ast.Expr) (*node, error) {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return c.expr(e.X)
	case *ast.BinaryExpr:
		l, err := c.expr(e.X)
		if err != nil {
			return nil, err
		}
		r, err := c.expr(e.Y)
		if err != nil {
			return nil, err
		}
		vt, err := resultType(e.Op, l.vt, r.vt)
		if err != nil {
			return nil, err
		}
		return &node{op: e.Op, l: l, r: r, vt: vt}, nil
	case *ast.BasicLit:
		return literal(e)
	case *ast.Ident:
		switch e.Name {
		case "true", "false":
			return konst(vBool, value{ok: true, b: e.Name == "true"}), nil
		case "nil":
			return konst(vNil, value{ok: true}), nil
		}
	case *ast.CallExpr:
		return c.term(func() (*node, error) { return c.call(e) })
	}
	return c.term(func() (*node, error) {
		v, err := c.step(e)
		if err != nil {
			return nil, err
		}
		return c.leaf(v)
	})
}

// term は、道筋1本（とその値を読むところ）を翻訳する。メモリの読み出しは道筋ごとに数える。
func (c *compiler) term(f func() (*node, error)) (*node, error) {
	saved := c.reads
	c.reads = 0
	defer func() { c.reads = saved }()
	return f()
}

// resultType は二項演算の型を確かめ、結果の型を返す。
func resultType(op token.Token, l, r vtype) (vtype, error) {
	switch op {
	case token.LAND, token.LOR:
		if l == vBool && r == vBool {
			return vBool, nil
		}
	case token.ADD, token.SUB:
		if l == vInt && r == vInt {
			return vInt, nil
		}
	case token.EQL, token.NEQ:
		if (l == r && l != vNil && l != vNilable) || (l == vNil && r == vNilable) || (l == vNilable && r == vNil) {
			return vBool, nil
		}
	case token.LSS, token.LEQ, token.GTR, token.GEQ:
		if l == r && (l == vInt || l == vString) {
			return vBool, nil
		}
	}
	return 0, invalid("%s cannot be applied to %s and %s", op, l, r)
}

func konst(t vtype, v value) *node { return &node{vt: t, konst: true, k: v} }

func literal(e *ast.BasicLit) (*node, error) {
	switch e.Kind {
	case token.INT:
		if i, err := strconv.ParseInt(e.Value, 0, 64); err == nil {
			return konst(vInt, value{ok: true, i: i}), nil
		}
		if u, err := strconv.ParseUint(e.Value, 0, 64); err == nil {
			return konst(vInt, value{ok: true, i: int64(u), unsigned: true}), nil
		}
	case token.STRING:
		if s, err := strconv.Unquote(e.Value); err == nil {
			return konst(vString, value{ok: true, s: s}), nil
		}
	}
	return nil, invalid("bad literal %s", e.Value)
}

// call は len() と string()。
func (c *compiler) call(e *ast.CallExpr) (*node, error) {
	name := e.Fun.(*ast.Ident).Name
	v, err := c.step(e.Args[0])
	if err != nil {
		return nil, err
	}
	switch k := kindOf(v.t); {
	case name == "len" && (k == kSlice || k == kString):
		n, err := c.word(v, 8, 8)
		return &node{vt: vInt, leaf: n, size: 8, signed: true, guards: v.guards}, err
	case name == "len" && k == kArray:
		return konst(vInt, value{ok: true, i: binfo.Underlying(v.t).(*dwarf.ArrayType).Count}), nil
	case name == "string" && k == kSlice && isByte(elemOf(v.t)):
		s, err := c.bytes(v)
		return &node{vt: vString, leaf: s, guards: v.guards}, err
	}
	return nil, invalid("%s() cannot be applied to %s", name, v.t)
}

// leaf は道筋の値を、評価のツリーの葉ノードに直す。
func (c *compiler) leaf(v val) (*node, error) {
	n := &node{guards: v.guards}
	var err error
	switch kindOf(v.t) {
	case kInt, kUint:
		size, ok := binfo.SizeOf(v.t)
		if !ok {
			return nil, unsized(v.t)
		}
		n.vt, n.size, n.signed = vInt, size, kindOf(v.t) == kInt
		n.leaf, err = c.word(v, 0, n.size)
	case kBool:
		n.vt, n.size = vBool, 1
		n.leaf, err = c.word(v, 0, 1)
	case kString:
		n.vt = vString
		n.leaf, err = c.bytes(v)
	case kPtr, kSlice, kIface, kEface:
		n.vt, n.size = vNilable, 8
		n.leaf, err = c.word(v, 0, 8)
	default:
		return nil, invalid("%s cannot be used as a value", v.t)
	}
	return n, err
}

// part は値の一部。mem ならアドレス Slot[slot]+off のメモリ、そうでなければ Slot[slot] にある値そのもの。
type part struct {
	mem  bool
	slot uint8
	off  int64
	size int64
}

// val は、道筋をたどった途中の値の場所と型。none が真なら、そのアドレスでは読めない値。
type val struct {
	t      dwarf.Type
	parts  []part
	none   bool
	guards []guard
}

// guard は、interface の中身の型の確かめ。Slot[slot] が型の記述子のアドレス want でなければ読めない値にする。
type guard struct {
	slot uint8
	want uint64
}

// leafRef は葉が使う、読む手順の結果の場所。none なら、そのアドレスでは読めない値。
type leafRef struct {
	slot uint8
	none bool
}

// word は値の off バイト目から size バイトの数を読み、置いた場所を返す。
func (c *compiler) word(v val, off, size int64) (leafRef, error) {
	s := c.sub(v, off, size, nil)
	if s.none || len(s.parts) != 1 {
		return leafRef{none: true}, nil
	}
	p := s.parts[0]
	if !p.mem {
		return leafRef{slot: p.slot}, nil
	}
	d, err := c.emit(Op{Code: OpLoad, A: p.slot, Size: uint8(size), Imm: p.off})
	return leafRef{slot: d}, err
}

// bytes は文字列か []byte の中身をコピーし、文字列の番号を返す。
func (c *compiler) bytes(v val) (leafRef, error) {
	ptr, err := c.word(v, 0, 8)
	if err != nil {
		return ptr, err
	}
	n, err := c.word(v, 8, 8)
	if err != nil || ptr.none || n.none {
		return leafRef{none: true}, err
	}
	d, err := c.emit(Op{Code: OpBytes, A: ptr.slot, B: n.slot})
	return leafRef{slot: d}, err
}

// sub は、値の off バイト目から size バイトを、型 t の値として切り出す。
func (c *compiler) sub(v val, off, size int64, t dwarf.Type) val {
	out := val{t: t, none: v.none, guards: v.guards}
	if v.none {
		return out
	}
	pos, covered := int64(0), int64(0)
	for _, p := range v.parts {
		end := pos + p.size
		if lo, hi := max(off, pos), min(off+size, end); lo < hi {
			switch {
			case p.mem:
				out.parts = append(out.parts, part{mem: true, slot: p.slot, off: p.off + lo - pos, size: hi - lo})
			case lo == pos:
				out.parts = append(out.parts, part{slot: p.slot, size: hi - lo})
			default: // レジスタの途中から始まる値（Go のコンパイラは出さない）
				out.none = true
			}
			covered += hi - lo
		}
		pos = end
	}
	if covered != size {
		out.none = true
	}
	return out
}

// deref はポインタの値をたどる。
func (c *compiler) deref(v val) (val, error) {
	elem := binfo.Underlying(v.t).(*dwarf.PtrType).Type
	size, ok := binfo.SizeOf(elem)
	if !ok || size == 0 {
		return val{}, invalid("cannot follow %s", v.t)
	}
	p, err := c.word(v, 0, 8)
	return val{t: elem, parts: []part{{mem: true, slot: p.slot, size: size}}, none: p.none, guards: v.guards}, err
}

// step は 道筋 = 始まり { "." 名前 | "[" 添字 "]" | ".(" 型 ")" } をたどる。
func (c *compiler) step(e ast.Expr) (val, error) {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return c.step(e.X)
	case *ast.Ident:
		return c.variable(e.Name)
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok && x.Name == "runtime" && e.Sel.Name == "curg" {
			if _, shadowed := c.vars["runtime"]; !shadowed {
				return c.curg()
			}
		}
		v, err := c.step(e.X)
		if err != nil {
			return v, err
		}
		return c.field(v, e.Sel.Name)
	case *ast.IndexExpr:
		v, err := c.step(e.X)
		if err != nil {
			return v, err
		}
		return c.index(v, e.Index)
	case *ast.TypeAssertExpr:
		v, err := c.step(e.X)
		if err != nil {
			return v, err
		}
		return c.assert(v, typeString(e.Type))
	}
	return val{}, invalid("unsupported path %T", e)
}

func (c *compiler) variable(name string) (val, error) {
	v, ok := c.vars[name]
	if !ok {
		// ヒープに移した変数は、DWARF では "&名前" という、中身を指すポインタの変数になる（Delve も同じ名前で探す）。
		if h, ok := c.vars["&"+name]; ok && kindOf(h.Type) == kPtr {
			p, err := c.load(h)
			if err != nil {
				return p, err
			}
			return c.deref(p)
		}
		return val{}, &domain.RejectError{
			Cause: domain.RejectVariableMissing, Variables: []string{name}, Err: invalid("no variable %s is visible here", name),
		}
	}
	return c.load(v)
}

// load は、変数の場所から値を読む命令を出す。
func (c *compiler) load(v binfo.Var) (val, error) {
	out := val{t: v.Type}
	if v.LocErr != nil {
		out.none = true
		return out, nil
	}
	whole, sized := binfo.SizeOf(v.Type)
	for _, p := range v.Loc.Pieces {
		size := int64(p.Size)
		if size == 0 {
			if !sized {
				return val{t: v.Type, none: true}, nil
			}
			size = whole
		}
		code := OpAddr
		if p.InReg {
			code = OpReg
		}
		d, err := c.emit(Op{Code: code, A: uint8(p.Reg), Imm: p.Offset})
		if err != nil {
			return out, err
		}
		out.parts = append(out.parts, part{mem: !p.InReg, slot: d, size: size})
	}
	return out, nil
}

// curg は今の goroutine（runtime.g へのポインタ）。Go の ABIInternal の関数では、g はいつも決まったレジスタにある。
func (c *compiler) curg() (val, error) {
	g, err := c.b.Type("runtime.g")
	if err != nil {
		return val{}, invalid("runtime.curg: %v", err)
	}
	r, err := c.b.GoroutineRegister()
	if err != nil {
		return val{}, invalid("runtime.curg: %v", err)
	}
	d, err := c.emit(Op{Code: OpReg, A: r})
	t := &dwarf.PtrType{CommonType: dwarf.CommonType{ByteSize: 8, Name: "*runtime.g"}, Type: g}
	return val{t: t, parts: []part{{slot: d, size: 8}}}, err
}

func (c *compiler) field(v val, name string) (val, error) {
	if kindOf(v.t) == kPtr {
		var err error
		if v, err = c.deref(v); err != nil {
			return v, err
		}
	}
	if kindOf(v.t) != kStruct {
		return val{}, invalid("%s has no field %s", v.t, name)
	}
	f, err := binfo.FieldOf(v.t, name)
	if err != nil {
		return val{}, invalid("%v", err)
	}
	size, ok := binfo.SizeOf(f.Type)
	if !ok {
		return val{}, unsized(f.Type)
	}
	return c.sub(v, f.Offset, size, f.Type), nil
}

func (c *compiler) index(v val, ix ast.Expr) (val, error) {
	i, err := c.indexValue(ix)
	if err != nil {
		return val{}, err
	}
	var base, n leafRef
	var off int64
	elem := elemOf(v.t)
	switch kindOf(v.t) {
	case kSlice, kString:
		if base, err = c.word(v, 0, 8); err == nil {
			n, err = c.word(v, 8, 8)
		}
	case kArray:
		size, ok := binfo.SizeOf(v.t)
		if !ok {
			return val{}, unsized(v.t)
		}
		s := c.sub(v, 0, size, v.t)
		if s.none || len(s.parts) != 1 || !s.parts[0].mem {
			base.none = true
		} else {
			base.slot, off = s.parts[0].slot, s.parts[0].off
		}
		var d uint8
		d, err = c.emit(Op{Code: OpConst, Imm: binfo.Underlying(v.t).(*dwarf.ArrayType).Count})
		n.slot = d
	default:
		return val{}, invalid("%s cannot be indexed", v.t)
	}
	if err != nil {
		return val{}, err
	}
	out := val{t: elem, none: base.none || n.none || i.leaf.none, guards: append(v.guards, i.guards...)}
	if out.none {
		return out, nil
	}
	size, ok := binfo.SizeOf(elem)
	if !ok {
		return val{}, unsized(elem)
	}
	d, err := c.emit(Op{Code: OpIndex, A: base.slot, B: i.leaf.slot, C: n.slot, Imm: size})
	out.parts = []part{{mem: true, slot: d, off: off, size: size}}
	return out, err
}

// indexValue は添字（整数の定数か、整数の道筋）。
func (c *compiler) indexValue(ix ast.Expr) (*node, error) {
	if l, ok := ix.(*ast.BasicLit); ok {
		i, err := strconv.ParseInt(l.Value, 0, 64)
		if err != nil || i < 0 {
			return nil, invalid("bad index %s", l.Value)
		}
		d, err := c.emit(Op{Code: OpConst, Imm: i})
		return &node{vt: vInt, leaf: leafRef{slot: d}}, err
	}
	return c.term(func() (*node, error) {
		v, err := c.step(ix)
		if err != nil {
			return nil, err
		}
		if k := kindOf(v.t); k != kInt && k != kUint {
			return nil, invalid("index %s is not an integer", v.t)
		}
		if n, _ := binfo.SizeOf(v.t); n != 8 {
			return nil, invalid("index of type %s: only 8-byte integers are supported", v.t)
		}
		return c.leaf(v)
	})
}

// assert は .(型)。interface の中身を型 name として読み、型が合うかの確かめを guards に足す。
func (c *compiler) assert(v val, name string) (val, error) {
	want, t, err := c.b.RuntimeType(name)
	if err != nil {
		return val{}, invalid("type %s: %v", name, err)
	}
	var typ leafRef
	switch kindOf(v.t) {
	case kEface:
		typ, err = c.word(v, 0, 8)
	case kIface:
		var tab leafRef
		var off int64
		if tab, err = c.word(v, 0, 8); err == nil {
			off, err = c.itabTypeOffset()
		}
		if err == nil && !tab.none {
			var d uint8
			d, err = c.emit(Op{Code: OpLoad, A: tab.slot, Size: 8, Imm: off})
			typ = leafRef{slot: d}
		} else {
			typ.none = true
		}
	default:
		return val{}, invalid("%s is not an interface", v.t)
	}
	if err != nil {
		return val{}, err
	}
	data, err := c.word(v, 8, 8)
	out := val{t: t, none: typ.none || data.none, guards: append(append([]guard{}, v.guards...), guard{slot: typ.slot, want: want})}
	if direct(c.b, want, t) {
		out.parts = []part{{slot: data.slot, size: 8}}
		return out, err
	}
	size, ok := binfo.SizeOf(t)
	if !ok {
		return val{}, unsized(t)
	}
	out.parts = []part{{mem: true, slot: data.slot, size: size}}
	return out, err
}

// itabTypeOffset は、itab の中の、中身の型の記述子へのポインタの位置。
func (c *compiler) itabTypeOffset() (int64, error) {
	f, err := c.b.RuntimeField(binfo.ItabType)
	if err != nil {
		return 0, invalid("this binary has no itab type")
	}
	return f.Offset, nil
}

func typeString(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return "*" + typeString(e.X)
	case *ast.SelectorExpr:
		return typeString(e.X) + "." + e.Sel.Name
	case *ast.Ident:
		return e.Name
	}
	return fmt.Sprintf("%T", e)
}

// kind は Go の値の種類。DWARF では文字列、スライス、interface も構造体として出るので、名前で見分ける。
type kind int

const (
	kOther kind = iota
	kInt
	kUint
	kBool
	kString
	kSlice
	kPtr
	kIface
	kEface
	kStruct
	kArray
)

func kindOf(t dwarf.Type) kind {
	for td, ok := t.(*dwarf.TypedefType); ok; td, ok = t.(*dwarf.TypedefType) {
		if n := td.Name; strings.HasPrefix(n, "map[") || strings.HasPrefix(n, "chan ") || strings.HasPrefix(n, "func(") {
			return kOther
		}
		t = td.Type
	}
	switch u := t.(type) {
	case *dwarf.IntType:
		return kInt
	case *dwarf.UintType:
		return kUint
	case *dwarf.BoolType:
		return kBool
	case *dwarf.PtrType:
		return kPtr
	case *dwarf.ArrayType:
		return kArray
	case *dwarf.StructType:
		// 型引数のある関数の引数は、形（shape）の型で出る（例: go.shape.string）。形が同じなので同じに読む。
		switch name := strings.TrimPrefix(u.StructName, "go.shape."); {
		case name == "string":
			return kString
		case strings.HasPrefix(name, "[]"):
			return kSlice
		case name == "runtime.iface":
			return kIface
		case name == "runtime.eface":
			return kEface
		}
		return shapeKind(u)
	}
	return kOther
}

// shapeKind は、名前で分からない構造体の種類を、フィールドの並びで決める。名前のある文字列やスライスの型
// （type UID string、type Names []string など）は、DWARF では名前がその型の名前の構造体になり、フィールドの並びだけが
// string や []T と同じになる（Go のコンパイラは DW_AT_go_kind を付けるが、debug/dwarf の型からは見えない）。
func shapeKind(u *dwarf.StructType) kind {
	switch {
	case fieldsNamed(u, "str", "len"):
		if p, ok := u.Field[0].Type.(*dwarf.PtrType); ok && isByte(p.Type) {
			return kString
		}
	case fieldsNamed(u, "array", "len", "cap"):
		if _, ok := u.Field[0].Type.(*dwarf.PtrType); ok {
			return kSlice
		}
	}
	return kStruct
}

// fieldsNamed は、u のフィールドの名前がちょうど names の並びか。
func fieldsNamed(u *dwarf.StructType, names ...string) bool {
	if len(u.Field) != len(names) {
		return false
	}
	for i, f := range u.Field {
		if f.Name != names[i] {
			return false
		}
	}
	return true
}

// elemOf は、スライス、配列、文字列の要素の型。
func elemOf(t dwarf.Type) dwarf.Type {
	switch u := binfo.Underlying(t).(type) {
	case *dwarf.ArrayType:
		return u.Type
	case *dwarf.StructType:
		if kindOf(t) == kString {
			return &dwarf.UintType{BasicType: dwarf.BasicType{CommonType: dwarf.CommonType{ByteSize: 1, Name: "uint8"}}}
		}
		if f, err := binfo.FieldOf(u, "array"); err == nil {
			if p, ok := f.Type.(*dwarf.PtrType); ok {
				return p.Type
			}
		}
	}
	return nil
}

func isByte(t dwarf.Type) bool {
	n, _ := binfo.SizeOf(t)
	return n == 1 && kindOf(t) == kUint
}

// direct は、型の記述子のアドレスが addr の型 t が、interface の data に値を直接置く型か。バイナリの中の記述子から
// 決め（binfo.Binary.DirectInterface）、分からなければ型の形から決める。
func direct(b *binfo.Binary, addr uint64, t dwarf.Type) bool {
	if d, ok := b.DirectInterface(addr); ok {
		return d
	}
	return directShape(t)
}

// directShape は、t がポインタの形の型か。Go 1.25 までのコンパイラは、この形の型だけを interface の data に
// そのまま置く（https://github.com/golang/go/blob/go1.25.0/src/cmd/compile/internal/types/type.go?plain=1#L1859）。
func directShape(t dwarf.Type) bool {
	switch u := binfo.Underlying(t).(type) {
	case *dwarf.PtrType, *dwarf.FuncType:
		return true
	case *dwarf.StructType:
		return kindOf(t) == kStruct && len(u.Field) == 1 && directShape(u.Field[0].Type)
	case *dwarf.ArrayType:
		return u.Count == 1 && directShape(u.Type)
	}
	return false
}
