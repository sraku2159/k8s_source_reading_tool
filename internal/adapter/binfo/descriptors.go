package binfo

import (
	"debug/dwarf"
	"debug/elf"
	"encoding/binary"
	"maps"
	"strings"
)

// Go 1.10 以前のリンカーは、型の項目に DW_AT_go_runtime_type を付けない。そのバイナリでは、型の記述子（runtime._type）
// そのものをファイルの読み出し専用のセクションから読み、記述子に書いてある名前とパッケージのパスから、DWARF の型の名前を
// 組み立てて対応を作る。記述子の表（.typelink）は、名前のない型（ポインタ、スライス、map など）だけを並べるが、名前のある型は
// 必ずそのポインタの型も並ぶので、ポインタの先をたどると届く
// （https://github.com/golang/go/blob/go1.10.8/src/cmd/compile/internal/gc/reflect.go の dtypesym と dumptypestructs）。

// descriptorTable は、型の記述子の runtime.types からの位置を、その型の DWARF の名前から引く表にする。types は
// 記述子を置いたセクションのうち runtime.types からのバイト、links は .typelink の中身。同じ名前の記述子が2つ以上あれば、
// どちらの型か決められないので表に入れない。純粋な関数。
func descriptorTable(types, links []byte, l descriptorLayout) map[string]uint64 {
	r := descriptorReader{data: types, layout: l}
	out := map[string]uint64{}
	seen := map[uint64]bool{}
	ambiguous := map[string]bool{}
	for ; len(links) >= 4; links = links[4:] {
		for off, ok := uint64(binary.LittleEndian.Uint32(links)), true; ok && !seen[off]; off, ok = r.pointee(off) {
			seen[off] = true
			name, ok := r.name(off, 0)
			if !ok {
				continue
			}
			_, dup := out[name]
			ambiguous[name] = ambiguous[name] || dup
			out[name] = off
		}
	}
	maps.DeleteFunc(out, func(name string, _ uint64) bool { return ambiguous[name] })
	return out
}

// goKind は、型の記述子の kind に入っている種類（reflect.Kind と同じ番号）。
type goKind uint8

const (
	goArray     goKind = 17
	goChan      goKind = 18
	goFunc      goKind = 19
	goInterface goKind = 20
	goMap       goKind = 21
	goPtr       goKind = 22
	goSlice     goKind = 23
	goStruct    goKind = 25
	goKindMask  goKind = 1<<5 - 1
)

// 型の記述子の tflag のビット（https://github.com/golang/go/blob/go1.10.8/src/reflect/type.go#L268-L288）。
const (
	tflagUncommon  = 1 << 0
	tflagExtraStar = 1 << 1
	tflagNamed     = 1 << 2
)

// descriptorLayout は、型の記述子の中の位置。Go のバージョンで変わるので、バイナリの DWARF から引く。
type descriptorLayout struct {
	base             uint64 // runtime.types のアドレス
	tflag, kind, str int64  // runtime._type の項目
	size             int64  // runtime._type の大きさ
	// sizes は、種類ごとの記述子の大きさ。その直後に、パッケージのパスを持つ uncommontype が続く。runtime._type だけの
	// 種類（整数や文字列）は入れない。DWARF にない種類も入れず、その種類の名前のある型は、パスが分からないので対応を作らない。
	sizes map[goKind]int64
}

// descriptorStructs は、runtime._type のあとに項目が続く種類の、記述子の構造体の名前。runtime と reflect の構造体は同じ形で、
// 古いリンカーの DWARF には、使っているほうだけが出る。
var descriptorStructs = map[goKind][2]string{
	goArray:     {"runtime.arraytype", "reflect.arrayType"},
	goChan:      {"runtime.chantype", "reflect.chanType"},
	goFunc:      {"runtime.functype", "reflect.funcType"},
	goInterface: {"runtime.interfacetype", "reflect.interfaceType"},
	goMap:       {"runtime.maptype", "reflect.mapType"},
	goPtr:       {"runtime.ptrtype", "reflect.ptrType"},
	goSlice:     {"runtime.slicetype", "reflect.sliceType"},
	goStruct:    {"runtime.structtype", "reflect.structType"},
}

