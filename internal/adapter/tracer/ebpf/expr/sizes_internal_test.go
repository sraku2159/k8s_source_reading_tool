package expr

import (
	"debug/dwarf"
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/space"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 古い Go のバイナリの DWARF にある形の型。func は大きさがなく、埋め込みのフィールドの名前は型のパス全体になる。
var (
	oldInt     = &dwarf.IntType{BasicType: dwarf.BasicType{CommonType: dwarf.CommonType{ByteSize: 8, Name: "int"}}}
	oldFunc    = &dwarf.TypedefType{CommonType: dwarf.CommonType{Name: "func() error"}, Type: &dwarf.FuncType{CommonType: dwarf.CommonType{ByteSize: -1}}}
	oldUnsized = &dwarf.UnspecifiedType{BasicType: dwarf.BasicType{CommonType: dwarf.CommonType{ByteSize: -1, Name: "main.opaque"}}}
	oldMeta    = &dwarf.StructType{CommonType: dwarf.CommonType{ByteSize: 8}, StructName: "k8s.io/meta/v1.Meta", Field: []*dwarf.StructField{{Name: "Gen", Type: oldInt}}}
	oldPod     = &dwarf.StructType{CommonType: dwarf.CommonType{ByteSize: 40}, StructName: "main.pod", Field: []*dwarf.StructField{
		{Name: "k8s.io/meta/v1.Meta", Type: oldMeta},
		{Name: "Hook", Type: oldFunc, ByteOffset: 8},
		{Name: "Opaque", Type: oldUnsized, ByteOffset: 16},
		{Name: "Replicas", Type: oldInt, ByteOffset: 24},
		{Name: "Last", Type: oldFunc, ByteOffset: 32},
	}}
)

// 大きさの分からない型の値だけを、理由のある読めない値にし、同じ構造体のほかのフィールドは読む。
func TestDecodeTypesWithoutSize(t *testing.T) {
	b := make([]byte, 40)
	b[0], b[8], b[24] = 7, 0x10, 3
	got := decoder{}.value("p", oldPod, b, 0, nil, loc{})
	want := "main.pod {Meta: k8s.io/meta/v1.Meta {Gen: 7}, Hook: func() error 0x10, Opaque: (unreadable " + reasonNoSize + "), Replicas: 3, Last: nil}"
	if got.Text != want {
		t.Errorf("got  %s\nwant %s", got.Text, want)
	}
	// 途中までしかコピーしていないとき。コピーした範囲の先のフィールドは、コピーしていない理由になる。
	for n := 1; n < len(b); n++ {
		v := decoder{}.value("p", oldPod, b[:n], 0, nil, loc{})
		if len(v.Children) != len(oldPod.Field) {
			t.Fatalf("%d bytes: got %d fields, want %d", n, len(v.Children), len(oldPod.Field))
		}
		if last := v.Children[len(v.Children)-1]; last.Unreadable != reasonTruncated {
			t.Errorf("%d bytes: Last is unreadable because of %q, want %q", n, last.Unreadable, reasonTruncated)
		}
	}
}

// 型の記述子を読めないときに、interface の data に値を直接置くとみなす型。map と chan は、DWARF ではポインタの typedef になる。
func TestDirectShape(t *testing.T) {
	pointer := &dwarf.PtrType{CommonType: dwarf.CommonType{ByteSize: 8}, Type: oldInt}
	one := func(e dwarf.Type) dwarf.Type {
		return &dwarf.StructType{CommonType: dwarf.CommonType{ByteSize: 8}, StructName: "main.one", Field: []*dwarf.StructField{{Name: "F", Type: e}}}
	}
	for name, tc := range map[string]struct {
		t    dwarf.Type
		want bool
	}{
		"int":                      {oldInt, false},
		"pointer":                  {pointer, true},
		"map":                      {&dwarf.TypedefType{CommonType: dwarf.CommonType{Name: "map[string]int"}, Type: pointer}, true},
		"func":                     {oldFunc, true},
		"struct with only a func":  {one(oldFunc), true},
		"struct with only an int":  {one(oldInt), false},
		"struct with other fields": {oldPod, false},
		"array of one func":        {&dwarf.ArrayType{Count: 1, Type: oldFunc}, true},
	} {
		if got := directShape(tc.t); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

// 大きさの分からない型の変数、ポインタの先、スライスの要素があっても、手順を作れて、ほかの変数は読める。
func TestPlanTypesWithoutSize(t *testing.T) {
	word := func(reg int) binfo.Location { return binfo.Location{Pieces: []binfo.Piece{{InReg: true, Reg: reg}}} }
	pointer := func(e dwarf.Type) dwarf.Type {
		return &dwarf.PtrType{CommonType: dwarf.CommonType{ByteSize: 8}, Type: e}
	}
	slice := &dwarf.StructType{CommonType: dwarf.CommonType{ByteSize: 24}, StructName: "[]main.opaque", Field: []*dwarf.StructField{
		{Name: "array", Type: pointer(oldUnsized)}, {Name: "len", Type: oldInt, ByteOffset: 8}, {Name: "cap", Type: oldInt, ByteOffset: 16},
	}}
	vars := []binfo.Var{
		{Name: "opaque", Type: oldUnsized, Loc: word(0)},
		{Name: "p", Type: pointer(oldUnsized), Loc: word(1)},
		{Name: "s", Type: slice, Loc: binfo.Location{Pieces: []binfo.Piece{{InReg: true, Reg: 2, Size: 8}, {InReg: true, Reg: 3, Size: 8}, {InReg: true, Reg: 4, Size: 8}}}},
		{Name: "hook", Type: oldFunc, Loc: word(5)},
		{Name: "n", Type: oldInt, Loc: word(6)},
		{Name: "&moved", Type: pointer(oldUnsized), Loc: word(1)},
	}
	regs := []uint64{1, 0x20, 0x30, 2, 2, 0x40, 9}
	want := []domain.Value{
		{Name: "opaque", Unreadable: reasonNoSize},
		{Name: "p", Text: "(*main.opaque)(0x20)"},
		{Name: "s", Text: "[]main.opaque len: 2, cap: 2, (not read)"},
		{Name: "hook", Text: "func() error 0x40"},
		{Name: "n", Text: "9"},
		{Name: "moved", Unreadable: reasonNoSize},
	}
	for _, opts := range [][]ValuesOption{nil, {Deep()}} {
		p, err := CompileWithValues(&binfo.Binary{Arch: binfo.AMD64}, vars, "", nil, opts...)
		if err != nil {
			t.Fatal(err)
		}
		got := p.Values(Run(p, regs, noMemory{}), 0, space.Classifier{}).Locals
		for i, w := range want {
			if got[i].Name != w.Name || got[i].Text != w.Text || got[i].Unreadable != w.Unreadable {
				t.Errorf("deep %v: got %s = %q (unreadable %q), want %q (unreadable %q)", len(opts) > 0, got[i].Name, got[i].Text, got[i].Unreadable, w.Text, w.Unreadable)
			}
		}
	}
	// 式で読もうとしたときは、理由のあるエラーで断る。
	for _, x := range []string{"opaque", "p.X", "s[0]"} {
		if _, err := Compile(&binfo.Binary{Arch: binfo.AMD64}, vars, "", []string{x}); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: got error %v, want ErrInvalidArgument", x, err)
		}
	}
}

// 構造体を指すポインタの型の名前に struct を付けない。文字列とスライスを指すポインタの名前は、前からの形のまま変えない。
func TestPointerTypeName(t *testing.T) {
	pointer := func(e dwarf.Type) dwarf.Type { return &dwarf.PtrType{Type: e} }
	builtin := func(name string) dwarf.Type {
		return &dwarf.StructType{StructName: name, Kind: "struct", Field: []*dwarf.StructField{{Name: "str"}, {Name: "len", Type: oldInt}}}
	}
	pod := &dwarf.StructType{StructName: "main.pod", Kind: "struct"}
	for _, tc := range []struct {
		typ  dwarf.Type
		want string
	}{
		{pointer(pod), "*main.pod"},
		{pointer(pointer(pod)), "**main.pod"},
		{pointer(&dwarf.TypedefType{CommonType: dwarf.CommonType{Name: "main.pod"}, Type: pod}), "*main.pod"},
		{pointer(builtin("string")), "*struct string"},
		{pointer(oldInt), "*int"},
	} {
		if got := typeName(tc.typ); got != tc.want {
			t.Errorf("got %s, want %s", got, tc.want)
		}
	}
}

// noMemory は、どこも読めないメモリ。
type noMemory struct{}

func (noMemory) ReadAt([]byte, int64) (int, error) { return 0, errors.New("no memory") }
