package binfo

import (
	"encoding/binary"
	"maps"
	"testing"
)

// testLayout は、小さくした型の記述子の形: kind(0)、tflag(1)、str(4)、大きさ 8。要素のポインタがそのあとに続く。
var testLayout = descriptorLayout{base: 0x1000, kind: 0, tflag: 1, str: 4, size: 8, sizes: map[goKind]int64{goPtr: 16, goStruct: 24}}

// image は、型の記述子と名前を並べたバイトを作る。位置 0 は「名前がない」を表すので使わない。
type image struct{ data []byte }

func (m *image) name(s string) uint32 {
	off := len(m.data)
	m.data = append(m.data, 0)
	m.data = binary.BigEndian.AppendUint16(m.data, uint16(len(s)))
	m.data = append(m.data, s...)
	return uint32(off)
}

// add は記述子を足して位置を返す。elems は要素の記述子の位置、extra は種類ごとの残りのバイト数、pkg はパッケージのパス。
func (m *image) add(kind goKind, flag uint8, str string, elems []uint32, extra int, pkg string) uint32 {
	strOff, pkgOff := m.name(str), uint32(0)
	if pkg != "" {
		pkgOff = m.name(pkg)
	}
	off := uint32(len(m.data))
	m.data = append(m.data, byte(kind)|1<<5, flag, 0, 0) // kind には、種類のほかのビットも入る
	m.data = binary.LittleEndian.AppendUint32(m.data, strOff)
	for _, e := range elems {
		m.data = binary.LittleEndian.AppendUint64(m.data, testLayout.base+uint64(e))
	}
	m.data = append(m.data, make([]byte, extra)...)
	m.data = binary.LittleEndian.AppendUint32(m.data, pkgOff)
	return off
}

func (m *image) links(offs ...uint32) []byte {
	var out []byte
	for _, o := range offs {
		out = binary.LittleEndian.AppendUint32(out, o)
	}
	return out
}

func TestDescriptorTable(t *testing.T) {
	m := &image{data: make([]byte, 8)}
	const named = tflagNamed | tflagUncommon
	str := m.add(24, tflagNamed|tflagExtraStar, "*string", nil, 0, "")
	pod := m.add(goStruct, named|tflagExtraStar, "*v1.Pod", nil, 16, "k8s.io/api/core/v1")
	dec := m.add(goStruct, named, "inf.Dec", nil, 16, "gopkg.in/inf.v0")
	code := m.add(2, named, "main.code", nil, 0, "main")
	fn := m.add(goFunc, 0, "func()", nil, 0, "")
	list := m.add(goSlice, named, "main.list", []uint32{str}, 0, "main") // testLayout に大きさのない種類の、名前のある型
	ptr := func(e uint32, s string) uint32 { return m.add(goPtr, 0, s, []uint32{e}, 0, "") }
	pStr, pPod, pDec, pCode, pFn, pList := ptr(str, "*string"), ptr(pod, "*v1.Pod"), ptr(dec, "*inf.Dec"), ptr(code, "*main.code"), ptr(fn, "*func()"), ptr(list, "*main.list")
	pods := m.add(goSlice, 0, "[]*v1.Pod", []uint32{pPod}, 0, "")
	byName := m.add(goMap, 0, "map[string]v1.Pod", []uint32{str, pod}, 0, "")
	any := m.add(goInterface, 0, "interface {}", nil, 0, "")
	anys := m.add(goSlice, 0, "[]interface {}", []uint32{any}, 0, "")
	// 関数の中で宣言した同じ名前の型。どちらの記述子か決められない。
	local1, local2 := m.add(goStruct, named, "main.local", nil, 16, "main"), m.add(goStruct, named, "main.local", nil, 16, "main")
	pLocal1, pLocal2 := ptr(local1, "*main.local"), ptr(local2, "*main.local")

	got := descriptorTable(m.data, m.links(pStr, pPod, pDec, pCode, pFn, pList, pods, byName, anys, pLocal1, pLocal2, 1<<30), testLayout)
	want := map[string]uint64{
		"string": uint64(str), "*string": uint64(pStr),
		"k8s.io/api/core/v1.Pod": uint64(pod), "*k8s.io/api/core/v1.Pod": uint64(pPod),
		"gopkg.in/inf%2ev0.Dec": uint64(dec), "*gopkg.in/inf%2ev0.Dec": uint64(pDec),
		"main.code": uint64(code), "*main.code": uint64(pCode),
		"[]*k8s.io/api/core/v1.Pod":         uint64(pods),
		"map[string]k8s.io/api/core/v1.Pod": uint64(byName),
		"[]interface {}":                    uint64(anys),
	}
	if !maps.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

// 途中で切れた中身や、自分を指すポインタの型でも、範囲の外を読まず、止まる。
func TestDescriptorTableBroken(t *testing.T) {
	m := &image{data: make([]byte, 8)}
	self := uint32(len(m.data)) + 3 + uint32(len("*T"))
	if got := m.add(goPtr, 0, "*T", []uint32{self}, 0, ""); got != self {
		t.Fatalf("the descriptor is at %d, want %d", got, self)
	}
	for n := range len(m.data) + 1 {
		if got := descriptorTable(m.data[:n], m.links(self), testLayout); len(got) != 0 {
			t.Errorf("%d bytes: got %v, want nothing", n, got)
		}
	}
}
