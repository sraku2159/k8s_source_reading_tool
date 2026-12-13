package forksnap

import (
	"debug/elf"
	"testing"
)

func TestLoadBias(t *testing.T) {
	load := func(typ elf.Type, vaddr uint64) *elf.File {
		return &elf.File{FileHeader: elf.FileHeader{Type: typ},
			Progs: []*elf.Prog{{ProgHeader: elf.ProgHeader{Type: elf.PT_LOAD, Off: 0, Vaddr: vaddr}}}}
	}
	maps := "55d0c0a00000-55d0c0a20000 r--p 00000000 08:01 123 /usr/bin/x\n" +
		"55d0c0a20000-55d0c0b00000 r-xp 00020000 08:01 123 /usr/bin/x\n" +
		"7f0000000000-7f0000001000 r--p 00000000 08:01 456 /usr/lib/y.so\n"
	tests := []struct {
		name    string
		f       *elf.File
		exe     string
		want    uint64
		wantErr bool
	}{
		{name: "not PIE", f: load(elf.ET_EXEC, 0x400000), exe: "/usr/bin/x", want: 0},
		{name: "PIE", f: load(elf.ET_DYN, 0), exe: "/usr/bin/x", want: 0x55d0c0a00000},
		{name: "PIE with a nonzero first vaddr", f: load(elf.ET_DYN, 0x1000), exe: "/usr/bin/x", want: 0x55d0c09ff000},
		{name: "not mapped", f: load(elf.ET_DYN, 0), exe: "/usr/bin/z", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadBias(tt.f, maps, tt.exe)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("loadBias() = %#x, %v; want %#x, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}
