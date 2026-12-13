package main

// vars.go は、対象のバイナリの DWARF から、関数ごとの引数とローカル変数の位置を読む。
// Go が書く位置の式は少ないので（DW_OP_call_frame_cfa、DW_OP_fbreg、DW_OP_regN、DW_OP_piece）、それだけを解く。
// 位置のリストは DWARF 4（.debug_loc、Go 1.24）と DWARF 5（.debug_loclists、Go 1.25 から）の両方を読む。

import (
	"bytes"
	"debug/dwarf"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
)

// loc は、ある番地の範囲での変数の位置。
type loc struct {
	lo, hi uint64 // [lo, hi)。式だけの位置（リストでない）は 0, ^0
	kind   string // "stack"（CFA からの位置）、"reg"、"none"、"other"
	off    int64  // stack のとき
	regs   []int  // reg のとき（DWARF のレジスタの番号。piece ごと）
	pieces int    // DW_OP_piece の数（0 ならひとかたまり）
}

type variable struct {
	name     string
	param    bool
	ret      bool // 戻り値（~r0 など）
	declLine int
	typ      dwarf.Type
	tkind    string // int, uint, bool, float, string, slice, iface, ptr, other
	size     int64
	locs     []loc
	scope    [][2]uint64 // lexical block の範囲。空なら関数全体
}

type function struct {
	name     string
	lo, hi   uint64
	cfaFrame bool // DW_AT_frame_base が DW_OP_call_frame_cfa
	vars     []*variable
}

type dwarfInfo struct {
	funcs       []*function // lo の昇順
	gStackHiOff int64
	d           *dwarf.Data // deep の型の表に使う（同じ Data から引くと、同じ型は同じ値になる）
}

