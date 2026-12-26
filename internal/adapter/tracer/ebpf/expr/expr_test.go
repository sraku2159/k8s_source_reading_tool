package expr_test

import (
	"debug/dwarf"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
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
	vs, err := bin.Vars(f, f.Entry)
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

func TestCompileRejects(t *testing.T) {
	bin := open(t, testtarget.Build{})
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

// Go 1.8 以前のデバッグ情報では、同じ名前の変数の2つ目からに番号が付き、どれがそのアドレスの変数かは分からない。初めの1つに式が合わなければ、
// 式の合う変数が1つだけのときに、それを読む。
func TestCompileChoosesAmongSameNames(t *testing.T) {
	bin := open(t, testtarget.Build{})
	f := handle(t, bin)
	vars, err := bin.Vars(f, f.Entry)
	if err != nil {
		t.Fatal(err)
	}
	named := func(from, to string) binfo.Var {
		i := slices.IndexFunc(vars, func(v binfo.Var) bool { return v.Name == from })
		if i < 0 {
			t.Fatalf("main.handle has no variable %s", from)
		}
		v := vars[i]
		v.Name = to
		return v
	}
	unassigned := named("r", "x#1")
	unassigned.Unassigned = true
	for _, tc := range []struct {
		name string
		vars []binfo.Var
		ok   bool
	}{
		{"the first one fits", []binfo.Var{named("r", "x"), named("total", "x#1")}, true},
		{"another one fits", []binfo.Var{named("total", "x"), named("r", "x#1")}, true},
		// 初めの1つで翻訳できれば、ほかも合うかは見ない。
		{"the first one and another one fit", []binfo.Var{named("r", "x"), named("r", "x#1")}, true},
		{"the first one is gone", []binfo.Var{named("r", "x#1")}, true},
		{"none fits", []binfo.Var{named("total", "x"), named("total", "x#1")}, false},
		{"two others fit", []binfo.Var{named("total", "x"), named("r", "x#1"), named("r", "x#2")}, false},
		{"the one that fits has no value yet", []binfo.Var{named("total", "x"), unassigned}, false},
		{"another name fits", []binfo.Var{named("total", "x"), named("r", "y#1")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := expr.Compile(bin, tc.vars, "x.Replicas > 0", []string{"x.Name"})
			if tc.ok && err != nil {
				t.Errorf("Compile = %v, want nil", err)
			}
			if !tc.ok && !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Compile = %v, want ErrInvalidArgument", err)
			}
		})
	}
}

func TestCompileSharesReads(t *testing.T) {
	bin := open(t, testtarget.Build{})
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
	bin := open(t, testtarget.Build{})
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

// TestStackRangeIsOneRead は、フレームの値の手順が、観測した goroutine のスタックの範囲（g.stack の lo と hi）を
// 16 バイトの読み出し1回でコピーすることを確かめる（#568 の受入条件「カーネルの時間が 16 バイトの読み出し1回ぶんしか
// 増えない」）。変数がなければ、値の手順はスタックの範囲を読む命令だけになる。
func TestStackRangeIsOneRead(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			base, err := expr.Compile(bin, nil, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			prog, err := expr.CompileWithValues(bin, nil, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			added := prog.Ops[len(base.Ops):]
			consts := map[uint8]int64{}
			var reads []expr.Op
			for _, o := range added {
				switch o.Code {
				case expr.OpConst:
					consts[o.Dst] = o.Imm
				case expr.OpLoad, expr.OpBytes:
					reads = append(reads, o)
				}
			}
			if len(reads) != 1 || reads[0].Code != expr.OpBytes || consts[reads[0].B] != 16 {
				t.Errorf("the stack range is read by %v, want one read of 16 bytes", added)
			}
		})
	}
}

// TestTypeNameOfUnsafePointer は、unsafe.Pointer（参照先の型がないポインタ）の型名が "*void" でなく
// "unsafe.Pointer" になり、ほかのポインタの型名は変わらないことを確かめる（#716）。
func TestTypeNameOfUnsafePointer(t *testing.T) {
	intType := &dwarf.IntType{BasicType: dwarf.BasicType{CommonType: dwarf.CommonType{Name: "int", ByteSize: 8}}}
	cases := []struct {
		t    dwarf.Type
		want string
	}{
		{&dwarf.PtrType{CommonType: dwarf.CommonType{ByteSize: 8}, Type: &dwarf.VoidType{}}, "unsafe.Pointer"},
		{&dwarf.PtrType{CommonType: dwarf.CommonType{ByteSize: 8}, Type: intType}, "*int"},
		{&dwarf.PtrType{CommonType: dwarf.CommonType{Name: "*main.request", ByteSize: 8}, Type: intType}, "*main.request"},
	}
	for _, c := range cases {
		if got := expr.TypeName(c.t); got != c.want {
			t.Errorf("TypeName(%v) = %q, want %q", c.t, got, c.want)
		}
	}
}
