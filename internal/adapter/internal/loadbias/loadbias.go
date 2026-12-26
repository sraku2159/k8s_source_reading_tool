// Package loadbias は、プロセスがバイナリを読み込んだアドレスと、バイナリのアドレス（リンクしたときのアドレス）の差を求める。
// eBPF の追跡と Delve のアダプタが、デバッグ情報のアドレスを実行中のアドレスに直すのに使う。
package loadbias

import (
	"debug/elf"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Of は、プロセス pid がバイナリ path を読み込んだアドレスと、バイナリのアドレスの差を返す。位置に依存しないビルド（PIE）で
// なければ 0。PIE なら、/proc/<pid>/maps でファイルの先頭をコピーしたアドレスから求める。
func Of(pid int, path string) (uint64, error) {
	f, err := elf.Open(path)
	if err != nil {
		return 0, fmt.Errorf("loadbias: open %s: %w", path, err)
	}
	defer f.Close()
	if f.Type != elf.ET_DYN {
		return 0, nil
	}
	first := FirstLoad(f.Progs)
	if first == nil {
		return 0, fmt.Errorf("loadbias: %s has no loadable segment", path)
	}
	exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return 0, fmt.Errorf("loadbias: process %d: %w", pid, err)
	}
	maps, err := os.ReadFile(fmt.Sprintf("/proc/%d/maps", pid))
	if err != nil {
		return 0, fmt.Errorf("loadbias: process %d: %w", pid, err)
	}
	if bias, ok := FromMaps(string(maps), exe, first); ok {
		return bias, nil
	}
	return 0, fmt.Errorf("loadbias: %s is not mapped in process %d", exe, pid)
}

// FirstLoad は、読み込まれるセグメント（PT_LOAD）のうち最初のものを返す。なければ nil。
func FirstLoad(progs []*elf.Prog) *elf.Prog {
	for _, p := range progs {
		if p.Type == elf.PT_LOAD {
			return p
		}
	}
	return nil
}

// FromMaps は、/proc/<pid>/maps の中身 maps から、ファイル exe の最初の PT_LOAD（first）をコピーした行を探し、
// 読み込んだアドレスとバイナリのアドレスの差を返す。見つからなければ false。
func FromMaps(maps, exe string, first *elf.Prog) (uint64, bool) {
	align := first.Align - 1
	for _, line := range strings.Split(maps, "\n") {
		// 例: 55d0c8a00000-55d0c8a5c000 r--p 00000000 08:01 1234 /usr/bin/target
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[5] != exe {
			continue
		}
		start, err1 := strconv.ParseUint(strings.SplitN(fields[0], "-", 2)[0], 16, 64)
		off, err2 := strconv.ParseUint(fields[2], 16, 64)
		if err1 != nil || err2 != nil || off != first.Off&^align {
			continue
		}
		return start - (first.Vaddr &^ align), true
	}
	return 0, false
}