func openVars(path string) (*dwarfInfo, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, err := f.DWARF()
	if err != nil {
		return nil, err
	}
	sec := func(n string) []byte {
		s := f.Section(n)
		if s == nil {
			return nil
		}
		b, err := s.Data()
		if err != nil {
			return nil
		}
		return b
	}
	lr := &locReader{loc: sec(".debug_loc"), loclists: sec(".debug_loclists"), addr: sec(".debug_addr")}
	di := &dwarfInfo{gStackHiOff: -1, d: d}
	r := d.Reader()
	var cuBase, addrBase uint64
	var cuVer int
	// abstract origin（最適化したビルドの、インライン化の元の関数）の名前と型を引けるように、先に集める
	type orig struct {
		name     string
		typOff   dwarf.Offset
		declLine int
		param    bool
	}
	origins := map[dwarf.Offset]orig{}
	// 子を持つ DIE ごとに1つ積み、終わりの印（Tag 0）で外す
	type scope struct {
		fn     *function
		ranges [][2]uint64 // lexical block のとき
		block  bool
	}
	var st []scope
	span := func(e *dwarf.Entry) [][2]uint64 {
		if lo, ok := e.Val(dwarf.AttrLowpc).(uint64); ok {
			hi := lo
			switch v := e.Val(dwarf.AttrHighpc).(type) {
			case uint64:
				hi = v
			case int64:
				hi = lo + uint64(v)
			}
			return [][2]uint64{{lo, hi}}
		}
		var rs [][2]uint64
		if ranges, err := d.Ranges(e); err == nil {
			for _, x := range ranges {
				rs = append(rs, [2]uint64{x[0], x[1]})
			}
		}
		return rs
	}
	for {
		e, err := r.Next()
		if err != nil {
			return nil, err
		}
		if e == nil {
			break
		}
		if e.Tag == 0 {
			if len(st) > 0 {
				st = st[:len(st)-1]
			}
			continue
		}
		push := scope{}
		switch e.Tag {
		case dwarf.TagCompileUnit:
			cuBase, _ = e.Val(dwarf.AttrLowpc).(uint64)
			addrBase, _ = valU64(e.Val(dwarf.AttrAddrBase))
			cuVer = 4
			if lr.loclists != nil {
				cuVer = 5
			}
			st = st[:0]
		case dwarf.TagSubprogram:
			name, _ := e.Val(dwarf.AttrName).(string)
			if ao, ok := e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset); ok && name == "" {
				name = origins[ao].name
			}
			if name != "" {
				origins[e.Offset] = orig{name: name}
			}
			if rs := span(e); len(rs) > 0 && rs[0][1] > rs[0][0] {
				fb, _ := e.Val(dwarf.AttrFrameBase).([]byte)
				fn := &function{name: name, lo: rs[0][0], hi: rs[0][1], cfaFrame: len(fb) == 1 && fb[0] == 0x9c}
				di.funcs = append(di.funcs, fn)
				push.fn = fn
			}
		case dwarf.TagLexDwarfBlock:
			push.block = true
			push.ranges = span(e)
		case dwarf.TagFormalParameter, dwarf.TagVariable:
			name, _ := e.Val(dwarf.AttrName).(string)
			typOff, hasTyp := e.Val(dwarf.AttrType).(dwarf.Offset)
			dl, _ := valU64(e.Val(dwarf.AttrDeclLine))
			param := e.Tag == dwarf.TagFormalParameter
			if ao, ok := e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset); ok {
				o := origins[ao]
				if name == "" {
					name = o.name
				}
				if !hasTyp {
					typOff, hasTyp = o.typOff, o.typOff != 0
				}
				if dl == 0 {
					dl = uint64(o.declLine)
				}
			}
			origins[e.Offset] = orig{name: name, typOff: typOff, declLine: int(dl), param: param}
			var fn *function
			var sc [][2]uint64
			for i := len(st) - 1; i >= 0; i-- {
				if st[i].block && sc == nil {
					sc = st[i].ranges
				}
				if st[i].fn != nil {
					fn = st[i].fn
					break
				}
			}
			if fn == nil {
				break // 大域変数
			}
			v := &variable{name: name, param: param, declLine: int(dl), scope: sc}
			if vp, ok := e.Val(dwarf.AttrVarParam).(bool); ok && vp {
				v.ret = true
			}
			if strings.HasPrefix(name, "~r") || strings.HasPrefix(name, "~b") {
				v.ret = true
			}
			if hasTyp {
				if t, err := d.Type(typOff); err == nil {
					v.typ = t
					v.size = t.Size()
					v.tkind = typeKind(t)
				}
			}
			switch lv := e.Val(dwarf.AttrLocation).(type) {
			case []byte:
				l := decodeExpr(lv)
				l.lo, l.hi = 0, ^uint64(0)
				v.locs = []loc{l}
			case int64:
				f := e.AttrField(dwarf.AttrLocation)
				ls, err := lr.list(uint64(lv), cuBase, addrBase, cuVer, f.Class)
				if err != nil {
					v.locs = []loc{{kind: "other", lo: 0, hi: ^uint64(0)}}
				} else {
					v.locs = ls
				}
			}
			fn.vars = append(fn.vars, v)
		case dwarf.TagStructType:
			name, _ := e.Val(dwarf.AttrName).(string)
			if name == "runtime.g" && e.Children {
				// runtime.stack{lo, hi} の位置 + 8 が stack.hi。子は自分で読み切るので積まない
				for {
					m, err := r.Next()
					if err != nil || m == nil || m.Tag == 0 {
						break
					}
					if n, _ := m.Val(dwarf.AttrName).(string); n == "stack" {
						if o, ok := valU64(m.Val(dwarf.AttrDataMemberLoc)); ok {
							di.gStackHiOff = int64(o) + 8
						}
					}
					if m.Children {
						r.SkipChildren()
					}
				}
				continue
			}
		}
		if e.Children {
			st = append(st, push)
		}
	}
	sort.Slice(di.funcs, func(i, j int) bool { return di.funcs[i].lo < di.funcs[j].lo })
	return di, nil
}

func valU64(v any) (uint64, bool) {
	switch x := v.(type) {
	case uint64:
		return x, true
	case int64:
		return uint64(x), true
	}
	return 0, false
}

