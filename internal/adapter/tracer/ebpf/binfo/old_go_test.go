package binfo_test

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// checkOldGo は、testtarget.OldGo のバイナリ path の sync で、フレームの基準と、すべての引数とローカル変数の場所が分かること、
// 入口の引数が、レジスタで渡す Go なら（inRegister）レジスタに、渡さない Go ならスタックにあることを確かめる。
func checkOldGo(t *testing.T, path string, inRegister bool) {
	t.Helper()
	bin, err := binfo.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer bin.Close()
	f := one(t, bin, "main.sync")
	entry, err := bin.EntryAfterStackCheck(f)
	if err != nil {
		t.Fatal(err)
	}
	line := testtarget.OldGoLine(t)
	files := bin.SourceFiles("oldgo/main.go")
	if len(files) != 1 {
		t.Fatalf("SourceFiles = %q, want the main.go of oldgo", files)
	}
	inBody, err := bin.LineAddr(f, files[0], line)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []struct {
		name string
		pc   uint64
		line int
		want []string
	}{
		{"entry", entry, 0, []string{"key", "p", "obj"}},
		{"body", inBody, line, []string{"key", "p", "obj", "total", "err", "doubled"}},
	} {
		if _, _, err := bin.CFA(at.pc); err != nil {
			t.Errorf("%s: CFA: %v", at.name, err)
		}
		vs, err := bin.Vars(f, at.pc, at.line)
		if err != nil {
			t.Fatal(err)
		}
		vars := varsByName(vs)
		for _, name := range at.want {
			v, ok := vars[name]
			if !ok || v.LocErr != nil {
				t.Errorf("%s: %s: found %v, %v", at.name, name, ok, v.LocErr)
				continue
			}
			if want := inRegister && at.name == "entry"; v.Loc.Pieces[0].InReg != want {
				t.Errorf("%s: %s is in %+v, want in a register: %v", at.name, name, v.Loc.Pieces, want)
			}
		}
	}
	for _, name := range []string{"main.unnamed", "main.blank"} {
		if got := arguments(t, bin, one(t, bin, name)); !slices.Equal(got, []string{"n"}) {
			t.Errorf("%s: arguments are %q, want only n", name, got)
		}
	}
}

// arguments は、関数 f の入口で見える変数のうち、戻り値でない引数の名前を返す。
func arguments(t *testing.T, bin *binfo.Binary, f *binfo.Func) []string {
	t.Helper()
	vs, err := bin.Vars(f, f.Entry, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range vs {
		if v.Param && !v.Return {
			out = append(out, v.Name)
		}
	}
	return out
}

// 引数の渡し方が変わる境目（amd64 は Go 1.17、arm64 は Go 1.18 からレジスタ）と、デバッグ情報のセクションの名前が変わる境目
// （Go 1.18 までは .zdebug_）の前後の Go でも、値の場所を引ける。前の Go は KAIDOKU_BINFO_GO_VERSIONS に挙げて確かめる。
// 例: KAIDOKU_BINFO_GO_VERSIONS=go1.16.15,go1.17.13,go1.18.10,go1.20.14 go test -run OldGo ./internal/adapter/tracer/ebpf/binfo
func TestOldGoLocations(t *testing.T) {
	for _, tc := range testtarget.Toolchains() {
		for arch, since := range map[string]string{"amd64": "1.17", "arm64": "1.18"} {
			t.Run("go="+tc+"/"+arch, func(t *testing.T) {
				version := strings.TrimPrefix(cmp.Or(tc, runtime.Version()), "go")
				checkOldGo(t, testtarget.OldGo(t, tc, arch), domain.CompareGoVersions(version, since) >= 0)
			})
		}
	}
}

// Go 1.18 までのリンカーが書く形（.zdebug_ の名前と、"ZLIB"、展開した大きさ、zlib の順の中身）のセクションも読める。いまの Go の
// バイナリのセクションをその形に直して、古い Go がなくても確かめる。
func TestZdebugSections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(path, toZdebug(t, testtarget.OldGo(t, "", "amd64")), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Section(".zdebug_frame") == nil || f.Section(".debug_frame") != nil {
		t.Fatal("the sections are not renamed")
	}
	checkOldGo(t, path, true)
}

// toZdebug は、64 ビットのリトルエンディアンの ELF のファイル path の .debug_ のセクションを、.zdebug_ の形に直した中身を返す。
// 直したセクションの中身と名前の表は末尾に足し、セクションの見出しをそこに向ける。
func toZdebug(t *testing.T, path string) []byte {
	t.Helper()
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.NewFile(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	var h elf.Header64
	if err := binary.Read(bytes.NewReader(out), binary.LittleEndian, &h); err != nil {
		t.Fatal(err)
	}
	headers := make([]elf.Section64, h.Shnum)
	if err := binary.Read(bytes.NewReader(out[h.Shoff:]), binary.LittleEndian, headers); err != nil {
		t.Fatal(err)
	}
	place := func(s *elf.Section64, data []byte) {
		s.Off, s.Size = uint64(len(out)), uint64(len(data))
		out = append(out, data...)
	}
	names, err := f.Sections[h.Shstrndx].Data()
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range f.Sections {
		rest, ok := strings.CutPrefix(s.Name, ".debug_")
		if !ok {
			continue
		}
		data, err := s.Data()
		if err != nil {
			t.Fatal(err)
		}
		var z bytes.Buffer
		z.WriteString("ZLIB")
		z.Write(binary.BigEndian.AppendUint64(nil, uint64(len(data))))
		w := zlib.NewWriter(&z)
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		headers[i].Name = uint32(len(names))
		headers[i].Flags &^= uint64(elf.SHF_COMPRESSED)
		names = append(names, ".zdebug_"+rest+"\x00"...)
		place(&headers[i], z.Bytes())
	}
	place(&headers[h.Shstrndx], names)
	var b bytes.Buffer
	if err := binary.Write(&b, binary.LittleEndian, headers); err != nil {
		t.Fatal(err)
	}
	copy(out[h.Shoff:], b.Bytes())
	return out
}
