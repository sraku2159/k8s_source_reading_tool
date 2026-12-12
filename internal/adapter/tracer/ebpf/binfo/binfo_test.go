package binfo_test

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
)

// 対象は testdata/target を、テストを動かしている Go（と KAIDOKU_BINFO_GO_VERSIONS に挙げた版）でビルドする。
// 例: KAIDOKU_BINFO_GO_VERSIONS=go1.24.13,go1.26.2 go test ./internal/adapter/tracer/ebpf/binfo/
// （Go の版の自動取得を使うので、初回はネットワークが要る）。

type build struct {
	toolchain string // 空ならテストを動かしている Go
	optimized bool
}

var (
	buildMu  sync.Mutex
	built    = map[build]string{}
	buildDir string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "kaidoku-binfo-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	buildDir = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// targetBinary は testdata/target をビルドしたバイナリを返す。同じ組み合わせは1回だけビルドする。
func targetBinary(t *testing.T, b build) string {
	t.Helper()
	buildMu.Lock()
	defer buildMu.Unlock()
	if p, ok := built[b]; ok {
		return p
	}
	out := filepath.Join(buildDir, fmt.Sprintf("target-%s-%v", b.toolchain, b.optimized))
	args := []string{"build", "-o", out}
	if !b.optimized {
		args = append(args, "-gcflags=all=-N -l")
	}
	cmd := exec.Command("go", append(args, ".")...)
	cmd.Dir = "testdata/target"
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0")
	if b.toolchain != "" {
		cmd.Env = append(cmd.Env, "GOTOOLCHAIN="+b.toolchain)
	}
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build target (%+v): %v\n%s", b, err, o)
	}
	built[b] = out
	return out
}

func toolchains() []string {
	out := []string{""}
	for _, v := range strings.Split(os.Getenv("KAIDOKU_BINFO_GO_VERSIONS"), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func open(t *testing.T, b build) *binfo.Binary {
	t.Helper()
	bin, err := binfo.Open(targetBinary(t, b))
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

// markerLine は testdata/target/main.go の「probe:line」の行。
func markerLine(t *testing.T) int {
	t.Helper()
	f, err := os.Open("testdata/target/main.go")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		if strings.Contains(sc.Text(), "// probe:line") {
			return n
		}
	}
	t.Fatal("no probe:line marker")
	return 0
}

func varsByName(vs []binfo.Var) map[string]binfo.Var {
	m := map[string]binfo.Var{}
	for _, v := range vs {
		m[v.Name] = v
	}
	return m
}

func TestFunctionsAndReturns(t *testing.T) {
	for _, tc := range toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			bin := open(t, build{toolchain: tc})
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

func TestGenericFunction(t *testing.T) {
	bin := open(t, build{})
	for _, name := range []string{"main.(*queue[...]).add", "main.(*queue[string]).add", "main.(*queue[go.shape.string]).add"} {
		f := one(t, bin, name)
		if !strings.HasPrefix(f.Name, "main.(*queue[") {
			t.Errorf("Funcs(%s) = %s", name, f.Name)
		}
		vs, err := bin.Vars(f, f.Entry, 0)
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := varsByName(vs)["item"]; !ok || v.LocErr != nil {
			t.Errorf("%s: item at entry = %+v (present %v)", name, v, ok)
		}
	}
}

func TestInlinedSites(t *testing.T) {
	nl := open(t, build{})
	if sites := nl.InlinedSites("main.label"); len(sites) != 0 {
		t.Errorf("-N -l build: InlinedSites(main.label) = %#x, want none", sites)
	}
	one(t, nl, "main.label")

	opt := open(t, build{optimized: true})
	sites := opt.InlinedSites("main.label")
	if len(sites) == 0 {
		t.Fatal("optimized build: main.label must be inlined somewhere")
	}
	handle := one(t, opt, "main.handle")
	inHandle := false
	for _, s := range sites {
		if s >= handle.Entry && s < handle.End {
			inHandle = true
		}
		if fr, ok := opt.PCToFrame(s); !ok || fr.Function == "" {
			t.Errorf("site %#x has no frame", s)
		}
	}
	if !inHandle {
		t.Errorf("InlinedSites(main.label) = %#x, none in main.handle [%#x, %#x)", sites, handle.Entry, handle.End)
	}
}

func TestLineAndVariables(t *testing.T) {
	line := markerLine(t)
	for _, tc := range toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			bin := open(t, build{toolchain: tc})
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
			entry := varsByName(mustVars(t, bin, f, f.Entry, 0))
			r := entry["r"]
			if !r.Param || r.LocErr != nil || len(r.Loc.Pieces) != 1 || !r.Loc.Pieces[0].InReg {
				t.Errorf("r at entry = %+v, want a parameter in a register", r)
			}

			// 行: r はスタックに退避され、doubled が見え、ループの i はまだ見えない。
			at := varsByName(mustVars(t, bin, f, addr, line))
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
				total := varsByName(mustVars(t, bin, f, pc, 0))["total"]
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

func mustVars(t *testing.T, bin *binfo.Binary, f *binfo.Func, pc uint64, line int) []binfo.Var {
	t.Helper()
	vs, err := bin.Vars(f, pc, line)
	if err != nil {
		t.Fatal(err)
	}
	return vs
}

func TestTypes(t *testing.T) {
	for _, tc := range toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			bin := open(t, build{toolchain: tc})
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
	} {
		if got := binfo.ShortTypeName(in); got != want {
			t.Errorf("ShortTypeName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := binfo.StripTypeArgs("k8s.io/client-go/util/workqueue.(*Typed[go.shape.string]).Add"); got != "k8s.io/client-go/util/workqueue.(*Typed).Add" {
		t.Errorf("StripTypeArgs = %q", got)
	}
}
