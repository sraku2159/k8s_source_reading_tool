//go:build linux

package uprobe

import (
	"encoding/binary"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
)

// rec は、eBPF のプログラムが送る記録の中身（data に詰める3つの部分）。
type rec struct {
	stack []uint64
	nstk  int64 // 0 なら len(stack)*8
	strs  map[uint16]string
	order []uint16
	slots []expr.Slot
}

// bytes は、eBPF のプログラムと同じ形で記録を作る。
func (c rec) bytes() []byte {
	le := binary.LittleEndian
	b := make([]byte, recordHead)
	le.PutUint32(b[24:], 7) // probe
	nstk := c.nstk
	if nstk == 0 {
		nstk = int64(8 * len(c.stack))
	}
	le.PutUint64(b[40:], uint64(nstk))
	for _, v := range c.stack {
		b = le.AppendUint64(b, v)
	}
	used := len(b)
	for _, i := range c.order {
		s := c.strs[i]
		h := make([]byte, strHdr)
		le.PutUint16(h, i)
		le.PutUint32(h[4:], uint32(len(s)))
		b = append(append(b, h...), s...)
		for len(b)%8 != 0 {
			b = append(b, 0)
		}
	}
	le.PutUint64(b[48:], uint64(len(b)-used))
	le.PutUint32(b[28:], uint32(len(c.slots)))
	for i, s := range c.slots {
		b = le.AppendUint64(b, s.V)
		if s.OK {
			off := recordHead - 8*(nslots/64) + 8*(i/64)
			le.PutUint64(b[off:], le.Uint64(b[off:])|1<<(i%64))
		}
	}
	return b
}

func TestDecodePackedRecord(t *testing.T) {
	slots := make([]expr.Slot, 70)
	slots[0] = expr.Slot{V: 11, OK: true}
	slots[1] = expr.Slot{V: 99} // 読めなかった値の場所は値が残っていても OK にしない
	slots[69] = expr.Slot{V: 12, OK: true}
	r, err := decode(rec{
		stack: []uint64{0x401000, 0x402000, 0x403000},
		strs:  map[uint16]string{3: "abc", 0: "", 47: "0123456789"},
		order: []uint16{3, 0, 47},
		slots: slots,
	}.bytes())
	if err != nil {
		t.Fatal(err)
	}
	if r.Probe != 7 || len(r.Stack) != 3 || r.Stack[0] != 0x401000 || r.Stack[2] != 0x403000 {
		t.Errorf("probe %d, stack %#x", r.Probe, r.Stack)
	}
	if len(r.Frame.Slots) != len(slots) {
		t.Fatalf("%d slots, want %d", len(r.Frame.Slots), len(slots))
	}
	for i, want := range slots {
		if got := r.Frame.Slots[i]; got != want {
			t.Errorf("slot %d = %+v, want %+v", i, got, want)
		}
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
}

func TestDecodeEmptyParts(t *testing.T) {
	// スタックが取れず（nstack が負）、文字列も値の場所もない記録。
	r, err := decode(rec{nstk: -14}.bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Stack) != 0 || len(r.Frame.Slots) != 0 || r.Frame.Strings[0] != nil {
		t.Errorf("stack %v, slots %v, string 0 %v", r.Stack, r.Frame.Slots, r.Frame.Strings[0])
	}
}

func TestDecodeRejectsBadRecords(t *testing.T) {
	le := binary.LittleEndian
	good := rec{stack: []uint64{1}, strs: map[uint16]string{1: "abcdefgh"}, order: []uint16{1}, slots: make([]expr.Slot, 2)}
	strs := recordHead + 8 // good の文字列の見出しの位置
	edit := func(f func(b []byte) []byte) []byte { return f(good.bytes()) }
	bad := map[string][]byte{
		"short":     good.bytes()[:recordHead-1],
		"longer":    edit(func(b []byte) []byte { return append(b, make([]byte, 8)...) }),
		"shorter":   edit(func(b []byte) []byte { return b[:len(b)-8] }),
		"slots":     edit(func(b []byte) []byte { le.PutUint32(b[28:], nslots+1); return b }),
		"stack odd": edit(func(b []byte) []byte { le.PutUint64(b[40:], 4); return b }),
		"stack big": rec{nstk: 8*nstack + 8, stack: make([]uint64, nstack+1)}.bytes(),
		"used big":  edit(func(b []byte) []byte { le.PutUint64(b[48:], strArea+8); return b }),
		"index":     rec{strs: map[uint16]string{expr.MaxStrings: "x"}, order: []uint16{expr.MaxStrings}}.bytes(),
		"too long":  edit(func(b []byte) []byte { le.PutUint32(b[strs+4:], expr.MaxBytes+1); return b }),
		"past used": edit(func(b []byte) []byte { le.PutUint32(b[strs+4:], 9); return b }), // 中身が値の場所に食い込む
		"negative":  edit(func(b []byte) []byte { le.PutUint32(b[strs+4:], 0xffffffff); return b }),
		"truncated": rec{strs: map[uint16]string{}, slots: make([]expr.Slot, 1)}.bytes(),
	}
	// truncated: 文字列の部分が見出しより短い（used を 4 にし、その分値の場所を減らして長さは合わせる）。
	tr := bad["truncated"]
	le.PutUint64(tr[48:], 4)
	le.PutUint32(tr[28:], 0)
	bad["truncated"] = append(tr[:len(tr)-8], 0, 0, 0, 0)
	for name, b := range bad {
		if _, err := decode(b); err == nil {
			t.Errorf("%s: decode accepted a bad record", name)
		}
	}
	if _, err := decode(good.bytes()); err != nil {
		t.Errorf("good record: %v", err)
	}
}
