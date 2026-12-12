package binfo

import (
	"debug/dwarf"
	"fmt"
	"strings"
)

// attrGoRuntimeType は Go のリンカが型の項目に付ける DW_AT_go_runtime_type。runtime.types からの位置で、
// その型の型の記述子（runtime._type）の番地を表す。
const attrGoRuntimeType dwarf.Attr = 0x2904

// Type は、名前のある型（例: runtime.g、*main.owner）を返す。
func (b *Binary) Type(name string) (dwarf.Type, error) {
	off, ok := b.types[name]
	if !ok {
		return nil, fmt.Errorf("type %s: %w", name, ErrNotFound)
	}
	return b.dw.Type(off)
}

// RuntimeType は、型の名前を、その型の記述子（runtime._type）の番地に直す。interface の値の中身の型が合うかを
// 確かめるのに使う（docs/decisions/0008-probe-expressions.md の「.(型)」）。name は Delve の式と同じく、
// パッケージの最後の名前で書いた形（例: *etcdserverpb.TxnResponse）でも、完全なパスの形でもよい。
// 合う型が2つ以上あるときは誤りにする。
func (b *Binary) RuntimeType(name string) (uint64, dwarf.Type, error) {
	var hits []string
	for full := range b.types {
		if full == name || ShortTypeName(full) == name {
			hits = append(hits, full)
		}
	}
	switch {
	case len(hits) == 0:
		return 0, nil, fmt.Errorf("type %s: %w", name, ErrNotFound)
	case len(hits) > 1:
		return 0, nil, fmt.Errorf("type %s matches %d types %v", name, len(hits), hits)
	}
	if b.typesBase == 0 {
		return 0, nil, fmt.Errorf("no runtime.types symbol: %w", ErrNotFound)
	}
	r := b.dw.Reader()
	r.Seek(b.types[hits[0]])
	e, err := r.Next()
	if err != nil || e == nil {
		return 0, nil, fmt.Errorf("type %s: %w", name, ErrNotFound)
	}
	var off uint64
	switch v := e.Val(attrGoRuntimeType).(type) {
	case uint64:
		off = v
	case int64:
		off = uint64(v)
	default:
		return 0, nil, fmt.Errorf("type %s has no runtime type: %w", name, ErrNotFound)
	}
	t, err := b.dw.Type(e.Offset)
	if err != nil {
		return 0, nil, err
	}
	return b.typesBase + off, t, nil
}

// ShortTypeName は、型の名前のパッケージのパスを最後の名前だけにする
// （*go.etcd.io/etcd/api/v3/etcdserverpb.TxnResponse → *etcdserverpb.TxnResponse）。
func ShortTypeName(full string) string {
	stars := len(full) - len(strings.TrimLeft(full, "*"))
	rest := full[stars:]
	dot := strings.LastIndex(rest, ".")
	if dot < 0 {
		return full
	}
	pkg := rest[:dot]
	if slash := strings.LastIndex(pkg, "/"); slash >= 0 {
		pkg = pkg[slash+1:]
	}
	return full[:stars] + pkg + rest[dot:]
}

// Field は構造体のフィールドの位置と型。
type Field struct {
	Offset int64
	Type   dwarf.Type
}

// FieldOf は、構造体の型 t（typedef をたどる）のフィールド name を返す。小文字のフィールドも引ける。
func FieldOf(t dwarf.Type, name string) (Field, error) {
	st, ok := Underlying(t).(*dwarf.StructType)
	if !ok {
		return Field{}, fmt.Errorf("%s is not a struct", t)
	}
	for _, f := range st.Field {
		if f.Name == name {
			return Field{Offset: f.ByteOffset, Type: f.Type}, nil
		}
	}
	return Field{}, fmt.Errorf("%s has no field %s: %w", st.StructName, name, ErrNotFound)
}

// Underlying は typedef をたどった型を返す。
func Underlying(t dwarf.Type) dwarf.Type {
	for {
		td, ok := t.(*dwarf.TypedefType)
		if !ok {
			return t
		}
		t = td.Type
	}
}

// GoroutineField は、今の goroutine（runtime.g）の構造体のフィールドの位置を返す（例: goid、parentGoid）。
// 位置は Go の版で変わるので、毎回そのバイナリの DWARF から引く（0010 で、goid の位置は Go 1.24 だけ違った）。
func (b *Binary) GoroutineField(name string) (Field, error) {
	g, err := b.Type("runtime.g")
	if err != nil {
		return Field{}, err
	}
	return FieldOf(g, name)
}
