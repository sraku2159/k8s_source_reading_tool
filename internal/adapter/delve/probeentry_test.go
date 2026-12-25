package delve

import (
	"debug/dwarf"
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
)

func TestShiftAddrs(t *testing.T) {
	shifts := map[uint64]uint64{0x1010: 0x1014, 0x2010: 0x2014}
	for _, tc := range []struct {
		name    string
		addrs   []uint64
		bias    uint64
		want    []uint64
		changed bool
	}{
		{"重なる番地を次の命令に", []uint64{0x1010}, 0, []uint64{0x1014}, true},
		{"重ならない番地はそのまま", []uint64{0x1016}, 0, []uint64{0x1016}, false},
		{"本体ごとに直す", []uint64{0x1010, 0x2016, 0x2010}, 0, []uint64{0x1014, 0x2016, 0x2014}, true},
		{"実行中の番地で比べる", []uint64{0x7f0000001010}, 0x7f0000000000, []uint64{0x7f0000001014}, true},
		{"空", nil, 0, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := slices.Clone(tc.addrs)
			got, changed := shiftAddrs(tc.addrs, shifts, tc.bias)
			if !slices.Equal(got, tc.want) || changed != tc.changed {
				t.Errorf("shiftAddrs(%#x) = %#x, %v; want %#x, %v", tc.addrs, got, changed, tc.want, tc.changed)
			}
			if !slices.Equal(tc.addrs, in) {
				t.Errorf("shiftAddrs changed its input: %#x", tc.addrs)
			}
		})
	}
}

// Delve が関数の名前で置く番地（prologue_end）を直したあと、eBPF の入口の uprobe の番地と重ならないことを、
// amd64 と arm64、最適化したビルドと -N -l のビルドで確かめる。arm64 では prologue_end が uprobe の番地と同じになる
// ので、置き直すことも確かめる（Issue #531）。
func TestEntryShiftsAvoidPrologueEnd(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	const fn = "main.(*controller).sync"
	for _, arch := range []string{"amd64", "arm64"} {
		for _, optimized := range []bool{true, false} {
			name := arch + "/optimized"
			if !optimized {
				name = arch + "/N-l"
			}
			t.Run(name, func(t *testing.T) {
				path := buildPrologue(t, arch, optimized)
				shifts, err := entryShifts(path, fn)
				if err != nil {
					t.Fatal(err)
				}
				pe := prologueEnd(t, path, fn)
				got, changed := shiftAddrs([]uint64{pe}, shifts, 0)
				for entry, next := range shifts {
					if got[0] == entry {
						t.Errorf("breakpoint %#x is on the entry probe %#x (next %#x)", got[0], entry, next)
					}
				}
				if arch == "arm64" && !changed {
					t.Errorf("prologue_end %#x was not moved; entry probes %#x", pe, shifts)
				}
				t.Logf("prologue_end %#x, entry probes %#x, breakpoint %#x", pe, shifts, got[0])
			})
		}
	}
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

// prologueEnd は、バイナリ path の関数 fn の中で、DWARF の行の表が prologue_end とする最初の番地を返す
// （Delve が関数の名前で置く番地）。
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

// フレームの大きい関数でも、関数の名前で置く番地は、中断のあとにやり直す列の先頭にならない（arm64。先頭に置くと、1回の呼び出しで
// 2回止まることがある。binfo.OnceAddr）。eBPF の入口の uprobe とも重ならない。
func TestFunctionBreakpointIsNotRestarted(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	const fn = "main.far"
	for _, optimized := range []bool{true, false} {
		t.Run(fmt.Sprintf("optimized=%v", optimized), func(t *testing.T) {
			path := buildPrologue(t, "arm64", optimized)
			shifts, err := entryShifts(path, fn)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := shiftAddrs([]uint64{prologueEnd(t, path, fn)}, shifts, 0)
			bin, err := binfo.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer bin.Close()
			fs, err := bin.Funcs(fn)
			if err != nil {
				t.Fatal(err)
			}
			if once, err := bin.OnceAddr(fs[0], got[0]); err != nil || once != got[0] {
				t.Errorf("the breakpoint %#x starts a sequence that is restarted (its last instruction is %#x, %v)", got[0], once, err)
			}
			if entry, err := bin.EntryAfterStackCheck(fs[0]); err != nil || entry == got[0] {
				t.Errorf("the breakpoint %#x is on the entry probe (%#x, %v)", got[0], entry, err)
			}
		})
	}
}
