package binfo

import (
	"debug/elf"
	"testing"
)

func TestArchOf(t *testing.T) {
	tests := []struct {
		m       elf.Machine
		want    Arch
		wantErr bool
	}{
		{elf.EM_X86_64, AMD64, false},
		{elf.EM_AARCH64, ARM64, false},
		{elf.EM_386, "", true},
		{elf.EM_RISCV, "", true},
	}
	for _, tt := range tests {
		got, err := archOf(tt.m)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("archOf(%v) = %q, %v; want %q, err %v", tt.m, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestSymbolValue(t *testing.T) {
	syms := []elf.Symbol{
		{Name: "main.main", Value: 0x1000},
		{Name: "runtime.types", Value: 0x2000},
		{Name: "runtime.types", Value: 0x3000},
	}
	tests := []struct {
		name string
		want uint64
	}{
		{"main.main", 0x1000},
		{"runtime.types", 0x3000}, // 同じ名前が複数あれば最後のもの
		{"runtime.etypes", 0},
	}
	for _, tt := range tests {
		if got := symbolValue(syms, tt.name); got != tt.want {
			t.Errorf("symbolValue(%q) = %#x; want %#x", tt.name, got, tt.want)
		}
	}
	if got := symbolValue(nil, "runtime.types"); got != 0 {
		t.Errorf("symbolValue(nil) = %#x; want 0", got)
	}
}
