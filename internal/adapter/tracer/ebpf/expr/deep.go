package expr

import (
	"debug/dwarf"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
)

// ディープコピーする（詳しく記録する関数の観測。#598、docs/decisions/0009-ebpf-frame-values.md の「追記: 詳しく記録する関数の
// 値」）。ふだんは変数そのものと、ポインタを1回たどった先だけをコピーする。ディープコピーするときは、ポインタを1回たどった先を MaxBytes ずつ deepChunks 回までコピーし、
// コピーした先の中にあるポインタ、文字列、スライスを、ポインタを deepLevels 回たどった先までコピーする。値は観測した瞬間にカーネルで
// コピーするので、あとからメモリを読む案と違い、記録したときの値になる。コピーする数は読む手順の上限（MaxStrings、MaxOps）の
// 中に収め、ポインタをたどる回数の少ない先から順に、変数の宣言の順に足す。収まらなかった先は、ふだんと同じく「読んでいない」になる。

const (
	// deepChunks は、ディープコピーするときに1つの先をコピーする回数（MaxBytes ずつ）。
	deepChunks = 4
	// deepLevels は、変数そのものから数えて、ディープコピーするときにポインタをたどる回数。
	deepLevels = 3
	// deepElems は、ディープコピーするときに、スライスと配列の要素の中をたどる要素の数。
	deepElems = 4
	// deepMaxDepth は、ディープコピーした値をほどく階層の数（maxDepth の代わり）。
	deepMaxDepth = maxDepth + 2*deepLevels
)

// kidPlan は、コピーした先の中のポインタ、文字列、スライスを、さらにたどってコピーする手順の結果。値のアドレスは
// Slot[at]+off で、その値が指す先を chunks にコピーする（つなぐと、ポインタの先の先頭からのバイト）。
type kidPlan struct {
	at     uint8
	off    int64
	chunks []leafRef
}

// container は、コピーした先のうち、中をたどる部分。アドレス Slot[at]+off から limit バイトの、型 t の値。
type container struct {
	owner int // framePlan.vars の番号
	t     dwarf.Type
	at    uint8
	off   int64
	limit int64
	level int // 変数そのものからポインタをたどった回数
}

// leaf は、container の中のポインタ、文字列、スライス。off は container の先頭から。
type leaf struct {
	t   dwarf.Type
	off int64
}

// planDeep は、fp の変数のポインタを1回たどった先を広げ、その中のポインタを1回ずつたどる手順を足す。上限に収まらなくなったら、そこで止める
// （それまでに足した手順は残す）。
func (c *compiler) planDeep(fp *framePlan) {
	var next []container
	for i := range fp.vars {
		cs, ok := c.widen(i, &fp.vars[i])
		if !ok {
			return
		}
		next = append(next, cs...)
	}
	for len(next) > 0 {
		var deeper []container
		for _, ct := range next {
			if ct.level >= deepLevels {
				continue
			}
			for _, l := range leaves(ct.t, ct.limit) {
				m := c.mark()
				k, cs, err := c.follow(ct, l)
				if err != nil {
					c.undo(m)
					return
				}
				fp.vars[ct.owner].kids = append(fp.vars[ct.owner].kids, k)
				deeper = append(deeper, cs...)
			}
		}
		next = deeper
	}
}

// widen は、変数 vp のポインタを1回たどった先（ポインタの先とスライスの中身）の続きをコピーし、中をたどる部分を返す。構造体と配列の
// 変数は、メモリにあれば、その中をたどる。上限に収まらなければ false。
func (c *compiler) widen(owner int, vp *varPlan) ([]container, bool) {
	if vp.reason != "" {
		return nil, true
	}
	c.reads = 0
	switch kindOf(vp.t) {
	case kPtr:
		if !vp.follow || vp.base.none {
			return nil, true
		}
		elem := binfo.Underlying(vp.t).(*dwarf.PtrType).Type
		size := constSize(elem)
		m := c.mark()
		more, err := c.chunks(vp.base.slot, size)
		if err != nil {
			c.undo(m)
			return nil, false
		}
		vp.more = more
		return []container{{owner: owner, t: elem, at: vp.base.slot, limit: copied(size, 1+len(more)), level: 1}}, true
	case kSlice:
		if !vp.follow || vp.base.none || vp.count.none {
			return nil, true
		}
		m := c.mark()
		cs, more, err := c.sliceElems(owner, elemOf(vp.t), vp.base.slot, vp.count.slot, 1)
		if err != nil {
			c.undo(m)
			return nil, false
		}
		vp.more = more
		return cs, true
	case kStruct, kArray:
		if vp.where.inReg || vp.where.addr.none {
			return nil, true
		}
		return []container{{owner: owner, t: vp.t, at: vp.where.addr.slot, off: vp.where.off, limit: constSize(vp.t), level: 0}}, true
	}
	return nil, true
}

