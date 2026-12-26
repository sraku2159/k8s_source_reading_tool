package binfo_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
)

func TestMain(m *testing.M) { testtarget.Main(m) }

func open(t *testing.T, b testtarget.Build) *binfo.Binary {
	t.Helper()
	bin, err := binfo.Open(testtarget.Binary(t, b))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bin.Close() })
	return bin
}

func one(t *testing.T, bin *binfo.Binary, name string) *binfo.Func {
	t.Helper()
	fs, err := bin.Funcs(name)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 1 {
		t.Fatalf("Funcs(%s) = %d bodies, want 1", name, len(fs))
	}
	return fs[0]
}

func varsByName(vs []binfo.Var) map[string]binfo.Var {
	m := map[string]binfo.Var{}
	for _, v := range vs {
		m[v.Name] = v
	}
	return m
}

func TestFunctionsAndReturns(t *testing.T) {
	for _, tc := range testtarget.Toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			bin := open(t, testtarget.Build{Toolchain: tc})
			if bin.Arch != binfo.AMD64 && bin.Arch != binfo.ARM64 {
				t.Fatalf("Arch = %q", bin.Arch)
			}
			if !strings.HasPrefix(bin.GoVersion, "go1.") {
				t.Errorf("GoVersion = %q", bin.GoVersion)
			}
			f := one(t, bin, "main.handle")
			rets, err := bin.Rets(f)
			if err != nil {
				t.Fatal(err)
			}
			// handle には return が2つある。-N -l では、どちらも RET 命令になる。
			if len(rets) < 2 {
				t.Errorf("Rets = %#x, want at least 2", rets)
			}
			for _, r := range rets {
				if r <= f.Entry || r >= f.End {
					t.Errorf("RET %#x outside %s [%#x, %#x)", r, f.Name, f.Entry, f.End)
				}
			}
			off, err := bin.FileOffset(f.Entry)
			if err != nil || off == 0 || off >= f.Entry {
				t.Errorf("FileOffset(%#x) = %#x, %v", f.Entry, off, err)
			}
			if _, err := bin.Funcs("main.nothere"); !errors.Is(err, binfo.ErrNotFound) {
				t.Errorf("Funcs(missing) error = %v, want ErrNotFound", err)
			}
		})
	}
}

// 入口の観測は、スタックの確かめ（amd64: CMPQ SP, 16(R14) の4バイトと JBE の6バイト）の次に置く。
func TestEntryAfterStackCheck(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			f := one(t, bin, "main.handle")
			got, err := bin.EntryAfterStackCheck(f)
			if err != nil {
				t.Fatal(err)
			}
			want := f.Entry + 10
			if bin.Arch == binfo.ARM64 {
				want = f.Entry + 12 // MOVD 16(R28), R16; CMP R16, RSP; BLS
			}
			if got != want {
				t.Errorf("EntryAfterStackCheck(%s) = %#x, want %#x (entry %#x)", f.Name, got, want, f.Entry)
			}
		})
	}
}

// フレームが大きい関数では、桁あふれの確かめ（amd64 の JB、arm64 の BCC）を読み飛ばし、スタックの確かめ（JBE、BLS）
// の次に置く（#548）。そこはフレームを作る最初の命令で、amd64 は PUSHQ BP（0x55）。
func TestEntryAfterStackCheckBigFrame(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			f := one(t, bin, "main.bigFrame")
			got, err := bin.EntryAfterStackCheck(f)
			if err != nil {
				t.Fatal(err)
			}
			// amd64: MOVQ SP, R12（3）/ SUBQ $n, R12（7）/ JB / CMPQ R12, 16(R14)（4）/ JBE。JB と JBE は飛び先が
			// 近ければ2バイト、遠ければ6バイトになる。arm64: MOVD / MOVD / SUBS / BCC / CMP / BLS の6命令。
			want := []uint64{f.Entry + 18, f.Entry + 26}
			if bin.Arch == binfo.ARM64 {
				want = []uint64{f.Entry + 24}
			}
			if !slices.Contains(want, got) {
				t.Errorf("EntryAfterStackCheck(%s) = %#x, want one of %#x (entry %#x)", f.Name, got, want, f.Entry)
			}
			if bin.Arch == binfo.AMD64 && !bin.PushesFramePointer(f, got) {
				t.Errorf("instruction at %#x is not PUSHQ BP", got)
			}
		})
	}
}

