package expr

import (
	"debug/dwarf"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/space"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// フレームの値（docs/decisions/0009-ebpf-frame-values.md の案A）。観測した関数のフレームの変数ごとに、変数そのものの
// バイトと、ポインタを1回たどった先（ポインタの先、文字列とスライスの中身、interface の中の値）のバイトを、それぞれ MaxBytes まで
// カーネルでコピーする。ユーザー空間で DWARF の型に沿ってほどき、domain.Value のツリーにする。

const (
	// maxElems は、スライスと配列で値にする要素の数。Delve の Tracer の MaxArrayValues と同じ。
	maxElems = 16
	// maxDepth は、子を開く階層の数（変数 → フィールド → その中のフィールド）。その先は Text だけにする。
	maxDepth = 3
	// sliceBound は、スライスの中身のバイト数（長さ×要素の大きさ）を OpIndex で掛け算するときの、長さの上限。
	sliceBound = 1 << 40

	reasonNoLocation = "no location at this address (optimized away)"
	reasonNoSize     = "the size of the type is not in the debug information"
	reasonBudget     = "too many values to read at this address"
	reasonMemory     = "could not read memory"
	reasonTruncated  = "beyond the first 512 bytes recorded"
	// reasonDeepTruncated は、ディープコピーしたとき（deep.go）に、コピーしたバイトの先にある部分の理由。
	reasonDeepTruncated = "beyond the bytes recorded"
	// reasonBoundary は、interface の中身の型の大きさが読めず、中身を次の 4 KiB の境目までしかコピーしなかったとき
	// （BytesToBoundary）に、その先にある部分の理由。
	reasonBoundary = "beyond the bytes recorded up to a 4 KiB boundary (the size in the type descriptor could not be read)"
)

type framePlan struct {
	bin  *binfo.Binary
	vars []varPlan
	// deep は、詳しく記録する関数の観測で、ポインタの先をディープコピーしたか（deep.go）。値をほどく階層の数も変える。
	deep bool
	// stackRange は、観測した goroutine のスタックの範囲（runtime.g の stack.lo と stack.hi の 16 バイト）をコピーした
	// 文字列の番号。値の空間を決めるのに使う（docs/experiments/0027-memory-space.md の案B）。
	stackRange leafRef
}

// varPlan は1つの変数を読む手順の結果の場所。reason が空でなければ読めない値。
type varPlan struct {
	name   string
	t      dwarf.Type
	param  bool
	doubt  domain.ValueDoubt
	reason string
	parts  []vpart
	follow bool    // ポインタを1回たどった先をコピーする手順がある
	target leafRef // ポインタを1回たどった先のバイト（文字列の番号）
	typ    leafRef // interface の中身の型の記述子のアドレス
	tsize  leafRef // interface の中身の型の大きさ（記述子から読む）。読めなければ target は境目までコピーしたもの
	elem   leafRef // interface の中身がポインタの形の型のとき、その先のバイト（文字列の番号）
	// where は、変数そのものがある場所。レジスタか、アドレスを置いた場所か、分からないか。
	where varWhere
	// base と count は、ポインタを1回たどった先をたどったときの、ポインタの先のアドレスとスライスの長さを置いた場所（ディープコピーするときに使う）。
	base, count leafRef
	// more は、ディープコピーするときに target の続きをコピーした文字列の番号（MaxBytes ずつ）。kids は、コピーした先の中の
	// ポインタ、文字列、スライスをさらにたどった結果（deep.go）。
	more []leafRef
	kids []*kidPlan
}

// varWhere は、変数そのものがある場所。inReg なら全体がレジスタにあり、そうでなく addr.none でなければ、
// アドレスは Slot[addr.slot]+off。
type varWhere struct {
	inReg bool
	addr  leafRef
	off   int64
}

// vpart は変数そのものの一部。mem ならコピーした文字列の番号、そうでなければレジスタの値を置いた場所。
type vpart struct {
	mem  bool
	idx  uint8
	size int64
}

// frameValues は、vars の値を読む手順を足す。上限に収まらない変数は、その変数の命令を取り消して読めない値にする。
func (c *compiler) frameValues(vars []binfo.Var, deep bool) {
	fp := &framePlan{bin: c.b, deep: deep}
	saved := c.reads
	fp.stackRange = c.planStack()
	for _, v := range vars {
		if hidden(v.Name) || v.Unassigned {
			continue
		}
		vp := varPlan{name: v.Name, t: v.Type, param: v.Param, doubt: v.Doubt}
		if v.LocErr != nil {
			vp.reason = reasonNoLocation
		} else {
			m := c.mark()
			if err := c.planValue(&vp, v); err != nil {
				c.undo(m)
				vp = varPlan{name: vp.name, t: vp.t, param: v.Param, reason: reasonBudget}
			}
		}
		fp.vars = append(fp.vars, vp)
	}
	if deep {
		c.planDeep(fp)
	}
	c.reads = saved
	c.p.frame = fp
}

// hidden は、コンパイラが足した変数か。Delve と同じものを見せない
// （https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/eval.go#L466）。
func hidden(name string) bool {
	return name == ".dict" || name == ".closureptr" || strings.HasPrefix(name, "#yield") || strings.HasPrefix(name, "&#yield")
}

func (c *compiler) planValue(vp *varPlan, v binfo.Var) error {
	c.reads = 0
	x, err := c.load(v)
	if err != nil {
		return err
	}
	// ヒープに移した変数（"&名前"）は、Delve と同じく名前の変数として中身を見せる。
	if strings.HasPrefix(v.Name, "&") && kindOf(v.Type) == kPtr {
		vp.name, vp.t = v.Name[1:], binfo.Underlying(v.Type).(*dwarf.PtrType).Type
		if _, ok := binfo.SizeOf(vp.t); !ok {
			vp.reason = reasonNoSize
			return nil
		}
		if x, err = c.deref(x); err != nil {
			return err
		}
	}
	if x.none {
		vp.reason = reasonNoLocation
		if _, ok := binfo.SizeOf(vp.t); !ok {
			vp.reason = reasonNoSize
		}
		return nil
	}
	vp.where = whereOf(x.parts)
	for _, p := range x.parts {
		if !p.mem {
			vp.parts = append(vp.parts, vpart{idx: p.slot, size: min(p.size, 8)})
			continue
		}
		n, err := c.emit(Op{Code: OpConst, Imm: min(p.size, MaxBytes)})
		if err != nil {
			return err
		}
		s, err := c.emit(Op{Code: OpBytes, A: p.slot, B: n})
		if err != nil {
			return err
		}
		vp.parts = append(vp.parts, vpart{mem: true, idx: s, size: p.size})
	}
	c.reads = 0
	return c.planFollow(vp, x)
}

// planStack は、観測した goroutine のスタックの範囲を読む手順を足す。g の型か g を指すレジスタが分からないか、上限に収まらなければ
// none を返す（そのときスタックの値は空間を決めない）。読むのは、g を指すレジスタが指す先の stack.lo と stack.hi の
// 16 バイトを1回だけで、範囲との比べはユーザー空間でする（カーネルではその瞬間にしか取れないものをコピーするだけにする。
// 0007 の追記）。8 バイトずつ2回読むと、カーネルの時間が読み出し2回ぶん増える（#568 の受入条件）。
func (c *compiler) planStack() leafRef {
	none := leafRef{none: true}
	f, err := c.b.GoroutineField("stack")
	if err != nil {
		return none
	}
	r, err := c.b.GoroutineRegister()
	if err != nil {
		return none
	}
	c.reads = 0
	m := c.mark()
	a, err1 := c.emit(Op{Code: OpAddr, A: r, Imm: f.Offset})
	n, err2 := c.emit(Op{Code: OpConst, Imm: stackRangeBytes})
	s, err3 := c.emit(Op{Code: OpBytes, A: a, B: n})
	c.reads = 0
	if err1 != nil || err2 != nil || err3 != nil {
		c.undo(m)
		return none
	}
	return leafRef{slot: s}
}

// stackRangeBytes は、runtime.g の stack（lo と hi の2つの uintptr）の大きさ。
const stackRangeBytes = 16

// whereOf は、変数そのものの部分の並びから、変数がある場所を決める。先頭がメモリならそのアドレス、すべてレジスタなら
// レジスタ、先頭がレジスタで残りがメモリなら分からない。
func whereOf(parts []part) varWhere {
	if len(parts) == 0 {
		return varWhere{addr: leafRef{none: true}}
	}
	if parts[0].mem {
		return varWhere{addr: leafRef{slot: parts[0].slot}, off: parts[0].off}
	}
	for _, p := range parts {
		if p.mem {
			return varWhere{addr: leafRef{none: true}}
		}
	}
	return varWhere{inReg: true, addr: leafRef{none: true}}
}

// planFollow は、ポインタ、文字列、スライスが指す先を1回だけたどって記録する手順を足す。記録する長さが MaxBytes を超えるときは、MaxBytes で切る。
func (c *compiler) planFollow(vp *varPlan, x val) error {
	var addr, size leafRef
	var err error
	switch kindOf(x.t) {
	case kPtr:
		addr, size, err = c.followPtr(x)
	case kString:
		addr, size, err = c.followString(x)
	case kSlice:
		addr, size, err = c.followSlice(x)
	case kIface, kEface:
		return c.planIface(vp, x)
	default:
		return nil
	}
	if err != nil || addr.none || size.none {
		return err
	}
	s, err := c.emit(Op{Code: OpBytes, A: addr.slot, B: size.slot, Size: BytesTruncate})
	vp.follow, vp.target, vp.base = true, leafRef{slot: s}, addr
	if kindOf(x.t) == kSlice {
		vp.count, err = c.word(x, 8, 8)
	}
	return err
}

// skip は、先を記録しないことを表すアドレスと長さ。
var skip = leafRef{none: true}

// followPtr はポインタの先を記録するためのアドレスと長さを置く。長さは参照先の型の大きさ。
// 参照先の型かその大きさが分からないか、大きさが 0 なら、何も置かずに skip を返す。
func (c *compiler) followPtr(x val) (addr, size leafRef, err error) {
	n, ok := binfo.SizeOf(binfo.Underlying(x.t).(*dwarf.PtrType).Type)
	if !ok || n == 0 {
		return skip, skip, nil
	}
	if addr, err = c.word(x, 0, 8); err != nil {
		return addr, size, err
	}
	size.slot, err = c.emit(Op{Code: OpConst, Imm: min(n, MaxBytes)})
	return addr, size, err
}

// followString は文字列の中身を記録するためのアドレスと長さを置く。どちらも文字列のヘッダから読む。
func (c *compiler) followString(x val) (addr, size leafRef, err error) {
	if addr, err = c.word(x, 0, 8); err != nil {
		return addr, size, err
	}
	size, err = c.word(x, 8, 8)
	return addr, size, err
}

// followSlice はスライスの中身を記録するためのアドレスと長さを置く。長さは「要素の数×要素の大きさ」を
// OpIndex（0 + 要素の数×要素の大きさ）で計算する。要素の大きさが分からないか 0 なら、何も置かずに skip を返す。
func (c *compiler) followSlice(x val) (addr, size leafRef, err error) {
	es, ok := binfo.SizeOf(elemOf(x.t))
	if !ok || es == 0 {
		return skip, skip, nil
	}
	var n leafRef
	if addr, err = c.word(x, 0, 8); err == nil {
		n, err = c.word(x, 8, 8)
	}
	if err != nil || n.none {
		return addr, skip, err
	}
	var zero, bound uint8
	if zero, err = c.emit(Op{Code: OpConst}); err == nil {
		bound, err = c.emit(Op{Code: OpConst, Imm: sliceBound})
	}
	if err == nil {
		size.slot, err = c.emit(Op{Code: OpIndex, A: zero, B: n.slot, C: bound, Imm: es})
	}
	return addr, size, err
}

// planIface は interface の中身をコピーする。中身の型は記述子のアドレスで記録し、ユーザー空間で型にする。data ワードが値を
// 指す型なら、型の記述子の大きさだけコピーする。ポインタの形の型（data ワードが値そのもの）のために、ポインタの先も
// 参照先の型の大きさだけコピーする（どちらの型かは記録してから分かるので、両方をコピーする）。
//
// 型の記述子はバイナリの読み出し専用の部分にあり、プロセスが触っていないページはメモリに載っていないことがある。
// カーネルは載っていないページを読めない（bpf_probe_read_user はページを読み込まない）。型の記述子から
// 大きさを読めなければ、data ワードが指すアドレスから次の 4 KiB の境界までをコピーし（BytesToBoundary）、ユーザー空間が
// DWARF の型の大きさで切る（#686）。
func (c *compiler) planIface(vp *varPlan, x val) error {
	typ, err := c.word(x, 0, 8)
	if err == nil && kindOf(x.t) == kIface && !typ.none {
		var off int64
		if off, err = c.itabTypeOffset(); err == nil {
			typ.slot, err = c.emit(Op{Code: OpLoad, A: typ.slot, Size: 8, Imm: off})
		}
	}
	if err != nil || typ.none {
		return err
	}
	data, err := c.word(x, 8, 8)
	if err != nil || data.none {
		return err
	}
	vp.typ = typ
	typeSize, err := c.b.RuntimeField(binfo.TypeSize)
	if err != nil {
		return nil // 大きさの場所が分からないバイナリでは、中身をコピーせず、型だけを記録する
	}
	size, err := c.emit(Op{Code: OpLoad, A: typ.slot, Size: 8, Imm: typeSize.Offset})
	if err != nil {
		return err
	}
	s, err := c.emit(Op{Code: OpBytes, A: data.slot, B: size, Size: BytesToBoundary})
	if err != nil {
		return err
	}
	vp.follow, vp.target, vp.tsize = true, leafRef{slot: s}, leafRef{slot: size}
	pointerElem, err := c.b.RuntimeField(binfo.PointerElem)
	if err != nil {
		return nil // ポインタの先の型が分からないバイナリでは、ポインタの先をコピーしない
	}
	c.reads = 0
	// 中身がポインタでない型でも読むが、そのときの結果は使わない（読めなければ読めない値になるだけ）。
	elem, err := c.emit(Op{Code: OpLoad, A: typ.slot, Size: 8, Imm: pointerElem.Offset})
	if err != nil {
		return err
	}
	esize, err := c.emit(Op{Code: OpLoad, A: elem, Size: 8, Imm: typeSize.Offset})
	if err != nil {
		return err
	}
	e, err := c.emit(Op{Code: OpBytes, A: data.slot, B: esize, Size: BytesTruncate})
	vp.elem = leafRef{slot: e}
	return err
}

// Values は、読む手順の結果 f から、観測した関数のフレームの値を作る。CompileWithValues で作っていなければ nil。
// bias は Eval と同じ。値の空間は cls で決める（ゼロ値なら、レジスタとスタックのほかは分からない）。
func (p *Program) Values(f Frame, bias uint64, cls space.Classifier) *domain.FrameValues {
	if p.frame == nil {
		return nil
	}
	out := &domain.FrameValues{}
	for i := range p.frame.vars {
		vp := &p.frame.vars[i]
		v := p.frame.value(vp, f, bias, cls)
		if v.Unreadable == "" {
			v.Doubt = vp.doubt
		}
		if vp.param {
			out.Args = append(out.Args, v)
		} else {
			out.Locals = append(out.Locals, v)
		}
	}
	return out
}

func (fp *framePlan) value(vp *varPlan, f Frame, bias uint64, cls space.Classifier) domain.Value {
	if vp.reason != "" {
		return domain.Value{Name: vp.name, Type: typeName(vp.t), Unreadable: vp.reason}
	}
	var buf []byte
	for _, p := range vp.parts {
		if !p.mem {
			s := slot(f, p.idx)
			if !s.OK {
				return domain.Value{Name: vp.name, Type: typeName(vp.t), Unreadable: reasonMemory}
			}
			var w [8]byte
			binary.LittleEndian.PutUint64(w[:], s.V)
			buf = append(buf, w[:p.size]...)
			continue
		}
		b := str(f, p.idx)
		if b == nil {
			return domain.Value{Name: vp.name, Type: typeName(vp.t), Unreadable: reasonMemory}
		}
		buf = append(buf, b...)
		if int64(len(b)) < p.size {
			break // 切ったところから先の部分は、位置がずれるので使わない
		}
	}
	stack := fp.stack(f)
	d := decoder{bin: fp.bin, bias: bias, space: func(a uint64) domain.Space { return cls.Of(a, stack) }}
	if fp.deep {
		d.depth, d.kids, d.truncated = deepMaxDepth, kids(vp.kids, f), reasonDeepTruncated
	}
	var tg *followed
	if vp.follow {
		tg = &followed{bytes: joined(f, append([]leafRef{vp.target}, vp.more...)), elem: str(f, vp.elem.slot)}
		if !vp.tsize.none {
			tg.bounded = !slot(f, vp.tsize.slot).OK
		}
		if !vp.typ.none {
			if s := slot(f, vp.typ.slot); s.OK {
				tg.typ, tg.typOK = s.V, true
			}
		}
	}
	return d.value(vp.name, vp.t, buf, 0, tg, fp.loc(vp.where, f, d.space))
}

// stack は、記録したスタックの範囲。読めなかったら空の範囲。
func (fp *framePlan) stack(f Frame) space.Range {
	if fp.stackRange.none {
		return space.Range{}
	}
	b := str(f, fp.stackRange.slot)
	if len(b) < stackRangeBytes {
		return space.Range{}
	}
	return space.Range{Lo: le(b, 8), Hi: le(b[8:], 8)}
}

// loc は、変数そのものの空間とアドレス。
func (fp *framePlan) loc(w varWhere, f Frame, of func(uint64) domain.Space) loc {
	switch {
	case w.inReg:
		return loc{space: domain.SpaceRegister}
	case w.addr.none:
		return loc{}
	}
	s := slot(f, w.addr.slot)
	if !s.OK {
		return loc{}
	}
	a := s.V + uint64(w.off)
	return loc{space: of(a), addr: a}
}

// orKid は、変数そのものからコピーした結果 tg か、なければアドレス l の値をディープコピーした結果。
func (d decoder) orKid(tg *followed, l loc) *followed {
	if tg != nil {
		return tg
	}
	return d.kid(l)
}

// joined は、続けてコピーした文字列 refs をつなぐ。読めなかったか短かった文字列で止める（その先は位置がずれるので
// 使わない）。先頭が読めなければ nil。
func joined(f Frame, refs []leafRef) []byte {
	n := 0
	for i, r := range refs {
		b := str(f, r.slot)
		if b == nil {
			if i == 0 {
				return nil
			}
			break
		}
		n++
		if len(b) < MaxBytes {
			break
		}
	}
	if n == 1 {
		return str(f, refs[0].slot) // 1つならコピーせずに使う（読むだけなので）
	}
	size := 0
	for _, r := range refs[:n] {
		size += len(str(f, r.slot))
	}
	out := make([]byte, 0, size)
	for _, r := range refs[:n] {
		out = append(out, str(f, r.slot)...)
	}
	return out
}

// kids は、ディープコピーした結果を、値のアドレスから引けるようにする。アドレスを読めなかったものは除く。
func kids(ks []*kidPlan, f Frame) map[uint64]*followed {
	if len(ks) == 0 {
		return nil
	}
	out := make(map[uint64]*followed, len(ks))
	all := make([]followed, len(ks)) // 1つずつ取らずにまとめて取る
	for i, k := range ks {
		if s := slot(f, k.at); s.OK {
			all[i].bytes = joined(f, k.chunks)
			out[s.V+uint64(k.off)] = &all[i]
		}
	}
	return out
}

func str(f Frame, i uint8) []byte {
	if int(i) >= len(f.Strings) {
		return nil
	}
	return f.Strings[i]
}

// followed は、変数そのものからポインタを1回たどった先をコピーした結果。nil のバイトは読めなかった。
type followed struct {
	bytes []byte
	// bounded は、bytes を型の大きさではなく、次の 4 KiB の境目までコピーしたか（interface の中身の型の大きさが
	// 読めなかったとき）。bytes は型の大きさより短いことも長いこともある。
	bounded bool
	elem    []byte // interface の中身がポインタの形の型のときの、その先
	typ     uint64 // interface の中身の型の記述子のアドレス
	typOK   bool
}

type decoder struct {
	bin  *binfo.Binary
	bias uint64
	// space は、アドレスの空間を決める。nil ならいつも分からない。
	space func(uint64) domain.Space
	// truncated は、コピーしたバイトの先にある部分の理由。空なら reasonTruncated。
	truncated string
	// depth は子を開く階層の数（0 なら maxDepth）。kids は、ディープコピーしたとき（deep.go）の、値のアドレスからその値が指す先を
	// コピーした結果。
	depth int
	kids  map[uint64]*followed
}

// maxDepth は子を開く階層の数。
func (d decoder) maxDepth() int {
	if d.depth == 0 {
		return maxDepth
	}
	return d.depth
}

// kid は、アドレス l にある値（ポインタ、文字列、スライス）がポインタの先をディープコピーした結果。なければ nil。
func (d decoder) kid(l loc) *followed {
	if l.addr == 0 {
		return nil
	}
	return d.kids[l.addr]
}

// beyond は、コピーしたバイトの先にある部分の理由。
func (d decoder) beyond() string {
	if d.truncated == "" {
		return reasonTruncated
	}
	return d.truncated
}

// toBoundary は、境目までコピーしたバイトをほどく decoder。bounded でなければ d のまま。
func (d decoder) toBoundary(bounded bool) decoder {
	if bounded {
		d.truncated = reasonBoundary
	}
	return d
}

func (d decoder) spaceOf(a uint64) domain.Space {
	if d.space == nil {
		return domain.SpaceUnknown
	}
	return d.space(a)
}

// loc は、値そのものの空間とアドレス。レジスタにある値とアドレスの分からない値は addr が 0。
type loc struct {
	space domain.Space
	addr  uint64
}

// at は、値の off バイト目にある部分の場所。
func (l loc) at(off int64) loc {
	if l.addr == 0 {
		return loc{space: l.space}
	}
	return loc{space: l.space, addr: l.addr + uint64(off)}
}

// to は、アドレス p にある値の場所。
func (d decoder) to(p uint64) loc { return loc{space: d.spaceOf(p), addr: p} }

// value は、型 t の値のバイト b（先頭から切れていることがある）を値にする。tg は変数そのもののときだけ渡す。
// l は値そのものの場所。ポインタの先のある値には、ポインタの先の空間も付ける。
func (d decoder) value(name string, t dwarf.Type, b []byte, depth int, tg *followed, l loc) domain.Value {
	out := d.valueAt(name, t, b, depth, tg, l)
	out.Space, out.Address = l.space, l.addr
	if out.Unreadable != "" {
		out.PointsTo = domain.SpaceUnknown
	}
	return out
}

func (d decoder) valueAt(name string, t dwarf.Type, b []byte, depth int, tg *followed, l loc) domain.Value {
	out := domain.Value{Name: name, Type: typeName(t)}
	k := kindOf(t)
	size, ok := binfo.SizeOf(t)
	if !ok {
		out.Unreadable = reasonNoSize
		return out
	}
	if int64(len(b)) < size && (k != kStruct && k != kArray || len(b) == 0) {
		out.Unreadable = d.beyond()
		return out
	}
	switch k {
	case kInt:
		out.Text = strconv.FormatInt(signed(b, size), 10)
	case kUint:
		out.Text = strconv.FormatUint(le(b, size), 10)
	case kBool:
		out.Text = strconv.FormatBool(b[0] != 0)
	case kPtr:
		out.PointsTo = d.spaceOf(le(b, 8))
		d.pointer(&out, t, le(b, 8), depth, d.orKid(tg, l))
	case kString:
		out.PointsTo = d.spaceOf(le(b, 8))
		d.str(&out, le(b[8:], 8), d.orKid(tg, l))
	case kSlice:
		out.PointsTo = d.spaceOf(le(b, 8))
		d.slice(&out, t, b, depth, d.orKid(tg, l))
	case kIface, kEface:
		out.PointsTo = d.spaceOf(le(b[8:], 8))
		d.iface(&out, k, b, depth, tg, l)
	case kStruct:
		d.structure(&out, t, b, depth, l)
	case kArray:
		d.array(&out, t, b, depth, l)
	default:
		if pointerShaped(t) {
			out.PointsTo = d.spaceOf(le(b, 8))
		}
		other(&out, t, b, size)
	}
	return out
}

func (d decoder) pointer(out *domain.Value, t dwarf.Type, p uint64, depth int, tg *followed) {
	switch {
	case p == 0:
		out.Text = "nil"
		return
	case tg == nil:
		out.Text = fmt.Sprintf("(%s)(%#x)", out.Type, p)
		return
	}
	elem := binfo.Underlying(t).(*dwarf.PtrType).Type
	child := domain.Value{Type: typeName(elem), Unreadable: reasonMemory}
	if tg.bytes != nil {
		child = d.toBoundary(tg.bounded).value("", elem, clip(tg.bytes, elem), depth+1, nil, d.to(p))
	}
	out.Children = []domain.Value{child}
	out.Text = "*" + text(child)
}

func (d decoder) str(out *domain.Value, n uint64, tg *followed) {
	switch {
	case n == 0:
		out.Text = `""`
	case tg == nil:
		out.Text = fmt.Sprintf("(string len %d, not read)", n)
	case tg.bytes == nil:
		out.Unreadable = reasonMemory
	default:
		out.Text = quote(tg.bytes, n)
	}
}

// quote は Delve と同じ形で文字列を書く。コピーしきれなかった分は "...+N more" とする。
func quote(b []byte, n uint64) string {
	q := strconv.Quote(string(b))
	if rest := n - uint64(len(b)); rest > 0 {
		q = fmt.Sprintf("%s...+%d more\"", q[:len(q)-1], rest)
	}
	return q
}

func (d decoder) slice(out *domain.Value, t dwarf.Type, b []byte, depth int, tg *followed) {
	p, n, capacity := le(b, 8), le(b[8:], 8), le(b[16:], 8)
	head := fmt.Sprintf("%s len: %d, cap: %d", out.Type, n, capacity)
	switch {
	case p == 0:
		out.Text = head + ", nil"
		return
	case tg == nil:
		out.Text = head + ", (not read)"
		return
	case tg.bytes == nil && n > 0:
		out.Text = head + ", (" + reasonMemory + ")"
		return
	}
	out.Children = d.elems(elemOf(t), tg.bytes, n, depth, d.to(p))
	out.Text = head + ", " + list(out.Children, n)
}

func (d decoder) array(out *domain.Value, t dwarf.Type, b []byte, depth int, l loc) {
	n := uint64(binfo.Underlying(t).(*dwarf.ArrayType).Count)
	out.Children = d.elems(elemOf(t), b, n, depth, l)
	out.Text = list(out.Children, n)
}

// elems は、b に並んだ要素を、maxElems 個までとコピーした範囲まで値にする（子は maxDepth まで）。l は先頭の要素の場所。
func (d decoder) elems(elem dwarf.Type, b []byte, n uint64, depth int, l loc) []domain.Value {
	es, ok := binfo.SizeOf(elem)
	if !ok || es == 0 || depth+1 >= d.maxDepth() {
		return nil
	}
	var out []domain.Value
	for i := uint64(0); i < n && i < maxElems; i++ {
		lo := int64(i) * es
		if lo >= int64(len(b)) {
			el := l.at(lo)
			out = append(out, domain.Value{Type: typeName(elem), Unreadable: d.beyond(), Space: el.space, Address: el.addr})
			continue
		}
		out = append(out, d.value("", elem, b[lo:min(lo+es, int64(len(b)))], depth+1, nil, l.at(lo)))
	}
	return out
}

func list(children []domain.Value, n uint64) string {
	var w strings.Builder
	w.Grow(textSize(children, 1) + 2)
	w.WriteByte('[')
	for i, c := range children {
		if i > 0 {
			w.WriteByte(',')
		}
		w.WriteString(text(c))
	}
	if rest := n - uint64(len(children)); rest > 0 {
		if len(children) > 0 {
			w.WriteByte(',')
		}
		w.WriteString("...+")
		w.WriteString(strconv.FormatUint(rest, 10))
		w.WriteString(" more")
	}
	w.WriteByte(']')
	return w.String()
}

// textSize は、children の Text を、1つにつき sep バイトの区切りと名前を付けて並べたときのおおよその長さ（文字列を
// 一度で取るための見込み）。
func textSize(children []domain.Value, sep int) int {
	n := 0
	for _, c := range children {
		n += len(text(c)) + len(c.Name) + sep
	}
	return n
}

func (d decoder) structure(out *domain.Value, t dwarf.Type, b []byte, depth int, l loc) {
	st := binfo.Underlying(t).(*dwarf.StructType)
	if depth+1 >= d.maxDepth() {
		out.Text = out.Type + " {...}"
		return
	}
	if len(st.Field) > 0 {
		out.Children = make([]domain.Value, 0, len(st.Field))
	}
	for _, f := range st.Field {
		name, fl := binfo.FieldName(f), l.at(f.ByteOffset)
		if f.ByteOffset >= int64(len(b)) {
			out.Children = append(out.Children, domain.Value{Name: name, Type: typeName(f.Type), Unreadable: d.beyond(), Space: fl.space, Address: fl.addr})
			continue
		}
		// 大きさの分からない型では 0 バイトを渡し、value がその理由の読めない値にする。
		size, _ := binfo.SizeOf(f.Type)
		out.Children = append(out.Children, d.value(name, f.Type, b[f.ByteOffset:min(f.ByteOffset+size, int64(len(b)))], depth+1, nil, fl))
	}
	// 子の Text を1つの文字列にまとめて書く（フィールドごとに文字列をつながない。1件の記録で値の数だけ割り当てが増えるので）。
	var w strings.Builder
	w.Grow(len(out.Type) + 3 + textSize(out.Children, 4))
	w.WriteString(out.Type)
	w.WriteString(" {")
	for i, c := range out.Children {
		if i > 0 {
			w.WriteString(", ")
		}
		w.WriteString(c.Name)
		w.WriteString(": ")
		w.WriteString(text(c))
	}
	w.WriteByte('}')
	out.Text = w.String()
}

// iface は interface の値。中身の型は、変数そのものなら記録した記述子のアドレスから、中の値なら空の interface の
// 型のワードから引く（空でない interface の中の値は、型のワードが itab なので引かない）。
func (d decoder) iface(out *domain.Value, k kind, b []byte, depth int, tg *followed, l loc) {
	word0, data := le(b, 8), le(b[8:], 8)
	if word0 == 0 {
		out.Text = "nil"
		return
	}
	typ, ok := word0, k == kEface
	if tg != nil {
		typ, ok = tg.typ, tg.typOK
	}
	var ct dwarf.Type
	if ok {
		ct, ok = d.bin.TypeAt(typ - d.bias)
	}
	switch {
	case !ok && tg == nil:
		out.Text = out.Type + " (not read)"
		return
	case !ok:
		out.Text = fmt.Sprintf("%s(unknown type %#x)", out.Type, typ)
		return
	}
	out.ConcreteType = typeName(ct)
	if tg == nil {
		out.Text = fmt.Sprintf("%s(%s) (not read)", out.Type, out.ConcreteType)
		return
	}
	// 中身は interface の包みの中なので、階層を増やさない。
	var child domain.Value
	inline := direct(d.bin, typ-d.bias, ct)
	switch {
	case inline && kindOf(ct) == kPtr:
		// data ワードがポインタそのもの。その先は elem にコピーしてある。記述子が読めなかったときは、bytes に境目まで
		// コピーしてある。data ワードそのものは、interface の値の 8 バイト目にある。
		child = d.value("", ct, binary.LittleEndian.AppendUint64(nil, data), depth, pointee(tg), l.at(8))
	case inline:
		child = d.value("", ct, binary.LittleEndian.AppendUint64(nil, data), depth, nil, l.at(8))
	case tg.bytes == nil:
		dl := d.to(data)
		child = domain.Value{Type: out.ConcreteType, Unreadable: reasonMemory, Space: dl.space, Address: dl.addr}
	default:
		child = d.toBoundary(tg.bounded).value("", ct, clip(tg.bytes, ct), depth, nil, d.to(data))
	}
	out.Children = []domain.Value{child}
	out.Text = fmt.Sprintf("%s(%s) %s", out.Type, out.ConcreteType, text(child))
}

// pointee は、interface の中身がポインタの形の型のときの、その先をコピーした結果。
func pointee(tg *followed) *followed {
	if tg.bounded {
		return &followed{bytes: tg.bytes, bounded: true}
	}
	return &followed{bytes: tg.elem}
}

// clip は、b を型 t の大きさまでにする。境目までコピーしたバイトは、型より長いことがある。
func clip(b []byte, t dwarf.Type) []byte {
	if size, ok := binfo.SizeOf(t); ok && int64(len(b)) > size {
		return b[:size]
	}
	return b
}

// other は、浮動小数点数、複素数、map、chan、func の値。map と chan は中を開かずアドレスだけを書く。
func other(out *domain.Value, t dwarf.Type, b []byte, size int64) {
	switch u := binfo.Underlying(t).(type) {
	case *dwarf.FloatType:
		if size == 4 {
			out.Text = strconv.FormatFloat(float64(math.Float32frombits(uint32(le(b, 4)))), 'g', -1, 32)
		} else {
			out.Text = strconv.FormatFloat(math.Float64frombits(le(b, 8)), 'g', -1, 64)
		}
	case *dwarf.ComplexType:
		half := size / 2
		bits := int(half * 8)
		re, im := le(b, half), le(b[half:], half)
		if half == 4 {
			out.Text = strconv.FormatComplex(complex(float64(math.Float32frombits(uint32(re))), float64(math.Float32frombits(uint32(im)))), 'g', -1, 2*bits)
		} else {
			out.Text = strconv.FormatComplex(complex(math.Float64frombits(re), math.Float64frombits(im)), 'g', -1, 2*bits)
		}
	default:
		if size == 8 {
			if p := le(b, 8); p == 0 {
				out.Text = "nil"
			} else {
				out.Text = fmt.Sprintf("%s %#x", out.Type, p)
			}
			return
		}
		out.Unreadable = fmt.Sprintf("values of %T are not supported", u)
	}
}

func text(v domain.Value) string {
	if v.Unreadable != "" {
		return "(unreadable " + v.Unreadable + ")"
	}
	return v.Text
}

// typeName は Go の書き方の型の名前（DWARF の名前。Delve の値の Type と同じ）。
func typeName(t dwarf.Type) string {
	if t == nil {
		return ""
	}
	// 型引数のある関数の引数の型は、".param5" のような名前の typedef になる。その先の型の名前にする。
	for td, ok := t.(*dwarf.TypedefType); ok && strings.HasPrefix(td.Name, "."); td, ok = t.(*dwarf.TypedefType) {
		t = td.Type
	}
	if st, ok := t.(*dwarf.StructType); ok && st.StructName != "" {
		return st.StructName
	}
	// Go のコンパイラは unsafe.Pointer を、名前があって参照先の型がないポインタの型として書く。debug/dwarf は
	// ポインタの型に名前を入れないので、String() は "*void" になる（#716）。
	if pt, ok := t.(*dwarf.PtrType); ok && pt.Name == "" {
		if _, void := pt.Type.(*dwarf.VoidType); void {
			return "unsafe.Pointer"
		}
		if name, ok := pointerName(pt); ok {
			return name
		}
	}
	if n := t.Common().Name; n != "" {
		return n
	}
	return t.String()
}

func le(b []byte, size int64) uint64 {
	var w [8]byte
	copy(w[:], b[:min(size, 8, int64(len(b)))])
	return binary.LittleEndian.Uint64(w[:])
}

func signed(b []byte, size int64) int64 {
	x := le(b, size)
	if size < 8 {
		bits := uint(size * 8)
		if x&(1<<(bits-1)) != 0 {
			x |= ^uint64(0) << bits
		}
	}
	return int64(x)
}

// pointerShaped は、map、chan、func の値か。どれもポインタの先のアドレスを 8 バイトで持つ（kindOf が kOther にする型）。
func pointerShaped(t dwarf.Type) bool {
	for td, ok := t.(*dwarf.TypedefType); ok; td, ok = t.(*dwarf.TypedefType) {
		if n := td.Name; strings.HasPrefix(n, "map[") || strings.HasPrefix(n, "chan ") || strings.HasPrefix(n, "func(") {
			n, _ := binfo.SizeOf(t)
			return n == 8
		}
		t = td.Type
	}
	return false
}

// pointerName は、パッケージで宣言した構造体の型を指すポインタの型の名前（例: *main.pod、**main.pod）。古い
// リンカーは、ポインタの先を typedef でなく構造体そのものにすることがあり、String() は "*struct main.pod" になる（Go 1.10 以前は
// どの型も、Go 1.11 から 1.13 は一部の型）。名前のある文字列とスライスの型を指すポインタは、どの Go でも構造体そのものを指すので、
// 対象にしない。
func pointerName(pt *dwarf.PtrType) (string, bool) {
	stars := "*"
	elem := pt.Type
	for p, ok := elem.(*dwarf.PtrType); ok; p, ok = elem.(*dwarf.PtrType) {
		stars, elem = stars+"*", p.Type
	}
	st, ok := elem.(*dwarf.StructType)
	if !ok || kindOf(st) != kStruct {
		return "", false
	}
	dot := strings.LastIndexByte(st.StructName, '.')
	if dot < 0 || strings.ContainsAny(st.StructName[:dot], "[]{}()<> ") {
		return "", false
	}
	return stars + st.StructName, true
}
