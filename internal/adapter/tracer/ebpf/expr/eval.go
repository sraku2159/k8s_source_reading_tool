package expr

import (
	"go/token"
	"strconv"
)

// vtype は評価のツリーの値の型。
type vtype uint8

const (
	vInt     vtype = iota + 1 // 整数（符号の有無とバイト数は葉が持つ）
	vBool                     // 真偽値
	vString                   // 文字列
	vNil                      // 定数の nil
	vNilable                  // nil と比べられる値（ポインタ、スライス、interface）。値として取り出せない
)

func (t vtype) String() string {
	return [...]string{"?", "integer", "boolean", "string", "nil", "pointer, slice or interface"}[t]
}

// node は評価のツリーのノード。op が 0 なら葉で、konst なら k が定数、そうでなければ leaf が読む手順の結果の場所。
type node struct {
	op   token.Token
	l, r *node
	vt   vtype

	konst  bool
	k      value
	leaf   leafRef
	size   int64 // 整数と真偽値のバイト数（0 なら定数）
	signed bool
	guards []guard
}

// value は評価した値。ok が false なら読めない値。整数は i に入れ、unsigned なら uint64 として読む。
type value struct {
	ok       bool
	i        int64
	unsigned bool
	b        bool
	s        string
}

// Eval は、読む手順の結果 f の上で、条件と取り出す式を評価する。条件を満たさないか、条件の値を読めないときは
// match が false。取り出した値の文字列は 0008 の「取り出した値の文字列」の決まりに従う（文字列は引用符なし、
// 整数は10進、真偽値は true か false、読めない値は空）。bias は、対象のプロセスが読み込まれた位置と、
// バイナリのアドレスの差（位置に依存しないビルドでなければ 0）。
func (p *Program) Eval(f Frame, bias uint64) (match bool, extracted []string) {
	if p.cond != nil {
		v := p.cond.eval(f, bias)
		if !v.ok || !v.b {
			return false, nil
		}
	}
	extracted = make([]string, len(p.extract))
	for i, n := range p.extract {
		extracted[i] = format(n.vt, n.eval(f, bias))
	}
	return true, extracted
}

// Goroutine は、観測した goroutine の ID を返す。読めなければ ok が false。
func (p *Program) Goroutine(f Frame) (id int64, ok bool) {
	if p.goid == nil {
		return 0, false
	}
	v := p.goid.eval(f, 0)
	return v.i, v.ok
}

func format(t vtype, v value) string {
	switch {
	case !v.ok:
		return ""
	case t == vString:
		return v.s
	case t == vBool:
		return strconv.FormatBool(v.b)
	case v.unsigned:
		return strconv.FormatUint(uint64(v.i), 10)
	}
	return strconv.FormatInt(v.i, 10)
}

func (n *node) eval(f Frame, bias uint64) value {
	if n.op == 0 {
		return n.leafValue(f, bias)
	}
	l := n.l.eval(f, bias)
	switch n.op {
	case token.LAND, token.LOR:
		// Go と同じく、左で決まれば右は見ない。読めない値はどちらにしても読めない。
		if !l.ok || (n.op == token.LAND) != l.b {
			return l
		}
		return n.r.eval(f, bias)
	}
	r := n.r.eval(f, bias)
	if !l.ok || !r.ok {
		return value{}
	}
	switch n.op {
	case token.ADD:
		return value{ok: true, i: l.i + r.i, unsigned: l.unsigned && r.unsigned}
	case token.SUB:
		return value{ok: true, i: l.i - r.i, unsigned: l.unsigned && r.unsigned}
	}
	c := compare(n.l.vt, l, r)
	var b bool
	switch n.op {
	case token.EQL:
		b = c == 0
	case token.NEQ:
		b = c != 0
	case token.LSS:
		b = c < 0
	case token.LEQ:
		b = c <= 0
	case token.GTR:
		b = c > 0
	case token.GEQ:
		b = c >= 0
	}
	return value{ok: true, b: b}
}

// compare は同じ型の2つの値を比べる。nil と比べるときは、ポインタの値（i）が 0 かを見る。
func compare(t vtype, l, r value) int {
	switch t {
	case vString:
		return cmp3(l.s < r.s, l.s > r.s)
	case vBool:
		return cmp3(false, l.b != r.b)
	case vInt:
		switch {
		case l.unsigned && r.unsigned:
			return cmp3(uint64(l.i) < uint64(r.i), uint64(l.i) > uint64(r.i))
		case l.unsigned && l.i < 0: // 2^63 以上の符号なしの数
			return 1
		case r.unsigned && r.i < 0:
			return -1
		}
	}
	return cmp3(l.i < r.i, l.i > r.i)
}

func cmp3(less, greater bool) int {
	switch {
	case less:
		return -1
	case greater:
		return 1
	}
	return 0
}

func (n *node) leafValue(f Frame, bias uint64) value {
	if n.konst {
		return n.k
	}
	for _, g := range n.guards {
		if s := slot(f, g.slot); !s.OK || s.V != g.want+bias {
			return value{}
		}
	}
	if n.leaf.none {
		return value{}
	}
	if n.vt == vString {
		if int(n.leaf.slot) >= len(f.Strings) || f.Strings[n.leaf.slot] == nil {
			return value{}
		}
		return value{ok: true, s: string(f.Strings[n.leaf.slot])}
	}
	s := slot(f, n.leaf.slot)
	if !s.OK {
		return value{}
	}
	x := s.V
	if n.size < 8 {
		bits := uint(n.size * 8)
		x &= 1<<bits - 1
		if n.signed && x&(1<<(bits-1)) != 0 {
			x |= ^uint64(0) << bits
		}
	}
	switch n.vt {
	case vBool:
		return value{ok: true, b: x != 0}
	case vInt:
		return value{ok: true, i: int64(x), unsigned: !n.signed}
	}
	return value{ok: true, i: int64(x)} // vNilable: nil の定数（i = 0）と比べる
}

func slot(f Frame, i uint8) Slot {
	if int(i) >= len(f.Slots) {
		return Slot{}
	}
	return f.Slots[i]
}
