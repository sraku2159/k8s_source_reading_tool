package ebpfrec

import (
	"encoding/binary"
	"reflect"
	"testing"
)

func put(b []byte, off int, v uint64) { binary.LittleEndian.PutUint64(b[off:off+8], v) }

// syncDeployment の入口で BPF のプログラムが書く記録を、オフセットのとおりに組み立てる。
func deepRecord(key string, stack []uint64, lr uint64) []byte {
	b := make([]byte, DeepSize)
	put(b, OffTime, 123)
	put(b, OffCookie, 7)
	put(b, OffPidTgid, uint64(4242)<<32|4300)
	put(b, OffGoid, 1733)
	put(b, OffRegs+3*8, 0xc000123000) // R3: key のポインタ
	put(b, OffRegs+4*8, uint64(len(key)))
	put(b, OffLR, lr)
	copy(b[OffPtrs+3*PtrBytes:], key)
	put(b, OffStackN, uint64(len(stack)*8))
	for i, pc := range stack {
		put(b, OffStack+i*8, pc)
	}
	return b
}

func TestDecodeDeep(t *testing.T) {
	b := deepRecord("to/trace-overhead-01", []uint64{0x1000, 0x3000, 0x4000}, 0x2000)
	r, err := Decode(b, Deep)
	if err != nil {
		t.Fatal(err)
	}
	if r.Pid != 4242 || r.Tid != 4300 || r.Goid != 1733 || r.Cookie != 7 || r.Time != 123 {
		t.Errorf("header: %+v", r)
	}
	key, trunc, err := r.String(3, 4)
	if err != nil || trunc || key != "to/trace-overhead-01" {
		t.Errorf("key = %q %v %v", key, trunc, err)
	}
	// 命中した位置、R30（すぐ上の呼び出し元への戻り先）、カーネルがたどった残りの順になる。
	want := []uint64{0x1000, 0x2000, 0x3000, 0x4000}
	if !reflect.DeepEqual(r.Stack, want) {
		t.Errorf("stack = %#x, want %#x", r.Stack, want)
	}
}

func TestDecodeStackError(t *testing.T) {
	b := deepRecord("k", nil, 0)
	put(b, OffStackN, uint64(0xfffffffffffffff2)) // -14 (EFAULT)
	r, err := Decode(b, Deep)
	if err != nil {
		t.Fatal(err)
	}
	if r.StackErr != 14 || r.Stack != nil {
		t.Errorf("stack err = %d, stack = %v", r.StackErr, r.Stack)
	}
}

func TestStringTruncatesLongValues(t *testing.T) {
	long := make([]byte, PtrBytes+10)
	for i := range long {
		long[i] = 'a'
	}
	b := deepRecord(string(long[:PtrBytes]), nil, 0)
	put(b, OffRegs+4*8, uint64(len(long)))
	r, err := Decode(b, Deep)
	if err != nil {
		t.Fatal(err)
	}
	s, trunc, err := r.String(3, 4)
	if err != nil || !trunc || len(s) != PtrBytes {
		t.Errorf("len %d trunc %v err %v", len(s), trunc, err)
	}
}

func TestArgsRecordHasNoPointerTargets(t *testing.T) {
	b := make([]byte, ArgsSize)
	put(b, OffRegs, 0xabc)
	put(b, OffLR, 0xdef)
	r, err := Decode(b, Args)
	if err != nil {
		t.Fatal(err)
	}
	if r.Regs[0] != 0xabc || r.LR != 0xdef {
		t.Errorf("regs %#x lr %#x", r.Regs[0], r.LR)
	}
	if _, _, err := r.String(3, 4); err == nil {
		t.Error("String should fail without pointer targets")
	}
	if _, err := Decode(b[:ArgsSize-1], Args); err == nil {
		t.Error("short record should fail")
	}
}
