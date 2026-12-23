package binfo_test

import (
	"debug/dwarf"
	"errors"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
)

// Go 1.9 以前の DWARF は func の型に大きさを書かず、debug/dwarf は -1 を返す。
func TestSizeOf(t *testing.T) {
	common := func(size int64) dwarf.CommonType { return dwarf.CommonType{ByteSize: size} }
	integer := &dwarf.IntType{BasicType: dwarf.BasicType{CommonType: common(4)}}
	oldFunc := &dwarf.FuncType{CommonType: common(-1)}
	unknown := &dwarf.UnspecifiedType{BasicType: dwarf.BasicType{CommonType: common(-1)}}
	for _, tc := range []struct {
		name string
		t    dwarf.Type
		size int64
		ok   bool
	}{
		{"int32", integer, 4, true},
		{"empty struct", &dwarf.StructType{CommonType: common(0)}, 0, true},
		{"func without a size", oldFunc, 8, true},
		{"func with a size", &dwarf.FuncType{CommonType: common(8)}, 8, true},
		{"typedef of func without a size", &dwarf.TypedefType{Type: oldFunc}, 8, true},
		{"array of funcs without a size", &dwarf.ArrayType{Type: oldFunc, Count: 3}, 24, true},
		{"array of int32", &dwarf.ArrayType{Type: integer, Count: 3}, 12, true},
		{"array of unknown length", &dwarf.ArrayType{Type: integer, Count: -1}, 0, false},
		{"array of a type without a size", &dwarf.ArrayType{Type: unknown, Count: 3}, 0, false},
		{"type without a size", unknown, 0, false},
		{"no type", nil, 0, false},
	} {
		if size, ok := binfo.SizeOf(tc.t); size != tc.size || ok != tc.ok {
			t.Errorf("%s: got %d, %v, want %d, %v", tc.name, size, ok, tc.size, tc.ok)
		}
	}
}

// Go 1.8 以前の DWARF は、埋め込みのフィールドの名前を型のパス全体で書く。
func TestFieldOfEmbedded(t *testing.T) {
	const meta = "k8s.io/kubernetes/vendor/k8s.io/apimachinery/pkg/apis/meta/v1."
	fields := func(names ...string) *dwarf.StructType {
		st := &dwarf.StructType{StructName: "main.pod"}
		for i, n := range names {
			st.Field = append(st.Field, &dwarf.StructField{Name: n, ByteOffset: int64(8 * i)})
		}
		return st
	}
	for _, tc := range []struct {
		name   string
		st     *dwarf.StructType
		field  string
		offset int64
		err    string // 空なら見つかる
	}{
		{"short name", fields("TypeMeta", "ObjectMeta"), "ObjectMeta", 8, ""},
		{"path of the type", fields(meta+"TypeMeta", meta+"ObjectMeta", "Spec"), "ObjectMeta", 8, ""},
		{"path of a pointer", fields("Spec", "*"+meta+"ObjectMeta"), "ObjectMeta", 8, ""},
		{"the exact name wins", fields(meta+"ObjectMeta", "ObjectMeta"), "ObjectMeta", 8, ""},
		{"two paths", fields("a/v1.ObjectMeta", "b/v1.ObjectMeta"), "ObjectMeta", 0, "2 fields that match ObjectMeta: a/v1.ObjectMeta, b/v1.ObjectMeta"},
		{"no field", fields(meta + "ObjectMeta"), "Meta", 0, "no field Meta"},
		{"a name made by the compiler", fields(".F"), "F", 0, "no field F"},
	} {
		f, err := binfo.FieldOf(tc.st, tc.field)
		switch {
		case tc.err == "" && (err != nil || f.Offset != tc.offset):
			t.Errorf("%s: got offset %d, %v, want %d", tc.name, f.Offset, err, tc.offset)
		case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("%s: got error %v, want %q", tc.name, err, tc.err)
		}
	}
	if _, err := binfo.FieldOf(fields("Spec"), "Status"); !errors.Is(err, binfo.ErrNotFound) {
		t.Errorf("got error %v, want ErrNotFound", err)
	}
}