func typeKind(t dwarf.Type) string {
	for {
		td, ok := t.(*dwarf.TypedefType)
		if !ok {
			break
		}
		t = td.Type
	}
	switch tt := t.(type) {
	case *dwarf.IntType:
		return "int"
	case *dwarf.UintType:
		return "uint"
	case *dwarf.BoolType:
		return "bool"
	case *dwarf.FloatType:
		return "float"
	case *dwarf.PtrType:
		return "ptr"
	case *dwarf.StructType:
		switch {
		case tt.StructName == "string":
			return "string"
		case strings.HasPrefix(tt.StructName, "[]"):
			return "slice"
		case tt.StructName == "runtime.iface" || tt.StructName == "runtime.eface":
			return "iface"
		}
		return "struct"
	case *dwarf.UnspecifiedType:
		return "other"
	}
	n := t.String()
	if strings.HasPrefix(n, "interface") {
		return "iface"
	}
	return "other"
}

// decodeExpr は、Go が書く位置の式を解く。
func decodeExpr(b []byte) loc {
	l := loc{kind: "none"}
	if len(b) == 0 {
		return l
	}
	l.kind = ""
	for len(b) > 0 {
		op := b[0]
		b = b[1:]
		switch {
		case op == 0x9c: // DW_OP_call_frame_cfa
			if l.kind == "" {
				l.kind, l.off = "stack", 0
			}
		case op == 0x91: // DW_OP_fbreg（Go の関数では frame_base が CFA）
			v, n := sleb(b)
			b = b[n:]
			if l.kind == "" {
				l.kind, l.off = "stack", v
			} else if l.kind == "stack" && l.pieces > 0 {
				// piece が続くスタックの位置は、最初のものを使う（Go の -N -l では続きの位置になる）
			}
		case op >= 0x50 && op <= 0x6f: // DW_OP_regN
			if l.kind == "" || l.kind == "reg" {
				l.kind = "reg"
				l.regs = append(l.regs, int(op-0x50))
			} else if l.kind == "stack" {
				l.kind = "other" // スタックとレジスタが混ざる
			}
		case op == 0x93: // DW_OP_piece
			_, n := uleb(b)
			b = b[n:]
			l.pieces++
		case op == 0x11: // DW_OP_consts
			_, n := sleb(b)
			b = b[n:]
		case op == 0x22: // DW_OP_plus
		default:
			return loc{kind: "other"}
		}
	}
	if l.kind == "" {
		l.kind = "none"
	}
	return l
}

func uleb(b []byte) (uint64, int) {
	var v uint64
	var s uint
	for i, c := range b {
		v |= uint64(c&0x7f) << s
		s += 7
		if c&0x80 == 0 {
			return v, i + 1
		}
	}
	return v, len(b)
}

func sleb(b []byte) (int64, int) {
	var v int64
	var s uint
	for i, c := range b {
		v |= int64(c&0x7f) << s
		s += 7
		if c&0x80 == 0 {
			if s < 64 && c&0x40 != 0 {
				v |= -1 << s
			}
			return v, i + 1
		}
	}
	return v, len(b)
}

type locReader struct{ loc, loclists, addr []byte }

func (lr *locReader) addrx(base, i uint64) uint64 {
	o := base + i*8
	if lr.addr == nil || o+8 > uint64(len(lr.addr)) {
		return 0
	}
	return binary.LittleEndian.Uint64(lr.addr[o:])
}

