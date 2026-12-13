package main

// mode 4（deep）の型の表。#372 の試作（実験 detail-cost）。
// 値の中のポインタを、カーネルの中で深さ N までたどるために、型ごとに「大きさ」と「どこにポインタがあるか」を表にする。
// インターフェースは、中身の runtime の型の番地（DWARF の DW_AT_go_runtime_type）から型の番号を引く。

import (
	"debug/dwarf"
	"debug/elf"
	"fmt"
	"strings"
)

const (
	np     = 16
	ncnt   = 4
	hmax   = 512
	strMax = 64
	strTid = 0xfffffffe

	kPtr   = 1
	kStr   = 2
	kSlice = 3
	kIface = 4
	kEface = 5

	attrGoRuntimeType = dwarf.Attr(0x2904)
)

type tptrT struct {
	Off  uint32
	Tid  uint32
	Kind uint8
	_    [3]uint8
}

type ttypeT struct {
	Size    uint32
	N       uint16
	Dropped uint16
	P       [np]tptrT
}

type hvalT struct {
	Addr  uint64
	Tid   uint32
	Depth uint16
	Err   int16
	Len   uint32
	_     uint32
	Data  [hmax + 16]byte
}

type entT struct {
	Kind, R0, R1, _ uint8
	Tid             uint32
}

// typeTable は、DWARF の型から ttypeT の表を作る。
type typeTable struct {
	types  []ttypeT
	names  []string
	byOff  map[dwarf.Type]uint32
	fields map[uint32]map[string]uint32 // 型 → フィールド名 → 位置（確かめる用）
	ftype  map[uint32]map[string]dwarf.Type
}

func newTypeTable() *typeTable {
	return &typeTable{byOff: map[dwarf.Type]uint32{}, fields: map[uint32]map[string]uint32{}, ftype: map[uint32]map[string]dwarf.Type{}}
}

func skipName(n string) bool {
	return strings.HasPrefix(n, "map[") || strings.HasPrefix(n, "chan ") || strings.HasPrefix(n, "<-chan") ||
		strings.HasPrefix(n, "chan<-") || strings.HasPrefix(n, "func(")
}

func strip(t dwarf.Type) (dwarf.Type, bool) {
	for {
		td, ok := t.(*dwarf.TypedefType)
		if !ok {
			return t, true
		}
		if skipName(td.Name) {
			return nil, false
		}
		t = td.Type
	}
}

// tid は、値を読むための型の番号を返す。読めない型（map、chan、func、void）は false。
func (tt *typeTable) tid(t dwarf.Type) (uint32, bool) {
	if t == nil {
		return 0, false
	}
	if id, ok := tt.byOff[t]; ok {
		return id, id != noTbl
	}
	if skipName(t.String()) {
		tt.byOff[t] = noTbl
		return 0, false
	}
	u, ok := strip(t)
	if !ok {
		tt.byOff[t] = noTbl
		return 0, false
	}
	switch u.(type) {
	case *dwarf.VoidType, *dwarf.UnspecifiedType, *dwarf.FuncType:
		tt.byOff[t] = noTbl
		return 0, false
	}
	if u.Size() <= 0 {
		tt.byOff[t] = noTbl
		return 0, false
	}
	id := uint32(len(tt.types))
	tt.byOff[t] = id
	tt.types = append(tt.types, ttypeT{Size: uint32(u.Size())})
	tt.names = append(tt.names, t.String())
	var ps []tptrT
	dropped := 0
	tt.collect(u, 0, &ps, &dropped, 0)
	if len(ps) > np {
		dropped += len(ps) - np
		ps = ps[:np]
	}
	x := &tt.types[id]
	x.N = uint16(len(ps))
	x.Dropped = uint16(min(dropped, 0xffff))
	copy(x.P[:], ps)
	if st, ok := u.(*dwarf.StructType); ok {
		m := map[string]uint32{}
		ft := map[string]dwarf.Type{}
		for _, f := range st.Field {
			m[f.Name] = uint32(f.ByteOffset)
			ft[f.Name] = f.Type
		}
		tt.fields[id] = m
		tt.ftype[id] = ft
	}
	return id, true
}

// hasPtr は、型の値の中に、たどるものがあるか。
func (tt *typeTable) hasPtr(id uint32) bool {
	return id != noTbl && (tt.types[id].N > 0 || tt.types[id].Dropped > 0)
}

