package expr_test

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
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 対象は binfo のテストと同じ ../binfo/testdata/target。KAIDOKU_BINFO_GO_VERSIONS に挙げた Go の版でもビルドする。
const targetDir = "../binfo/testdata/target"

type build struct {
	toolchain string
	optimized bool
}

var (
	buildMu  sync.Mutex
	built    = map[build]string{}
	buildDir string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "kaidoku-expr-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	buildDir = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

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
	cmd.Dir = targetDir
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

func builds() []build {
	out := []build{{}, {optimized: true}}
	for _, v := range strings.Split(os.Getenv("KAIDOKU_BINFO_GO_VERSIONS"), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, build{toolchain: v}, build{toolchain: v, optimized: true})
		}
	}
	return out
}

func (b build) String() string { return fmt.Sprintf("go=%s/optimized=%v", b.toolchain, b.optimized) }

func open(t *testing.T, b build) *binfo.Binary {
	t.Helper()
	bin, err := binfo.Open(targetBinary(t, b))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bin.Close() })
	return bin
}

func handle(t *testing.T, bin *binfo.Binary) *binfo.Func {
	t.Helper()
	fs, err := bin.Funcs("main.handle")
	if err != nil || len(fs) != 1 {
		t.Fatalf("Funcs(main.handle) = %v, %v", fs, err)
	}
	return fs[0]
}

// entryVars は関数の入口で見える変数（名前のある戻り値は、まだ値が入っていないので除く）。
func entryVars(t *testing.T, bin *binfo.Binary, f *binfo.Func) []binfo.Var {
	t.Helper()
	vs, err := bin.Vars(f, f.Entry, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []binfo.Var
	for _, v := range vs {
		if !v.Return {
			out = append(out, v)
		}
	}
	return out
}

func markerLine(t *testing.T) int {
	t.Helper()
	f, err := os.Open(filepath.Join(targetDir, "main.go"))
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

func TestCompileRejects(t *testing.T) {
	bin := open(t, build{})
	vars := entryVars(t, bin, handle(t, bin))
	for _, tc := range []struct{ cond, extract string }{
		{extract: "missing"},
		{extract: "r.Missing"},
		{extract: "r.Meta"},               // 構造体へのポインタは値にならない
		{extract: "*r.Meta"},              // 文法の外（domain が断る）
		{extract: "r.Name + r.Name"},      // + は整数だけ
		{extract: "r.Name.(*main.owner)"}, // interface でない
		{extract: "r.Body.(*main.nothing)"},
		{extract: "r.Replicas[0]"},
		{extract: "r.Items[r.Name]"},
		{extract: "string(r.Name)"}, // string() は []byte だけ
		{extract: "len(r.Replicas)"},
		{extract: "r.Name.len"}, // 文字列のフィールドは見せない
		{extract: "total"},      // 入口では名前のある戻り値は見えない
		{cond: "r.Replicas"},    // 条件は真偽値
		{cond: "r.Name == 1"},
		{cond: "r.Ready < true"},
		{cond: "r.Replicas == nil"},
	} {
		var extract []string
		if tc.extract != "" {
			extract = []string{tc.extract}
		}
		if _, err := expr.Compile(bin, vars, tc.cond, extract); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Compile(%q, %q) error = %v, want ErrInvalidArgument", tc.cond, tc.extract, err)
		}
	}
	tooMany := make([]string, domain.MaxExtractions+1)
	for i := range tooMany {
		tooMany[i] = "r.Name"
	}
	if _, err := expr.Compile(bin, vars, "", tooMany); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Compile(%d extractions) error = %v", len(tooMany), err)
	}
}

func TestCompileSharesReads(t *testing.T) {
	bin := open(t, build{})
	vars := entryVars(t, bin, handle(t, bin))
	one, err := expr.Compile(bin, vars, "", []string{"r.Meta.Owner.Name"})
	if err != nil {
		t.Fatal(err)
	}
	two, err := expr.Compile(bin, vars, "r.Meta.Owner.Name != \"\"", []string{"r.Meta.Owner.Name", "r.Meta.Owner.Name"})
	if err != nil {
		t.Fatal(err)
	}
	// 同じ道筋は1度だけ読む。
	if len(two.Ops) != len(one.Ops) || two.NumStrings != 1 {
		t.Errorf("ops = %d (want %d), strings = %d (want 1):\n%v", len(two.Ops), len(one.Ops), two.NumStrings, two.Ops)
	}
}

func TestEvalWithoutTarget(t *testing.T) {
	bin := open(t, build{})
	vars := entryVars(t, bin, handle(t, bin))
	p, err := expr.Compile(bin, vars, "", []string{"r.Name", "r.Replicas", "1 + 2", `"x"`, "true"})
	if err != nil {
		t.Fatal(err)
	}
	// 何も読めなかったときは、読む値は空で、定数はそのまま。
	match, got := p.Eval(expr.Frame{Slots: make([]expr.Slot, p.NumSlots), Strings: make([][]byte, p.NumStrings)}, 0)
	want := []string{"", "", "3", "x", "true"}
	if !match || strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Eval = %v, %q, want true, %q", match, got, want)
	}
	cond, err := expr.Compile(bin, vars, "r.Replicas > 1", nil)
	if err != nil {
		t.Fatal(err)
	}
	// 条件の値を読めないときは観測しない。
	if match, _ := cond.Eval(expr.Frame{Slots: make([]expr.Slot, cond.NumSlots)}, 0); match {
		t.Error("Eval matched an unreadable condition")
	}
}