func TestInsnAfter(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			f := one(t, bin, "main.handle")
			entry, err := bin.EntryAfterStackCheck(f)
			if err != nil {
				t.Fatal(err)
			}
			got, err := bin.InsnAfter(f, entry)
			if err != nil {
				t.Fatal(err)
			}
			// 確かめのあとの最初の命令は、フレームを作る命令（amd64 は 1 バイトの PUSHQ BP、arm64 は 4 バイト）。
			want := entry + 1
			if bin.Arch == binfo.ARM64 {
				want = entry + 4
			}
			if got != want {
				t.Errorf("InsnAfter(%#x) = %#x, want %#x", entry, got, want)
			}
			if _, err := bin.InsnAfter(f, f.End); !errors.Is(err, binfo.ErrNotFound) {
				t.Errorf("InsnAfter(end) error = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestFuncAt(t *testing.T) {
	bin := open(t, testtarget.Build{})
	f := one(t, bin, "main.handle")
	for _, pc := range []uint64{f.Entry, f.Entry + 4, f.End - 1} {
		if got, ok := bin.FuncAt(pc); !ok || got != f {
			t.Errorf("FuncAt(%#x) = %+v, %v; want %s", pc, got, ok, f.Name)
		}
	}
	if got, ok := bin.FuncAt(f.End); ok && got == f {
		t.Errorf("FuncAt(%#x) = %s, want another function", f.End, got.Name)
	}
	if got, ok := bin.FuncAt(0); ok {
		t.Errorf("FuncAt(0) = %s, want none", got.Name)
	}
}

func TestSyscallInsn(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			got, err := bin.SyscallInsn()
			if err != nil {
				t.Fatal(err)
			}
			f, ok := bin.PCToFrame(got)
			if !ok || !strings.HasSuffix(f.Function, ".Syscall6") {
				t.Errorf("SyscallInsn() = %#x in %+v, want an address in Syscall6", got, f)
			}
		})
	}
}

func TestGenericFunction(t *testing.T) {
	bin := open(t, testtarget.Build{})
	for _, name := range []string{"main.(*queue[...]).add", "main.(*queue[string]).add", "main.(*queue[go.shape.string]).add"} {
		f := one(t, bin, name)
		if !strings.HasPrefix(f.Name, "main.(*queue[") {
			t.Errorf("Funcs(%s) = %s", name, f.Name)
		}
		vs, err := bin.Vars(f, f.Entry)
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := varsByName(vs)["item"]; !ok || v.LocErr != nil {
			t.Errorf("%s: item at entry = %+v (present %v)", name, v, ok)
		}
	}
}