func (tt *typeTable) collect(t dwarf.Type, base uint32, ps *[]tptrT, dropped *int, lvl int) {
	if lvl > 6 {
		return
	}
	u, ok := strip(t)
	if !ok {
		return
	}
	add := func(p tptrT) {
		if len(*ps) >= np {
			*dropped++
			return
		}
		*ps = append(*ps, p)
	}
	switch x := u.(type) {
	case *dwarf.PtrType:
		if id, ok := tt.tid(x.Type); ok {
			add(tptrT{Off: base, Tid: id, Kind: kPtr})
		}
	case *dwarf.StructType:
		switch {
		case x.StructName == "string":
			add(tptrT{Off: base, Kind: kStr})
		case strings.HasPrefix(x.StructName, "[]"):
			var et dwarf.Type
			for _, f := range x.Field {
				if f.Name == "array" {
					if pt, ok := f.Type.(*dwarf.PtrType); ok {
						et = pt.Type
					}
				}
			}
			if id, ok := tt.tid(et); ok {
				add(tptrT{Off: base, Tid: id, Kind: kSlice})
			}
		case x.StructName == "runtime.iface":
			add(tptrT{Off: base, Kind: kIface})
		case x.StructName == "runtime.eface":
			add(tptrT{Off: base, Kind: kEface})
		default:
			for _, f := range x.Field {
				tt.collect(f.Type, base+uint32(f.ByteOffset), ps, dropped, lvl+1)
			}
		}
	case *dwarf.ArrayType:
		if x.Count > 0 && x.Count <= ncnt && x.Type.Size() > 0 {
			for i := int64(0); i < x.Count; i++ {
				tt.collect(x.Type, base+uint32(i*x.Type.Size()), ps, dropped, lvl+1)
			}
		}
	}
}

// runtimeTypes は、runtime の型の番地 → その型の値を読む型の番号。ポインタの型は、インターフェースに直接入るので指す先の型。
// DW_AT_go_runtime_type の値は runtime.types（型の区画の先頭）からの位置なので、base を足す。
func (tt *typeTable) runtimeTypes(d *dwarf.Data, base uint64) (map[uint64]uint32, error) {
	out := map[uint64]uint32{}
	r := d.Reader()
	for {
		e, err := r.Next()
		if err != nil {
			return nil, err
		}
		if e == nil {
			break
		}
		a, ok := e.Val(attrGoRuntimeType).(uint64)
		if !ok {
			continue
		}
		a += base
		t, err := d.Type(e.Offset)
		if err != nil {
			continue
		}
		u, ok := strip(t)
		if !ok {
			continue
		}
		if p, ok := u.(*dwarf.PtrType); ok {
			if id, ok := tt.tid(p.Type); ok {
				out[a] = id
			}
			continue
		}
		if id, ok := tt.tid(t); ok {
			out[a] = id
		}
	}
	return out, nil
}

// regKind は、入口のレジスタにある引数を、たどる種類にする。
func (tt *typeTable) entSlot(v *variable, lc loc) (entT, bool) {
	if v.typ == nil || lc.kind != "reg" {
		return entT{}, false
	}
	u, ok := strip(v.typ)
	if !ok {
		return entT{}, false
	}
	ri := func(i int) (uint8, bool) {
		if i >= len(lc.regs) {
			return 0, false
		}
		x, ok := dwarfReg[lc.regs[i]]
		return uint8(x), ok
	}
	switch x := u.(type) {
	case *dwarf.PtrType:
		r0, ok := ri(0)
		id, ok2 := tt.tid(x.Type)
		if ok && ok2 && len(lc.regs) == 1 {
			return entT{Kind: kPtr, R0: r0, Tid: id}, true
		}
	case *dwarf.StructType:
		k := uint8(0)
		switch x.StructName {
		case "runtime.iface":
			k = kIface
		case "runtime.eface":
			k = kEface
		}
		r0, ok := ri(0)
		r1, ok2 := ri(1)
		if k != 0 && ok && ok2 && len(lc.regs) == 2 {
			return entT{Kind: k, R0: r0, R1: r1}, true
		}
	}
	return entT{}, false
}

// typesBase は、ELF の記号表から runtime.types の番地を引く。
func typesBase(bin string) (uint64, error) {
	f, err := elf.Open(bin)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		return 0, err
	}
	for _, s := range syms {
		if s.Name == "runtime.types" {
			return s.Value, nil
		}
	}
	return 0, fmt.Errorf("runtime.types がない")
}
