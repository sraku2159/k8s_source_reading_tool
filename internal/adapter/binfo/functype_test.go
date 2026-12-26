package binfo_test

import (
	"debug/dwarf"
	"debug/elf"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
)

// 記述子のアドレスから読んだ関数の型には、Go の書き方の名前がある。デバッグ情報の関数の型そのものからは、名前も、引数と戻り値の
// 区切りも読めず、戻り値がなくても void が付く（#967）。
func TestTypeAtOfFunctions(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			path := testtarget.Binary(t, b)
			bin, err := binfo.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer bin.Close()
			names := functionDescriptors(t, path)
			for name, addr := range names {
				typ, ok := bin.TypeAt(addr)
				if !ok || typ.Common().Name != name {
					t.Errorf("TypeAt(%s) = %v, %v; want the name in the debug information", name, typ, ok)
				}
			}
			if len(names) == 0 {
				t.Error("the binary has no function type with a descriptor")
			}
		})
	}
}

// functionDescriptors は、バイナリ path の関数の型の名前と、その型の記述子のアドレス。記述子がリンクで捨てられた型（位置が 0）は除く。
func functionDescriptors(t *testing.T, path string) map[string]uint64 {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	var base uint64
	for _, s := range syms {
		if s.Name == "runtime.types" {
			base = s.Value
		}
	}
	d, err := f.DWARF()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]uint64{}
	for r := d.Reader(); ; {
		e, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if e == nil {
			return out
		}
		name, _ := e.Val(dwarf.AttrName).(string)
		if off, ok := e.Val(dwarf.Attr(0x2904)).(uint64); ok && off != 0 && e.Tag == dwarf.TagSubroutineType {
			out[name] = base + off
		}
	}
}
