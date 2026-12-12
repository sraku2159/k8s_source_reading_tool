//go:build linux && amd64

package expr_test

import (
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// want は値の確かめ。path は子をたどる名前（"" は名前のない子、ポインタの先や interface の中身）。
type want struct {
	path     []string
	text     string // prefix が真なら先頭が一致すればよい
	prefix   bool
	concrete string
}

type valueProbe struct {
	addr  uint64
	vars  []binfo.Var
	wants []want
}

// TestValuesOnLiveProcess は、フレームの値（0009 の案A）を、動いているプロセスで読む。読む手順は Go の実装（Run）で
// 実行する（eBPF のプログラムでの確かめは、契約テストでする）。
func TestValuesOnLiveProcess(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			f := handle(t, bin)
			probes := []valueProbe{{
				addr: f.Entry, vars: entryVars(t, bin, f),
				wants: []want{
					{path: []string{"r"}, text: "*main.request {Name: (string len 1, not read), Replicas: 3, Meta: (*main.meta)(0x", prefix: true},
					{path: []string{"r", "", "status"}, text: "2"},
					{path: []string{"r", "", "Ready"}, text: "true"},
					{path: []string{"r", "", "Delta"}, text: "-2"},
					{path: []string{"r", "", "Err"}, text: "nil"},
					{path: []string{"r", "", "Body"}, text: "interface {}(*main.owner) (not read)", concrete: "*main.owner"},
					{path: []string{"r", "", "Items"}, text: "[]*main.item len: 1, cap: 1, (not read)"},
					{path: []string{"r", "", "Tags"}, text: "main.labels len: 2, cap: 2, (not read)"},
				},
			}}
			d := fn(t, bin, "main.describe")
			probes = append(probes, valueProbe{
				addr: d.Entry, vars: entryVars(t, bin, d),
				wants: []want{
					{path: []string{"body"}, text: "interface {}(*main.owner) *main.owner {Name: (string len 1, not read), ID: \"\"}", concrete: "*main.owner"},
					{path: []string{"err"}, text: "nil"},
					{path: []string{"st"}, text: "interface {}(main.code) 2", concrete: "main.code"},
				},
			})
			if !b.Optimized { // 最適化したビルドでは add は埋め込まれ、行の位置とローカル変数が残るとは限らない
				g := fn(t, bin, "main.(*queue[...]).add")
				probes = append(probes, valueProbe{addr: g.Entry, vars: entryVars(t, bin, g), wants: []want{
					{path: []string{"item"}, text: `"a"`},
					{path: []string{"q"}, text: "*main.queue[go.shape.string] {items: []go.shape.string len: 0, cap: 0, nil}"},
				}})
				line := testtarget.Line(t, "// probe:escape")
				addr, vs := lineVars(t, bin, f, line)
				probes = append(probes, valueProbe{addr: addr, vars: vs, wants: []want{
					{path: []string{"tag"}, text: `"id-a"`},
					{path: []string{"doubled"}, text: "6"},
				}})
				rets, err := bin.Rets(f)
				if err != nil {
					t.Fatal(err)
				}
				vs, err = bin.Vars(f, rets[len(rets)-1], 0)
				if err != nil {
					t.Fatal(err)
				}
				probes = append(probes, valueProbe{addr: rets[len(rets)-1], vars: vs, wants: []want{{path: []string{"total"}, text: "13"}}})
			}

			progs := map[uint64]*expr.Program{}
			var addrs []uint64
			for _, p := range probes {
				prog, err := expr.CompileWithValues(bin, p.vars, "", nil)
				if err != nil {
					t.Fatalf("CompileWithValues at %#x: %v", p.addr, err)
				}
				progs[p.addr] = prog
				addrs = append(addrs, p.addr)
			}
			hits := map[uint64]bool{}
			stopAt(t, testtarget.Binary(t, b), "a\n", addrs, func(addr uint64, regs []uint64, mem expr.Memory) {
				hits[addr] = true
				prog := progs[addr]
				fv := prog.Values(expr.Run(prog, regs, mem), 0)
				all := append(append([]domain.Value{}, fv.Args...), fv.Locals...)
				for _, p := range probes {
					if p.addr != addr {
						continue
					}
					for _, w := range p.wants {
						v, ok := find(all, w.path)
						switch {
						case !ok:
							t.Errorf("at %#x: no value %q in %+v", addr, w.path, all)
						case v.Unreadable != "":
							t.Errorf("at %#x: %q is unreadable: %s", addr, w.path, v.Unreadable)
						case w.prefix && !strings.HasPrefix(v.Text, w.text), !w.prefix && v.Text != w.text:
							t.Errorf("at %#x: %q = %q, want %q", addr, w.path, v.Text, w.text)
						case v.ConcreteType != w.concrete:
							t.Errorf("at %#x: concrete type of %q = %q, want %q", addr, w.path, v.ConcreteType, w.concrete)
						}
					}
				}
			})
			for _, p := range probes {
				if !hits[p.addr] {
					t.Errorf("never stopped at %#x", p.addr)
				}
			}
		})
	}
}

// TestValuesBudget は、値の手順が上限に収まらないときも、条件と取り出す式の翻訳を断らないこと。
func TestValuesBudget(t *testing.T) {
	bin := open(t, testtarget.Build{})
	f := handle(t, bin)
	vars := entryVars(t, bin, f)
	// 同じ変数を、文字列の上限を超えるまで並べる（1つあたり2つ以上の文字列を使う）。
	var many []binfo.Var
	for len(many) < expr.MaxStrings {
		many = append(many, vars...)
	}
	prog, err := expr.CompileWithValues(bin, many, "r.Replicas > 0", []string{"r.Name"})
	if err != nil {
		t.Fatal(err)
	}
	if prog.NumStrings > expr.MaxStrings || len(prog.Ops) > expr.MaxOps || prog.NumSlots > expr.MaxSlots {
		t.Fatalf("over the limits: %d strings, %d ops, %d slots", prog.NumStrings, len(prog.Ops), prog.NumSlots)
	}
	fv := prog.Values(expr.Frame{}, 0)
	if got := len(fv.Args) + len(fv.Locals); got != len(many) {
		t.Fatalf("%d values, want %d", got, len(many))
	}
	last := append(fv.Args, fv.Locals...)[len(many)-1]
	if last.Unreadable == "" {
		t.Errorf("the last value is readable, want it marked unreadable for the budget: %+v", last)
	}
}

func fn(t *testing.T, bin *binfo.Binary, name string) *binfo.Func {
	t.Helper()
	fs, err := bin.Funcs(name)
	if err != nil || len(fs) == 0 {
		t.Fatalf("Funcs(%s) = %v, %v", name, fs, err)
	}
	return fs[0]
}

func lineVars(t *testing.T, bin *binfo.Binary, f *binfo.Func, line int) (uint64, []binfo.Var) {
	t.Helper()
	var file string
	for _, s := range bin.SourceFiles("main.go") {
		if strings.HasSuffix(s, "testdata/target/main.go") {
			file = s
		}
	}
	addr, err := bin.LineAddr(f, file, line)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := bin.Vars(f, addr, line)
	if err != nil {
		t.Fatal(err)
	}
	return addr, vs
}

func find(vs []domain.Value, path []string) (domain.Value, bool) {
	for _, v := range vs {
		if v.Name != path[0] {
			continue
		}
		if len(path) == 1 {
			return v, true
		}
		return find(v.Children, path[1:])
	}
	return domain.Value{}, false
}