// follow は、container の中の leaf の値が指す先をコピーする。leaf の値のアドレスは Slot[ct.at]+ct.off+l.off。
func (c *compiler) follow(ct container, l leaf) (*kidPlan, []container, error) {
	off := ct.off + l.off
	k := &kidPlan{at: ct.at, off: off}
	c.reads = 0
	p, err := c.emit(Op{Code: OpLoad, A: ct.at, Imm: off, Size: 8})
	if err != nil {
		return nil, nil, err
	}
	switch kindOf(l.t) {
	case kString:
		n, err := c.emit(Op{Code: OpLoad, A: ct.at, Imm: off + 8, Size: 8})
		if err != nil {
			return nil, nil, err
		}
		s, err := c.emit(Op{Code: OpBytes, A: p, B: n, Size: BytesTruncate})
		k.chunks = []leafRef{{slot: s}}
		return k, nil, err
	case kSlice:
		n, err := c.emit(Op{Code: OpLoad, A: ct.at, Imm: off + 8, Size: 8})
		if err != nil {
			return nil, nil, err
		}
		size, err := c.sliceBytes(n, constSize(elemOf(l.t)))
		if err != nil {
			return nil, nil, err
		}
		s, err := c.emit(Op{Code: OpBytes, A: p, B: size, Size: BytesTruncate})
		if err != nil {
			return nil, nil, err
		}
		cs, more, err := c.sliceElems(ct.owner, elemOf(l.t), p, n, ct.level+1)
		k.chunks = append([]leafRef{{slot: s}}, more...)
		return k, cs, err
	default: // kPtr
		elem := binfo.Underlying(l.t).(*dwarf.PtrType).Type
		size := constSize(elem)
		chunks, err := c.chunks(p, size)
		if err != nil {
			return nil, nil, err
		}
		k.chunks = chunks
		return k, []container{{owner: ct.owner, t: elem, at: p, limit: copied(size, len(chunks)), level: ct.level + 1}}, nil
	}
}

// sliceElems は、アドレス Slot[p] から Slot[n] 個並んだ elem の、先頭の MaxBytes（コピーしてある）の続きをコピーし、はじめの
// deepElems 個の要素を、中をたどる部分として返す。要素のアドレスは範囲を確かめて（OpIndex）から計算する。
func (c *compiler) sliceElems(owner int, elem dwarf.Type, p, n uint8, level int) ([]container, []leafRef, error) {
	es := constSize(elem)
	if es == 0 {
		return nil, nil, nil
	}
	size, err := c.sliceBytes(n, es)
	if err != nil {
		return nil, nil, err
	}
	var more []leafRef
	for i := 1; i < deepChunks; i++ {
		a, err := c.offset(p, int64(i)*MaxBytes)
		if err != nil {
			return nil, nil, err
		}
		s, err := c.emit(Op{Code: OpBytes, A: a, B: size, Size: BytesTruncate})
		if err != nil {
			return nil, nil, err
		}
		more = append(more, leafRef{slot: s})
	}
	if level >= deepLevels || len(leaves(elem, es)) == 0 {
		return nil, more, nil
	}
	var out []container
	limit := int64(deepChunks * MaxBytes)
	for i := int64(0); i < deepElems && (i+1)*es <= limit; i++ {
		idx, err := c.emit(Op{Code: OpConst, Imm: i})
		if err != nil {
			return nil, nil, err
		}
		e, err := c.emit(Op{Code: OpIndex, A: p, B: idx, C: n, Imm: es})
		if err != nil {
			return nil, nil, err
		}
		out = append(out, container{owner: owner, t: elem, at: e, limit: es, level: level})
	}
	return out, more, nil
}