// descriptorLayout は、型の記述子の中の位置を DWARF から引く。runtime._type が分からなければ false。
func (b *Binary) descriptorLayout() (descriptorLayout, bool) {
	t, err := b.Type("runtime._type")
	if err != nil {
		return descriptorLayout{}, false
	}
	l := descriptorLayout{base: b.typesBase, sizes: map[goKind]int64{}}
	for name, at := range map[string]*int64{"tflag": &l.tflag, "kind": &l.kind, "str": &l.str} {
		f, err := FieldOf(t, name)
		if err != nil {
			return descriptorLayout{}, false
		}
		*at = f.Offset
	}
	size, ok := SizeOf(t)
	if !ok {
		return descriptorLayout{}, false
	}
	l.size = size
	for kind, names := range descriptorStructs {
		for _, name := range names {
			if st, err := b.Type(name); err == nil {
				if n, ok := SizeOf(st); ok {
					l.sizes[kind] = n
					break
				}
			}
		}
	}
	return l, true
}

// descriptorReader は、型の記述子を並べたバイト data（先頭が runtime.types）を読む。壊れた値を読んでも範囲の外には出ない。
type descriptorReader struct {
	data   []byte
	layout descriptorLayout
}

func (r descriptorReader) at(off uint64, n int) ([]byte, bool) {
	if off > uint64(len(r.data)) || uint64(n) > uint64(len(r.data))-off {
		return nil, false
	}
	return r.data[off:][:n], true
}

func (r descriptorReader) byteAt(off uint64) (uint8, bool) {
	b, ok := r.at(off, 1)
	if !ok {
		return 0, false
	}
	return b[0], true
}

// kind は、位置 off の記述子の種類。
func (r descriptorReader) kind(off uint64) (goKind, bool) {
	k, ok := r.byteAt(off + uint64(r.layout.kind))
	return goKind(k) & goKindMask, ok
}

// elem は、位置 off の記述子の、runtime._type のあとの i 番目のポインタが指す記述子の位置。
func (r descriptorReader) elem(off uint64, i int) (uint64, bool) {
	b, ok := r.at(off+uint64(r.layout.size)+uint64(8*i), 8)
	if !ok {
		return 0, false
	}
	p := binary.LittleEndian.Uint64(b)
	return p - r.layout.base, p >= r.layout.base
}

// pointee は、位置 off の記述子がポインタの型なら、参照先の型の記述子の位置を返す。
func (r descriptorReader) pointee(off uint64) (uint64, bool) {
	if k, ok := r.kind(off); !ok || k != goPtr {
		return 0, false
	}
	return r.elem(off, 0)
}

// text は、位置 at の nameOff が指す名前。名前は、フラグの1バイト、ビッグエンディアンの長さ2バイト、中身の順に並ぶ
// （https://github.com/golang/go/blob/go1.10.8/src/reflect/type.go の name。長さの形が変わった Go 1.17 からは、
// DW_AT_go_runtime_type があるので、ここでは読まない）。
func (r descriptorReader) text(at uint64) (string, bool) {
	b, ok := r.at(at, 4)
	if !ok {
		return "", false
	}
	off := uint64(binary.LittleEndian.Uint32(b))
	if off == 0 {
		return "", true
	}
	head, ok := r.at(off, 3)
	if !ok {
		return "", false
	}
	s, ok := r.at(off+3, int(binary.BigEndian.Uint16(head[1:])))
	return string(s), ok
}

// maxTypeNesting は、名前を組み立てるときに要素の型をたどる回数の上限（壊れた記述子で止まらなくならないため）。
const maxTypeNesting = 16

