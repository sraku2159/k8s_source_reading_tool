package expr

import (
	"debug/dwarf"
	"encoding/binary"
	"testing"
)

// 値の Text の形を決めて確かめる（構造体、スライス、配列、文字列、ポインタ）。DWARF の型は、Go のコンパイラが
// 書く形を手で作る。

func intT() dwarf.Type {
	return &dwarf.IntType{BasicType: dwarf.BasicType{CommonType: dwarf.CommonType{ByteSize: 8, Name: "int"}}}
}

func byteT() dwarf.Type {
	return &dwarf.UintType{BasicType: dwarf.BasicType{CommonType: dwarf.CommonType{ByteSize: 1, Name: "uint8"}}}
}

func ptrT(name string, to dwarf.Type) *dwarf.PtrType {
	return &dwarf.PtrType{CommonType: dwarf.CommonType{ByteSize: 8, Name: name}, Type: to}
}

func structT(name string, size int64, fields ...*dwarf.StructField) *dwarf.StructType {
	return &dwarf.StructType{CommonType: dwarf.CommonType{ByteSize: size}, StructName: name, Kind: "struct", Field: fields}
}

func field(name string, t dwarf.Type, off int64) *dwarf.StructField {
	return &dwarf.StructField{Name: name, Type: t, ByteOffset: off}
}

func stringT() dwarf.Type {
	return structT("string", 16, field("str", ptrT("*uint8", byteT()), 0), field("len", intT(), 8))
}

func sliceT(elem dwarf.Type) dwarf.Type {
	return structT("[]int", 24, field("array", ptrT("*int", elem), 0), field("len", intT(), 8), field("cap", intT(), 16))
}

func words(ws ...uint64) []byte {
	var b []byte
	for _, w := range ws {
		b = binary.LittleEndian.AppendUint64(b, w)
	}
	return b
}

func TestValueText(t *testing.T) {
	inner := structT("main.inner", 16, field("A", intT(), 0), field("B", intT(), 8))
	outer := structT("main.outer", 64,
		field("N", intT(), 0),
		field("In", inner, 8),
		field("S", stringT(), 24),
		field("L", sliceT(intT()), 40))
	deep := structT("main.deep", 64, field("O", outer, 0))
	arr := &dwarf.ArrayType{CommonType: dwarf.CommonType{ByteSize: 8 * 20, Name: "[20]int"}, Type: intT(), Count: 20}
	many := make([]uint64, 20)
	for i := range many {
		many[i] = uint64(i)
	}
	str := []byte("hello")
	elems := words(7, 8, 9)
	d := decoder{}
	cases := []struct {
		name string
		t    dwarf.Type
		b    []byte
		tg   *followed
		want string
	}{
		{"int", intT(), words(42), nil, "42"},
		{"struct", inner, words(1, 2), nil, "main.inner {A: 1, B: 2}"},
		{"empty struct", structT("main.empty", 0), nil, nil, "main.empty {}"},
		{"nested and not read", outer, words(3, 4, 5, 0x1000, 5, 0x2000, 3, 3), nil,
			"main.outer {N: 3, In: main.inner {A: 4, B: 5}, S: (string len 5, not read), L: []int len: 3, cap: 3, (not read)}"},
		{"too deep", deep, words(3, 4, 5, 0x1000, 5, 0x2000, 3, 3), nil,
			"main.deep {O: main.outer {N: 3, In: main.inner {...}, S: (string len 5, not read), L: []int len: 3, cap: 3, (not read)}}"},
		{"cut struct", inner, words(1), nil, "main.inner {A: 1, B: (unreadable " + reasonTruncated + ")}"},
		{"array", arr, words(many...), nil, "[0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,...+4 more]"},
		{"empty array", &dwarf.ArrayType{CommonType: dwarf.CommonType{ByteSize: 0, Name: "[0]int"}, Type: intT(), Count: 0}, []byte{0}, nil, "[]"},
		{"string", stringT(), words(0x3000, 5), &followed{bytes: str}, `"hello"`},
		{"cut string", stringT(), words(0x3000, 9), &followed{bytes: str}, `"hello...+4 more"`},
		{"slice", sliceT(intT()), words(0x4000, 3, 4), &followed{bytes: elems}, "[]int len: 3, cap: 4, [7,8,9]"},
		{"cut slice", sliceT(intT()), words(0x4000, 5, 5), &followed{bytes: elems}, "[]int len: 5, cap: 5, [7,8,9,(unreadable " + reasonTruncated + "),(unreadable " + reasonTruncated + ")]"},
		{"nil slice", sliceT(intT()), words(0, 0, 0), nil, "[]int len: 0, cap: 0, nil"},
		{"pointer", ptrT("*main.inner", inner), words(0x5000), &followed{bytes: words(1, 2)}, "*main.inner {A: 1, B: 2}"},
		{"nil pointer", ptrT("*main.inner", inner), words(0), nil, "nil"},
	}
	for _, c := range cases {
		got := d.value("v", c.t, c.b, 0, c.tg, loc{}).Text
		if got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

func BenchmarkValueText(b *testing.B) {
	inner := structT("main.inner", 16, field("A", intT(), 0), field("B", intT(), 8))
	outer := structT("main.outer", 64,
		field("N", intT(), 0), field("In", inner, 8), field("S", stringT(), 24), field("L", sliceT(intT()), 40))
	p := ptrT("*main.outer", outer)
	target := words(3, 4, 5, 0x1000, 5, 0x2000, 3, 3)
	d := decoder{}
	b.ReportAllocs()
	for b.Loop() {
		_ = d.value("v", p, words(0x5000), 0, &followed{bytes: target}, loc{})
	}
}
