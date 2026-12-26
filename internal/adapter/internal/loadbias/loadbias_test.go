package loadbias_test

import (
	"debug/elf"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/loadbias"
)

func TestBiasFromMaps(t *testing.T) {
	// Go の PIE の最初の PT_LOAD の例: ファイルの 0 番目から、仮想アドレス 0 に、0x1000 揃えで読み込む。
	first := &elf.Prog{ProgHeader: elf.ProgHeader{Type: elf.PT_LOAD, Off: 0, Vaddr: 0, Align: 0x1000}}
	// 先頭が揃えの途中にあるセグメント（揃えで切り捨てて比べる）。
	// 最初の PT_LOAD の仮想アドレスが 0 でない PIE（forksnap が自前で求めていたときのテストから移した例）。
	shifted := &elf.Prog{ProgHeader: elf.ProgHeader{Type: elf.PT_LOAD, Off: 0, Vaddr: 0x1000, Align: 0x1000}}
	unaligned := &elf.Prog{ProgHeader: elf.ProgHeader{Type: elf.PT_LOAD, Off: 0x40, Vaddr: 0x400040, Align: 0x1000}}
	const exe = "/usr/bin/target"
	for _, tc := range []struct {
		name  string
		maps  string
		first *elf.Prog
		want  uint64
		ok    bool
	}{
		{"先頭のマッピング", "55d0c8a00000-55d0c8a5c000 r--p 00000000 08:01 1234 /usr/bin/target\n", first, 0x55d0c8a00000, true},
		{"オフセットの違う行は飛ばす",
			"55d0c8a5c000-55d0c8b00000 r-xp 0005c000 08:01 1234 /usr/bin/target\n" +
				"55d0c8a00000-55d0c8a5c000 r--p 00000000 08:01 1234 /usr/bin/target\n", first, 0x55d0c8a00000, true},
		{"別のファイルの行は飛ばす", "7f0000000000-7f0000001000 r--p 00000000 08:01 99 /lib/other.so\n", first, 0, false},
		{"壊れた行は飛ばす", "zz-55d0c8a5c000 r--p 00000000 08:01 1234 /usr/bin/target\nshort line\n\n", first, 0, false},
		{"揃えで切り捨てる", "7f1000400000-7f1000500000 r--p 00000000 08:01 1234 /usr/bin/target\n", unaligned, 0x7f1000000000, true},
		{"最初の仮想アドレスが 0 でない", "55d0c0a00000-55d0c0a20000 r--p 00000000 08:01 1234 /usr/bin/target\n", shifted, 0x55d0c09ff000, true},
		{"空", "", first, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := loadbias.FromMaps(tc.maps, exe, tc.first)
			if got != tc.want || ok != tc.ok {
				t.Errorf("FromMaps = %#x, %v, want %#x, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestFirstLoad(t *testing.T) {
	note := &elf.Prog{ProgHeader: elf.ProgHeader{Type: elf.PT_NOTE}}
	load1 := &elf.Prog{ProgHeader: elf.ProgHeader{Type: elf.PT_LOAD, Off: 1}}
	load2 := &elf.Prog{ProgHeader: elf.ProgHeader{Type: elf.PT_LOAD, Off: 2}}
	if got := loadbias.FirstLoad([]*elf.Prog{note, load1, load2}); got != load1 {
		t.Errorf("FirstLoad = %+v, want the first PT_LOAD", got)
	}
	if got := loadbias.FirstLoad([]*elf.Prog{note}); got != nil {
		t.Errorf("FirstLoad without PT_LOAD = %+v", got)
	}
}