// sliceBytes は、要素の数 Slot[n] と要素の大きさ es から、中身のバイト数を置く（followSlice と同じ）。
func (c *compiler) sliceBytes(n uint8, es int64) (uint8, error) {
	zero, err := c.emit(Op{Code: OpConst})
	if err != nil {
		return 0, err
	}
	bound, err := c.emit(Op{Code: OpConst, Imm: sliceBound})
	if err != nil {
		return 0, err
	}
	return c.emit(Op{Code: OpIndex, A: zero, B: n, C: bound, Imm: es})
}

// offset は、アドレス Slot[p] に d を足したアドレスを置く（OpIndex で Slot[p]+1*d）。
func (c *compiler) offset(p uint8, d int64) (uint8, error) {
	one, err := c.emit(Op{Code: OpConst, Imm: 1})
	if err != nil {
		return 0, err
	}
	two, err := c.emit(Op{Code: OpConst, Imm: 2})
	if err != nil {
		return 0, err
	}
	return c.emit(Op{Code: OpIndex, A: p, B: one, C: two, Imm: d})
}

// chunks は、アドレス Slot[p] から size バイト（deepChunks*MaxBytes まで）を、MaxBytes ずつコピーする。先頭の分も含む。
// p が ポインタを1回たどった先のアドレス（varPlan.base）なら、先頭の分は planFollow がコピーしてあるので、memo で同じ文字列になる。
func (c *compiler) chunks(p uint8, size int64) ([]leafRef, error) {
	var out []leafRef
	for i := int64(0); i < deepChunks && i*MaxBytes < size; i++ {
		a := p
		if i > 0 {
			var err error
			if a, err = c.offset(p, i*MaxBytes); err != nil {
				return nil, err
			}
		}
		n, err := c.emit(Op{Code: OpConst, Imm: min(size-i*MaxBytes, MaxBytes)})
		if err != nil {
			return nil, err
		}
		s, err := c.emit(Op{Code: OpBytes, A: a, B: n, Size: BytesTruncate})
		if err != nil {
			return nil, err
		}
		out = append(out, leafRef{slot: s})
	}
	return out, nil
}

// constSize は、型 t の大きさ（分からなければ 0。先をコピーしないので、中身は読めない値になる）。
func constSize(t dwarf.Type) int64 {
	n, _ := binfo.SizeOf(t)
	return n
}

// copied は、大きさ size の値を MaxBytes ずつ n 回コピーしたときにコピーできるバイト数。
func copied(size int64, n int) int64 { return min(size, int64(n)*MaxBytes) }

// leaves は、型 t の値の先頭 limit バイトの中にある、ポインタ、文字列、スライスを、並びの順に返す。構造体と配列の
// 中に入る（配列は deepElems 個まで）。interface、map、チャネル、関数の値はたどらない。
func leaves(t dwarf.Type, limit int64) []leaf {
	var out []leaf
	var walk func(t dwarf.Type, off int64)
	walk = func(t dwarf.Type, off int64) {
		if t == nil || off >= limit {
			return
		}
		size, ok := binfo.SizeOf(t)
		fits := ok && off+size <= limit
		switch kindOf(t) {
		case kString, kSlice:
			if !fits {
				return
			}
			out = append(out, leaf{t: t, off: off})
		case kPtr:
			if e := binfo.Underlying(t).(*dwarf.PtrType).Type; fits && constSize(e) > 0 {
				out = append(out, leaf{t: t, off: off})
			}
		case kStruct:
			for _, f := range binfo.Underlying(t).(*dwarf.StructType).Field {
				walk(f.Type, off+f.ByteOffset)
			}
		case kArray:
			e := elemOf(t)
			n := binfo.Underlying(t).(*dwarf.ArrayType).Count
			es := constSize(e)
			for i := int64(0); es > 0 && i < n && i < deepElems; i++ {
				walk(e, off+i*es)
			}
		}
	}
	walk(t, 0)
	return out
}
