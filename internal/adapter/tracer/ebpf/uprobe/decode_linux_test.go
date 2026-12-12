//go:build linux

package uprobe

import (
	"encoding/binary"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
)

// record は、見出しのあとに文字列 strs（番号と中身）を eBPF のプログラムと同じ形で詰めた記録を作る。
func record(strs map[uint16]string, order []uint16) []byte {
	b := make([]byte, recordHead)
	var tail []byte
	for _, i := range order {
		s := strs[i]
		h := make([]byte, strHdr)
		binary.LittleEndian.PutUint16(h, i)
		binary.LittleEndian.PutUint32(h[4:], uint32(len(s)))
		tail = append(append(tail, h...), s...)
		for len(tail)%8 != 0 {
			tail = append(tail, 0)
		}
	}
	binary.LittleEndian.PutUint64(b[recordHead-8:], uint64(len(tail)))
	return append(b, tail...)
}

func TestDecodePackedStrings(t *testing.T) {
	r, err := decode(record(map[uint16]string{3: "abc", 0: "", 47: "0123456789"}, []uint16{3, 0, 47}))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Frame.Strings) != expr.MaxStrings {
		t.Fatalf("%d strings, want %d", len(r.Frame.Strings), expr.MaxStrings)
	}
	for i, want := range map[int]string{3: "abc", 0: "", 47: "0123456789"} {
		if got := r.Frame.Strings[i]; got == nil || string(got) != want {
			t.Errorf("string %d = %q, want %q", i, got, want)
		}
	}
	if r.Frame.Strings[1] != nil {
		t.Errorf("string 1 = %q, want nil (not copied)", r.Frame.Strings[1])
	}
	if r, err := decode(record(nil, nil)); err != nil || r.Frame.Strings[0] != nil {
		t.Errorf("record without strings: %v, %v", r.Frame.Strings[0], err)
	}
}

func TestDecodeRejectsBadRecords(t *testing.T) {
	good := record(map[uint16]string{1: "abcdefgh"}, []uint16{1})
	bad := map[string][]byte{
		"short":     good[:recordHead-1],
		"used":      append(append([]byte{}, good...), make([]byte, 8)...),
		"index":     record(map[uint16]string{expr.MaxStrings: "x"}, []uint16{expr.MaxStrings}),
		"truncated": func() []byte { b := record(map[uint16]string{1: "abcdefgh"}, []uint16{1}); return fix(b[:len(b)-1]) }(),
		"too long": func() []byte {
			b := append([]byte{}, good...)
			binary.LittleEndian.PutUint32(b[recordHead+4:], expr.MaxBytes+1)
			return b
		}(),
		"over area":  fix(make([]byte, recordHead+strArea+8)),
		"short head": fix(append(make([]byte, recordHead), 1, 2, 3)),
	}
	for name, b := range bad {
		if _, err := decode(b); err == nil {
			t.Errorf("%s: decode accepted a bad record", name)
		}
	}
}

// fix は used を記録の長さに合わせる（used 以外の壊れ方を確かめるため）。
func fix(b []byte) []byte {
	binary.LittleEndian.PutUint64(b[recordHead-8:], uint64(len(b)-recordHead))
	return b
}