func TestInlinedSites(t *testing.T) {
	callLine := testtarget.Line(t, "// probe:call")
	for _, tc := range testtarget.Toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			nl := open(t, testtarget.Build{Toolchain: tc})
			if sites := nl.InlinedSites("main.label"); len(sites) != 0 {
				t.Errorf("-N -l build: InlinedSites(main.label) = %+v, want none", sites)
			}
			one(t, nl, "main.label")

			opt := open(t, testtarget.Build{Toolchain: tc, Optimized: true})
			// labelFunc が関数の値として持つので、埋め込まれていない本体も残る（名前は抽象の項目から引く）。
			body := one(t, opt, "main.label")
			if vs, err := opt.Vars(body, body.Entry); err != nil || varsByName(vs)["o"].Type == nil {
				t.Errorf("Vars(out-of-line main.label) = %+v, %v; want o", vs, err)
			}
			sites := opt.InlinedSites("main.label")
			if len(sites) == 0 {
				t.Fatal("optimized build: main.label must be inlined somewhere")
			}
			handle := one(t, opt, "main.handle")
			var found bool
			for _, s := range sites {
				if s.Caller == nil || s.PC < s.Caller.Entry || s.PC >= s.Caller.End {
					t.Errorf("site %#x is outside its caller %+v", s.PC, s.Caller)
					continue
				}
				if fr, ok := opt.PCToFrame(s.PC); !ok || fr.Function == "" {
					t.Errorf("site %#x has no frame", s.PC)
				}
				if s.Caller != handle {
					continue
				}
				found = true
				if len(s.Calls) != 1 || s.Calls[0].Function != "main.handle" || s.Calls[0].Line != callLine ||
					!strings.HasSuffix(s.Calls[0].File, "/target/main.go") {
					t.Errorf("site in main.handle: Calls = %+v, want main.handle at main.go:%d", s.Calls, callLine)
				}
				vs, err := opt.InlinedVars(s)
				if err != nil {
					t.Fatal(err)
				}
				o, ok := varsByName(vs)["o"]
				if !ok || !o.Param || o.Type == nil {
					t.Errorf("InlinedVars = %+v, want the parameter o", vs)
				}
			}
			if !found {
				t.Errorf("InlinedSites(main.label) = %+v, none in main.handle [%#x, %#x)", sites, handle.Entry, handle.End)
			}

			// ownerName は label に埋め込まれ、その label が handle に埋め込まれる。フレームは内側から並ぶ。
			nestedLine := testtarget.Line(t, "// probe:nested")
			var nested bool
			for _, s := range opt.InlinedSites("main.ownerName") {
				if s.Caller != handle {
					continue
				}
				nested = true
				want := []binfo.InlinedCall{{Function: "main.label", Line: nestedLine}, {Function: "main.handle", Line: callLine}}
				if len(s.Calls) != len(want) {
					t.Fatalf("nested site: Calls = %+v, want %+v", s.Calls, want)
				}
				for i, c := range s.Calls {
					if c.Function != want[i].Function || c.Line != want[i].Line || !strings.HasSuffix(c.File, "/target/main.go") {
						t.Errorf("nested site: Calls[%d] = %+v, want %+v in main.go", i, c, want[i])
					}
				}
			}
			if !nested {
				t.Error("optimized build: main.ownerName must be inlined into main.label inside main.handle")
			}
		})
	}
}

func TestLineAndVariables(t *testing.T) {
	line := testtarget.MarkerLine(t)
	for _, tc := range testtarget.Toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			bin := open(t, testtarget.Build{Toolchain: tc})
			f := one(t, bin, "main.handle")
			files := bin.SourceFiles("main.go")
			var file string
			for _, s := range files {
				if strings.HasSuffix(s, "testdata/target/main.go") {
					file = s
				}
			}
			if file == "" {
				t.Fatalf("SourceFiles(main.go) = %v", files)
			}
			addr, err := bin.LineAddr(f, file, line)
			if err != nil {
				t.Fatal(err)
			}
			if fr, ok := bin.PCToFrame(addr); !ok || fr.Line != line || fr.Function != "main.handle" {
				t.Errorf("PCToFrame(LineAddr) = %+v, want main.handle line %d", fr, line)
			}
			if _, err := bin.LineAddr(f, file, 1); !errors.Is(err, binfo.ErrNotFound) {
				t.Errorf("LineAddr(line 1) error = %v, want ErrNotFound", err)
			}

			// 入口: 引数 r はレジスタ（ABIInternal）。名前のある戻り値 total とローカル変数も DWARF には出る。
			entry := varsByName(mustVars(t, bin, f, f.Entry))
			r := entry["r"]
			if !r.Param || r.LocErr != nil || len(r.Loc.Pieces) != 1 || !r.Loc.Pieces[0].InReg {
				t.Errorf("r at entry = %+v, want a parameter in a register", r)
			}

			// 行: r はスタックに退避され、doubled が見え、ループの i はまだ見えない。
			at := varsByName(mustVars(t, bin, f, addr))
			if r := at["r"]; r.LocErr != nil || r.Loc.Pieces[0].InReg {
				t.Errorf("r at line = %+v, want a stack slot", r)
			}
			if d, ok := at["doubled"]; !ok || d.Param || d.LocErr != nil {
				t.Errorf("doubled at line = %+v (present %v)", d, ok)
			}
			if _, ok := at["i"]; ok {
				t.Error("i is visible before its block")
			}

			// RET: 名前のある戻り値 total が読める位置にある。CFA はスタックポインタから。
			rets, err := bin.Rets(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, pc := range rets {
				total := varsByName(mustVars(t, bin, f, pc))["total"]
				if !total.Return || total.LocErr != nil {
					t.Errorf("total at RET %#x = %+v, want a named result with a location", pc, total)
				}
				reg, _, err := bin.CFA(pc)
				if err != nil {
					t.Errorf("CFA(%#x): %v", pc, err)
				}
				if want := map[binfo.Arch]int{binfo.AMD64: 7, binfo.ARM64: 31}[bin.Arch]; reg != want {
					t.Errorf("CFA register at RET = %d, want the stack pointer %d", reg, want)
				}
			}
		})
	}
}

