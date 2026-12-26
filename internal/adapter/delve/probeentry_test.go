package delve

import (
	"debug/dwarf"
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
)

// Delve が関数の名前で置くアドレス（prologue_end）と行で置くアドレスを直したあと、eBPF の入口の uprobe のアドレスとも、中断のあとにやり直す
// 命令の列の先頭とも重ならず、スタックの確かめより前にもならないことを、amd64 と arm64、最適化したビルドと -N -l のビルドで確かめる。
func TestStopAddr(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	const small, far = "main.(*controller).sync", "main.far" // far は、arm64 でフレームを作る所がやり直しの列になる
	for _, arch := range []string{"amd64", "arm64"} {
		for _, optimized := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/optimized=%v", arch, optimized), func(t *testing.T) {
				path := buildPrologue(t, arch, optimized)
				bin, err := binfo.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer bin.Close()
				type place struct {
					name  string
					fn    string
					addr  uint64
					named bool
				}
				places := []place{
					{"関数の名前（Issue #531）", small, prologueEnd(t, path, small), true},
					{"関数の名前、大きいフレーム", far, prologueEnd(t, path, far), true},
					{"関数を書いた行、大きいフレーム", far, prologueEnd(t, path, far), false},
					{"関数の名前、関数の先頭", far, only(t, bin, far).Entry, true},
					{"関数を書いた行、関数の先頭", far, only(t, bin, far).Entry, false},
				}
				if !optimized { // 最適化すると、この行の命令はなくなる
					file, line := markedSource(t, bin, "testdata/prologue/main.go", "// far:line")
					addr, err := bin.LineAddr(only(t, bin, far), file, line)
					if err != nil {
						t.Fatal(err)
					}
					places = append(places, place{"大きいフレームの向こうを読む行", far, addr, false})
				}
				for _, tc := range places {
					got, err := stopAddr(bin, tc.addr, tc.named)
					if err != nil {
						t.Fatalf("%s: %v", tc.name, err)
					}
					f := only(t, bin, tc.fn)
					if once, err := bin.OnceAddr(f, got); err != nil || once != got {
						t.Errorf("%s: %#x starts a sequence that is restarted (its last instruction is %#x, %v)", tc.name, got, once, err)
					}
					if entry, err := bin.EntryAfterStackCheck(f); err != nil || entry == got {
						t.Errorf("%s: %#x is on the entry probe (%#x, %v)", tc.name, got, entry, err)
					}
					if after := afterStackCheck(t, bin, f); got < after {
						t.Errorf("%s: %#x is before the end of the stack check (%#x)", tc.name, got, after)
					}
					if want := arch == "arm64" || tc.addr == f.Entry; (got != tc.addr) != want {
						t.Errorf("%s: moved from %#x to %#x, want moved = %v", tc.name, tc.addr, got, want)
					}
				}
			})
		}
	}
}

// 関数の中にないアドレスは変えない。複数のアドレスは、実行中のアドレスとリンクしたときのアドレスの差を挟んで、1つずつ直す。
func TestBinaryMover(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	const fn, bias = "main.(*controller).sync", 0x7f0000000000
	path := buildPrologue(t, "arm64", false)
	bin, err := binfo.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m := binaryMover{bin: bin, bias: bias}
	defer m.close()
	pe := prologueEnd(t, path, fn)
	in := []uint64{pe + bias, 0x10 + bias}
	got, err := m.move(in, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint64{pe + 4 + bias, 0x10 + bias}; !slices.Equal(got, want) {
		t.Errorf("move(%#x) = %#x, want %#x", in, got, want)
	}
	if in[0] != pe+bias {
		t.Errorf("move changed its input: %#x", in)
	}
}

// afterStackCheck は、関数 f のスタックの確かめのあとの、eBPF の入口の uprobe のアドレスを返す。確かめがなければテストを落とす。
func afterStackCheck(t *testing.T, bin *binfo.Binary, f *binfo.Func) uint64 {
	t.Helper()
	after, err := bin.EntryAfterStackCheck(f)
	if err != nil || after == f.Entry {
		t.Fatalf("EntryAfterStackCheck(%s) = %#x, %v; want an address after the entry %#x", f.Name, after, err, f.Entry)
	}
	return after
}

// only は、バイナリに1つだけある関数 fn の本体を返す。
func only(t *testing.T, bin *binfo.Binary, fn string) *binfo.Func {
	t.Helper()
	fs, err := bin.Funcs(fn)
	if err != nil || len(fs) != 1 {
		t.Fatalf("Funcs(%s) = %v, %v; want one", fn, fs, err)
	}
	return fs[0]
}

// markedSource は、バイナリのデバッグ情報にあるソース name の絶対パスと、marker を含む行の番号を返す。
func markedSource(t *testing.T, bin *binfo.Binary, name, marker string) (string, int) {
	t.Helper()
	files := bin.SourceFiles(name)
	if len(files) != 1 {
		t.Fatalf("SourceFiles(%s) = %v, want one", name, files)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	before, _, found := strings.Cut(string(data), marker)
	if !found {
		t.Fatalf("%s has no %q", name, marker)
	}
	return files[0], strings.Count(before, "\n") + 1
}

// buildPrologue は testdata/prologue を GOARCH=arch でビルドしたバイナリのパスを返す。
func buildPrologue(t *testing.T, arch string, optimized bool) string {
	t.Helper()
	src, err := filepath.Abs("testdata/prologue")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "prologue")
	args := []string{"build", "-o", out}
	if !optimized {
		args = append(args, "-gcflags=all=-N -l")
	}
	cmd := exec.Command("go", append(args, ".")...)
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, b)
	}
	return out
}

// prologueEnd は、バイナリ path の関数 fn の中で、DWARF の行の表が prologue_end とする最初のアドレスを返す
// （Delve が関数の名前で置くアドレス）。
func prologueEnd(t *testing.T, path, fn string) uint64 {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sym, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(sym, func(s elf.Symbol) bool { return s.Name == fn })
	if i < 0 {
		t.Fatalf("no symbol %s", fn)
	}
	lo, hi := sym[i].Value, sym[i].Value+sym[i].Size
	d, err := f.DWARF()
	if err != nil {
		t.Fatal(err)
	}
	r := d.Reader()
	for {
		e, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if e == nil {
			break
		}
		if e.Tag != dwarf.TagCompileUnit {
			r.SkipChildren()
			continue
		}
		lr, err := d.LineReader(e)
		if err != nil || lr == nil {
			continue
		}
		var le dwarf.LineEntry
		for lr.Next(&le) == nil {
			if le.PrologueEnd && le.Address >= lo && le.Address < hi {
				return le.Address
			}
		}
	}
	t.Fatalf("no prologue_end in %s", fn)
	return 0
}
