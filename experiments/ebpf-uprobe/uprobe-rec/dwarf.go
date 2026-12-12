package main

import (
	"debug/dwarf"
	"debug/elf"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// fieldSpec は、引数のレジスタからフィールドまでのたどり方。BPF の側の struct fspec と同じ並び。
type fieldSpec struct {
	Reg  uint32
	N    uint32
	Kind uint32 // 0 string、1 整数
	Size uint32
	Off  [4]uint64
}

var regIndex = map[string]uint32{"ax": 0, "bx": 1, "cx": 2, "di": 3, "si": 4, "r8": 5, "r9": 6, "r10": 7, "r11": 8}

// typeIndex は、DWARF の型を名前で引けるようにしたもの。
type typeIndex struct {
	d     *dwarf.Data
	types map[string]dwarf.Offset
}

func openDWARF(bin string) (*typeIndex, error) {
	f, err := elf.Open(bin)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, err := f.DWARF()
	if err != nil {
		return nil, err
	}
	ti := &typeIndex{d: d, types: map[string]dwarf.Offset{}}
	r := d.Reader()
	for {
		e, err := r.Next()
		if err != nil {
			return nil, err
		}
		if e == nil {
			break
		}
		switch e.Tag {
		case dwarf.TagStructType, dwarf.TagPointerType, dwarf.TagTypedef, dwarf.TagBaseType:
			if n, ok := e.Val(dwarf.AttrName).(string); ok {
				if _, dup := ti.types[n]; !dup {
					ti.types[n] = e.Offset
				}
			}
		}
		if e.Children && e.Tag != dwarf.TagCompileUnit {
			r.SkipChildren()
		}
	}
	return ti, nil
}

func (ti *typeIndex) lookup(name string) (dwarf.Type, error) {
	off, ok := ti.types[name]
	if !ok {
		return nil, fmt.Errorf("DWARF に型 %q がない", name)
	}
	return ti.d.Type(off)
}

func strip(t dwarf.Type) dwarf.Type {
	for {
		if td, ok := t.(*dwarf.TypedefType); ok {
			t = td.Type
			continue
		}
		return t
	}
}

var tokRe = regexp.MustCompile(`\.([A-Za-z_][A-Za-z0-9_]*)|\[(\d+)\]`)

// parseField は「名前=レジスタ:型:道筋」を解く。型は「*k8s.io/api/apps/v1.Deployment」（レジスタがポインタ）
// か「[]*k8s.io/api/apps/v1.ReplicaSet」（レジスタがスライスの先頭）。道筋は「.ObjectMeta.Name」「[0].Spec.Replicas」など。
// ポインタのフィールドは自動でたどる。
func parseField(ti *typeIndex, s string) (string, fieldSpec, error) {
	var fs fieldSpec
	name, rest, ok := strings.Cut(s, "=")
	if !ok {
		return "", fs, fmt.Errorf("名前=がない: %s", s)
	}
	parts := strings.SplitN(rest, ":", 3)
	if len(parts) != 3 {
		return "", fs, fmt.Errorf("レジスタ:型:道筋 の形でない: %s", s)
	}
	reg, ok := regIndex[parts[0]]
	if !ok {
		return "", fs, fmt.Errorf("知らないレジスタ %s", parts[0])
	}
	fs.Reg = reg
	tname, path := parts[1], parts[2]
	var cur dwarf.Type
	var steps []uint64
	var acc uint64
	sliceStart := strings.HasPrefix(tname, "[]")
	if sliceStart {
		// レジスタはスライスの要素の配列の先頭を指す。要素の型を cur に置き、[i] で acc を進める。
		et, err := ti.lookup(strings.TrimPrefix(tname, "[]"))
		if err != nil {
			return "", fs, err
		}
		cur = &dwarf.ArrayType{Type: et}
	} else {
		t, err := ti.lookup(tname)
		if err != nil {
			return "", fs, err
		}
		p, ok := strip(t).(*dwarf.PtrType)
		if !ok {
			return "", fs, fmt.Errorf("%s はポインタでない", tname)
		}
		cur = strip(p.Type)
	}
	toks := tokRe.FindAllStringSubmatch(path, -1)
	if strings.Join(func() []string {
		var o []string
		for _, t := range toks {
			o = append(o, t[0])
		}
		return o
	}(), "") != path {
		return "", fs, fmt.Errorf("道筋を解けない: %s", path)
	}
	for i, t := range toks {
		if t[1] != "" {
			st, ok := cur.(*dwarf.StructType)
			if !ok {
				return "", fs, fmt.Errorf("%s: %s は構造体でない", t[0], cur)
			}
			var found *dwarf.StructField
			for _, f := range st.Field {
				if f.Name == t[1] {
					found = f
				}
			}
			if found == nil {
				return "", fs, fmt.Errorf("%s に %s がない", st.StructName, t[1])
			}
			acc += uint64(found.ByteOffset)
			cur = strip(found.Type)
		} else {
			idx, _ := strconv.Atoi(t[2])
			var elem dwarf.Type
			if at, ok := cur.(*dwarf.ArrayType); ok && sliceStart && i == 0 {
				elem = strip(at.Type)
			} else {
				st, ok := cur.(*dwarf.StructType)
				if !ok || !strings.HasPrefix(st.StructName, "[]") {
					return "", fs, fmt.Errorf("%s: スライスでない", t[0])
				}
				// スライスの見出し（array, len, cap）の array をたどる
				steps = append(steps, acc)
				acc = 0
				elem = strip(strip(st.Field[0].Type).(*dwarf.PtrType).Type)
			}
			acc += uint64(idx) * uint64(elem.Size())
			cur = elem
		}
		if p, ok := cur.(*dwarf.PtrType); ok {
			_ = i
			steps = append(steps, acc)
			acc = 0
			cur = strip(p.Type)
		}
	}
	steps = append(steps, acc)
	if len(steps) > 4 {
		return "", fs, fmt.Errorf("%s: たどる段が %d で多すぎる", name, len(steps))
	}
	fs.N = uint32(len(steps))
	copy(fs.Off[:], steps)
	switch c := cur.(type) {
	case *dwarf.StructType:
		if c.StructName != "string" {
			return "", fs, fmt.Errorf("%s: 最後が %s（string か整数にする）", name, c.StructName)
		}
		fs.Kind = 0
	default:
		fs.Kind = 1
		fs.Size = uint32(cur.Size())
	}
	return name, fs, nil
}