// name は、位置 off の記述子の型の、DWARF での名前。名前を組み立てられない種類（名前のない構造体、func、chan、配列）と、
// パッケージのパスが分からない型は false。
func (r descriptorReader) name(off uint64, nesting int) (string, bool) {
	kind, ok1 := r.kind(off)
	flag, ok2 := r.byteAt(off + uint64(r.layout.tflag))
	str, ok3 := r.text(off + uint64(r.layout.str))
	if !ok1 || !ok2 || !ok3 || nesting > maxTypeNesting {
		return "", false
	}
	if flag&tflagExtraStar != 0 {
		str = strings.TrimPrefix(str, "*")
	}
	if flag&tflagNamed != 0 {
		return r.named(off, kind, flag, str)
	}
	elem := func(i int) (string, bool) {
		e, ok := r.elem(off, i)
		if !ok {
			return "", false
		}
		return r.name(e, nesting+1)
	}
	switch kind {
	case goPtr:
		e, ok := elem(0)
		return "*" + e, ok
	case goSlice:
		e, ok := elem(0)
		return "[]" + e, ok
	case goMap:
		k, ok1 := elem(0)
		e, ok2 := elem(1)
		return "map[" + k + "]" + e, ok1 && ok2
	case goInterface:
		return str, str == "interface {}"
	}
	return "", false
}

// named は、名前のある型の名前。str はパッケージの最後の名前で書いた名前（例: v1.Pod）で、組み込みの型（string など）には
// パッケージがない。
func (r descriptorReader) named(off uint64, kind goKind, flag uint8, str string) (string, bool) {
	dot := strings.LastIndexByte(str, '.')
	if dot < 0 {
		return str, true
	}
	size, ok := r.layout.sizes[kind]
	if _, extended := descriptorStructs[kind]; !extended {
		size, ok = r.layout.size, true
	}
	if !ok || flag&tflagUncommon == 0 {
		return "", false
	}
	pkg, ok := r.text(off + uint64(size)) // uncommontype の先頭の項目が pkgpath
	if !ok || pkg == "" {
		return "", false
	}
	return escapePkgPath(pkg) + str[dot:], true
}

// escapePkgPath は、パッケージのパスを、リンカーがシンボルの名前に書く形にする（最後の / のあとの . などを %xx にする。
// 例: gopkg.in/inf.v0 → gopkg.in/inf%2ev0。https://github.com/golang/go/blob/go1.10.8/src/cmd/internal/objabi/path.go）。
func escapePkgPath(path string) string {
	const hex = "0123456789abcdef"
	slash := strings.LastIndexByte(path, '/')
	var w strings.Builder
	for i := range len(path) {
		c := path[i]
		if c <= ' ' || c == '%' || c == '"' || c >= 0x7f || c == '.' && i > slash {
			w.WriteByte('%')
			w.WriteByte(hex[c>>4])
			w.WriteByte(hex[c&0xf])
			continue
		}
		w.WriteByte(c)
	}
	return w.String()
}

// readDescriptors は、DW_AT_go_runtime_type のないバイナリで、型の記述子から、DWARF の型の項目と記述子の位置の対応を作る。
// 記述子を読めなければ空のまま（interface の中身の型が分からないだけで、ほかの値は読める）。
func (b *Binary) readDescriptors() {
	l, ok := b.descriptorLayout()
	links := b.f.Section(".typelink")
	i := sectionOf(b.f, b.typesBase)
	if !ok || links == nil || i < 0 {
		return
	}
	offs, err1 := links.Data()
	data, err2 := b.f.Sections[i].Data()
	if err1 != nil || err2 != nil {
		return
	}
	b.descriptors = map[dwarf.Offset]uint64{}
	for name, off := range descriptorTable(data[b.typesBase-b.f.Sections[i].Addr:], offs, l) {
		if t, ok := b.types[name]; ok {
			b.descriptors[t], b.rtypes[off] = off, t
		}
	}
}

// sectionOf は、アドレス addr の中身を持つセクションの番号。なければ -1。
func sectionOf(f *elf.File, addr uint64) int {
	for i, s := range f.Sections {
		if s.Type == elf.SHT_PROGBITS && s.Flags&elf.SHF_ALLOC != 0 && s.Addr <= addr && addr-s.Addr < s.Size {
			return i
		}
	}
	return -1
}
