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
	return b.typeOf(off)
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
	off, ok := runtimeTypeOffset(e)
	if !ok {
		return 0, nil, fmt.Errorf("type %s has no runtime type: %w", name, ErrNotFound)
	}
	t, err := b.typeOf(e.Offset)
	if err != nil {
		return 0, nil, err
	}
	return b.typesBase + off, t, nil
}

// typeOf は DWARF の項目の型を読む。debug/dwarf の Data.Type は型を覚えておく表を錠なしで書き換えるので、
// 並行に呼んでよいよう錠をかける（イベントを読むときに TypeAt が、SetProbes と並んで呼ばれる）。
func (b *Binary) typeOf(off dwarf.Offset) (dwarf.Type, error) {
	b.typeMu.Lock()
	defer b.typeMu.Unlock()
	return b.dw.Type(off)
}

func runtimeTypeOffset(e *dwarf.Entry) (uint64, bool) {
	switch v := e.Val(attrGoRuntimeType).(type) {
	case uint64:
		return v, true
	case int64:
		return uint64(v), true
	}
	return 0, false
}

// TypeAt は、型の記述子（runtime._type）の番地 addr の型を返す（RuntimeType の逆）。interface の値の中身の型を
// 名前にするのに使う。
func (b *Binary) TypeAt(addr uint64) (dwarf.Type, bool) {
	if b.typesBase == 0 || addr < b.typesBase {
		return nil, false
	}
	off, ok := b.rtypes[addr-b.typesBase]
	if !ok {
		return nil, false
	}
	t, err := b.typeOf(off)
	return t, err == nil
}

// ShortTypeName は、型の名前のパッケージのパスを最後の名前だけにする
// （*go.etcd.io/etcd/api/v3/etcdserverpb.TxnResponse → *etcdserverpb.TxnResponse）。名前のある型とそのポインタだけを
// 短くし、スライス、配列、map などの型（*[]k8s.io/kubernetes/pkg/apis/core.Pod）はそのまま返す。式の型の確かめに
// 書けるのは名前のある型とそのポインタだけ（api/expr/v1/grammar.ebnf の Type）なので、短くすると、要素の型と同じ
// 短い名前になって見分けられなくなる。
func ShortTypeName(full string) string {
	stars := len(full) - len(strings.TrimLeft(full, "*"))
	rest := full[stars:]
	dot := strings.LastIndex(rest, ".")
	if dot < 0 || strings.ContainsAny(rest[:dot], "[]{}() ") {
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
