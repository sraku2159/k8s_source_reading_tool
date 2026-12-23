// Package gobinary は、Go のプログラムのバイナリから、ビルドの情報を読む。Delve の選び方（internal/adapter/delve）、
// 使える機能を決める事実（internal/adapter/factsource/binary）、eBPF の Tracer（internal/adapter/tracer/ebpf/binfo）が共有する。
package gobinary

import (
	"debug/buildinfo"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// ReadInfo は、バイナリ path のビルドの情報を読む。ビルドの情報（.go.buildinfo）を持たない Go 1.12 以前の
// ELF では、runtime.buildVersion の値だけを GoVersion に入れて返す。
func ReadInfo(path string) (*buildinfo.BuildInfo, error) {
	bi, err := buildinfo.ReadFile(path)
	if err == nil {
		return bi, nil
	}
	v, verr := runtimeBuildVersion(path)
	if verr != nil {
		return nil, err
	}
	return &buildinfo.BuildInfo{GoVersion: v}, nil
}

// maxVersionLen は、runtime.buildVersion として読む長さの上限（壊れたバイナリで大きな領域を読まないため）。
const maxVersionLen = 128

// runtimeBuildVersion は、64 ビットのリトルエンディアンの ELF path の変数 runtime.buildVersion（string）の値を読む。
func runtimeBuildVersion(path string) (string, error) {
	f, err := elf.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(syms, func(s elf.Symbol) bool { return s.Name == "runtime.buildVersion" })
	if i < 0 {
		return "", errors.New("no runtime.buildVersion")
	}
	header, err := readAddr(f, syms[i].Value, 16) // string の先頭の番地と長さ
	if err != nil {
		return "", err
	}
	n := binary.LittleEndian.Uint64(header[8:])
	if n == 0 || n > maxVersionLen {
		return "", fmt.Errorf("runtime.buildVersion has length %d", n)
	}
	text, err := readAddr(f, binary.LittleEndian.Uint64(header), int(n))
	return string(text), err
}

// readAddr は、f を読み込んだときの番地 addr から n バイトを、ファイルの中身から読む。
func readAddr(f *elf.File, addr uint64, n int) ([]byte, error) {
	for _, p := range f.Progs {
		if p.Type == elf.PT_LOAD && p.Vaddr <= addr && addr-p.Vaddr < p.Filesz {
			b := make([]byte, n)
			_, err := p.ReadAt(b, int64(addr-p.Vaddr))
			return b, err
		}
	}
	return nil, fmt.Errorf("address %#x is not in the file", addr)
}