func (lr *locReader) list(off, base, addrBase uint64, ver int, class dwarf.Class) ([]loc, error) {
	var out []loc
	if class == dwarf.ClassLocList && ver == 5 {
		// DW_FORM_loclistx はここでは扱わない（Go は sec_offset を使う）
		_ = class
	}
	if ver == 4 {
		b := lr.loc
		if off >= uint64(len(b)) {
			return nil, fmt.Errorf("loc off")
		}
		b = b[off:]
		for len(b) >= 16 {
			s := binary.LittleEndian.Uint64(b)
			e := binary.LittleEndian.Uint64(b[8:])
			b = b[16:]
			if s == 0 && e == 0 {
				return out, nil
			}
			if s == ^uint64(0) {
				base = e
				continue
			}
			n := binary.LittleEndian.Uint16(b)
			b = b[2:]
			l := decodeExpr(b[:n])
			b = b[n:]
			l.lo, l.hi = base+s, base+e
			out = append(out, l)
		}
		return out, nil
	}
	b := lr.loclists
	if off >= uint64(len(b)) {
		return nil, fmt.Errorf("loclists off")
	}
	b = b[off:]
	rd := bytes.NewReader(nil)
	_ = rd
	expr := func() []byte {
		n, k := uleb(b)
		b = b[k:]
		x := b[:n]
		b = b[n:]
		return x
	}
	for len(b) > 0 {
		k := b[0]
		b = b[1:]
		switch k {
		case 0x00: // end_of_list
			return out, nil
		case 0x01: // base_addressx
			i, n := uleb(b)
			b = b[n:]
			base = lr.addrx(addrBase, i)
		case 0x02: // startx_endx
			i, n := uleb(b)
			b = b[n:]
			j, m := uleb(b)
			b = b[m:]
			l := decodeExpr(expr())
			l.lo, l.hi = lr.addrx(addrBase, i), lr.addrx(addrBase, j)
			out = append(out, l)
		case 0x03: // startx_length
			i, n := uleb(b)
			b = b[n:]
			ln, m := uleb(b)
			b = b[m:]
			l := decodeExpr(expr())
			l.lo = lr.addrx(addrBase, i)
			l.hi = l.lo + ln
			out = append(out, l)
		case 0x04: // offset_pair
			s, n := uleb(b)
			b = b[n:]
			e, m := uleb(b)
			b = b[m:]
			l := decodeExpr(expr())
			l.lo, l.hi = base+s, base+e
			out = append(out, l)
		case 0x05: // default_location
			l := decodeExpr(expr())
			l.lo, l.hi = 0, ^uint64(0)
			out = append(out, l)
		case 0x06: // base_address
			base = binary.LittleEndian.Uint64(b)
			b = b[8:]
		case 0x07: // start_end
			s := binary.LittleEndian.Uint64(b)
			e := binary.LittleEndian.Uint64(b[8:])
			b = b[16:]
			l := decodeExpr(expr())
			l.lo, l.hi = s, e
			out = append(out, l)
		case 0x08: // start_length
			s := binary.LittleEndian.Uint64(b)
			b = b[8:]
			ln, m := uleb(b)
			b = b[m:]
			l := decodeExpr(expr())
			l.lo, l.hi = s, s+ln
			out = append(out, l)
		default:
			return nil, fmt.Errorf("loclists kind %d", k)
		}
	}
	return out, nil
}

// at は、番地 pc での変数の位置を返す。
func (v *variable) at(pc uint64) (loc, bool) {
	for _, l := range v.locs {
		if l.lo <= pc && pc < l.hi {
			return l, true
		}
	}
	return loc{}, false
}

// stackSlot は、関数の入口より後で使う、スタックの位置を1つ返す（カーネルの表に入れる）。
func (v *variable) stackSlot() (int64, bool) {
	var off int64
	found := false
	for _, l := range v.locs {
		if l.kind != "stack" {
			continue
		}
		if found && l.off != off {
			return 0, false // 場所が途中で変わる（最適化したビルド）。表に入れない
		}
		off, found = l.off, true
	}
	return off, found
}

func (v *variable) inScope(pc uint64) bool {
	if len(v.scope) == 0 {
		return true
	}
	for _, r := range v.scope {
		if r[0] <= pc && pc < r[1] {
			return true
		}
	}
	return false
}

func (di *dwarfInfo) funcAt(pc uint64) *function {
	i := sort.Search(len(di.funcs), func(i int) bool { return di.funcs[i].lo > pc }) - 1
	if i < 0 {
		return nil
	}
	f := di.funcs[i]
	if pc >= f.hi {
		return nil
	}
	return f
}