func mustVars(t *testing.T, bin *binfo.Binary, f *binfo.Func, pc uint64) []binfo.Var {
	t.Helper()
	vs, err := bin.Vars(f, pc)
	if err != nil {
		t.Fatal(err)
	}
	return vs
}

func TestTypes(t *testing.T) {
	for _, tc := range testtarget.Toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			bin := open(t, testtarget.Build{Toolchain: tc})
			addr, typ, err := bin.RuntimeType("*main.owner")
			if err != nil {
				t.Fatal(err)
			}
			if addr == 0 || typ == nil {
				t.Errorf("RuntimeType = %#x, %v", addr, typ)
			}
			if _, _, err := bin.RuntimeType("*main.missing"); !errors.Is(err, binfo.ErrNotFound) {
				t.Errorf("RuntimeType(missing) error = %v", err)
			}
			goid, err := bin.GoroutineField("goid")
			if err != nil || goid.Offset <= 0 {
				t.Errorf("GoroutineField(goid) = %+v, %v", goid, err)
			}
			if _, err := bin.GoroutineField("parentGoid"); err != nil {
				t.Errorf("GoroutineField(parentGoid): %v", err)
			}
			req, err := bin.Type("main.request")
			if err != nil {
				t.Fatal(err)
			}
			// 小文字のフィールドも DWARF に出る（0008 の「確かめていないこと」の3）。
			if f, err := binfo.FieldOf(req, "status"); err != nil || f.Offset == 0 {
				t.Errorf("FieldOf(status) = %+v, %v", f, err)
			}
		})
	}
}

func TestShortTypeName(t *testing.T) {
	for in, want := range map[string]string{
		"*go.etcd.io/etcd/api/v3/etcdserverpb.TxnResponse": "*etcdserverpb.TxnResponse",
		"main.owner":                      "main.owner",
		"**k8s.io/api/apps/v1.Deployment": "**v1.Deployment",
		"int":                             "int",
		// スライスや map の型は短くしない（要素の型の *core.Pod と見分けられなくなる）。
		"*[]k8s.io/kubernetes/pkg/apis/core.Pod":     "*[]k8s.io/kubernetes/pkg/apis/core.Pod",
		"map[string]k8s.io/api/core/v1.Pod":          "map[string]k8s.io/api/core/v1.Pod",
		"[]*k8s.io/kubernetes/pkg/apis/core.Service": "[]*k8s.io/kubernetes/pkg/apis/core.Service",
	} {
		if got := binfo.ShortTypeName(in); got != want {
			t.Errorf("ShortTypeName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := binfo.StripTypeArgs("k8s.io/client-go/util/workqueue.(*Typed[go.shape.string]).Add"); got != "k8s.io/client-go/util/workqueue.(*Typed).Add" {
		t.Errorf("StripTypeArgs = %q", got)
	}
}

// 範囲が逆さまの関数（壊れた DWARF）は panic せずに ErrNotFound を返す。
func TestInvalidFuncRange(t *testing.T) {
	bin := open(t, testtarget.Build{Toolchain: testtarget.Toolchains()[0]})
	f := *one(t, bin, "main.handle")
	f.Entry, f.End = f.End, f.Entry
	if _, err := bin.Rets(&f); !errors.Is(err, binfo.ErrNotFound) {
		t.Errorf("Rets with an inverted range = %v, want ErrNotFound", err)
	}
}
