//go:build linux && amd64

package expr_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/space"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// want は値の確かめ。path は子をたどる名前（"" は名前のない子、ポインタの先や interface の中身）。
type want struct {
	path     []string
	text     string // prefix が真なら先頭が一致すればよい
	prefix   bool
	concrete string
	// space と pointsTo は、空でなければ値の空間とポインタの先の空間（docs/experiments/0027-memory-space.md の案B）。
	// 正解は testtarget のエスケープ解析の結果（go build -gcflags=-m）と Go の決まりから決める。
	space, pointsTo domain.Space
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
					// 入口の引数はレジスタにある。&request{...} は main の外に出ない（-m: does not escape）ので、
					// ポインタの先は観測した goroutine のスタック。
					{path: []string{"r"}, text: "*main.request {Name: (string len 1, not read), Replicas: 3, Meta: (*main.meta)(0x", prefix: true,
						space: domain.SpaceRegister, pointsTo: domain.SpaceStack},
					// &meta{...} はヒープに移る（-m: escapes to heap）。
					{path: []string{"r", "", "Meta"}, text: "(*main.meta)(0x", prefix: true, space: domain.SpaceStack, pointsTo: domain.SpaceHeap},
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
					// 256 より小さい整数を interface に入れると、runtime.staticuint64s を指す（Go 1.27.4 の
					// src/runtime/iface.go:385）。staticuint64s は読み出し専用に置かれる（同じファイルの 713 行目の注釈。
					// go tool nm でも R）。
					{path: []string{"st"}, text: "interface {}(main.code) 2", concrete: "main.code", space: domain.SpaceRegister, pointsTo: domain.SpaceRodata},
				},
			})
			if !b.Optimized { // 最適化したビルドでは add は埋め込まれ、行の位置とローカル変数が残るとは限らない
				g := fn(t, bin, "main.(*queue[...]).add")
				probes = append(probes, valueProbe{addr: g.Entry, vars: entryVars(t, bin, g), wants: []want{
					// 1バイトの文字列は、[]byte から作るときも割り当てず runtime.staticuint64s を指す（Go 1.27.4 の
					// src/runtime/string.go:160）。
					{path: []string{"item"}, text: `"a"`, space: domain.SpaceRegister, pointsTo: domain.SpaceRodata},
					{path: []string{"q"}, text: "*main.queue[go.shape.string] {items: []go.shape.string len: 0, cap: 0, nil}"},
				}})
				line := testtarget.Line(t, "// probe:escape")
				addr, vs := lineVars(t, bin, f, line)
				probes = append(probes, valueProbe{addr: addr, vars: vs, wants: []want{
					// tag はヒープに移り（-m: moved to heap: tag）、中身の "id-" + n もヒープ。
					{path: []string{"tag"}, text: `"id-a"`, space: domain.SpaceHeap, pointsTo: domain.SpaceHeap},
					// -N -l では、本体のローカル変数はフレーム（スタック）に置かれる。
					{path: []string{"doubled"}, text: "6", space: domain.SpaceStack},
				}})
				rets, err := bin.Rets(f)
				if err != nil {
					t.Fatal(err)
				}
				vs, err = bin.Vars(f, rets[len(rets)-1])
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
				fv := prog.Values(expr.Run(prog, regs, mem), 0, classifier(t, bin, mem))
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
						case w.space != "" && v.Space != w.space, w.pointsTo != "" && v.PointsTo != w.pointsTo:
							t.Errorf("at %#x: %q is in %q and points to %q, want %q and %q", addr, w.path, v.Space, v.PointsTo, w.space, w.pointsTo)
						}
						if err := v.CheckSpaces(); err != nil {
							t.Errorf("at %#x: %v", addr, err)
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

// hiding は、mem から hidden の範囲を読めなくしたメモリ（プロセスが触っていないページは、カーネルの eBPF が読めない）。
type hiding struct {
	mem    expr.Memory
	hidden [][2]uint64 // [lo, hi)
}

func (h hiding) ReadAt(p []byte, addr int64) (int, error) {
	lo, hi := uint64(addr), uint64(addr)+uint64(len(p))
	for _, r := range h.hidden {
		if lo < r[1] && r[0] < hi {
			return 0, errors.New("not present")
		}
	}
	return h.mem.ReadAt(p, addr)
}

// TestValuesWithoutTypeDescriptor は、interface の中身の型の記述子を読めないときも、中身の値を読むこと（#686）。
// 中身の型は記述子のアドレスから DWARF で決まり、中身は 4 KiB の境目までコピーしたものを型の大きさで切る。
func TestValuesWithoutTypeDescriptor(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			var hidden [][2]uint64
			for _, name := range []string{"*main.owner", "main.code"} {
				addr, _, err := bin.RuntimeType(name)
				if err != nil {
					t.Fatal(err)
				}
				hidden = append(hidden, [2]uint64{addr, addr + 64}) // abi.PtrType（56 バイト）を含む
			}
			d := fn(t, bin, "main.describe")
			prog, err := expr.CompileWithValues(bin, entryVars(t, bin, d), "", nil)
			if err != nil {
				t.Fatal(err)
			}
			hit := false
			stopAt(t, testtarget.Binary(t, b), "a\n", []uint64{d.Entry}, func(_ uint64, regs []uint64, mem expr.Memory) {
				hit = true
				mem = hiding{mem: mem, hidden: hidden}
				fv := prog.Values(expr.Run(prog, regs, mem), 0, classifier(t, bin, mem))
				body, _ := find(fv.Args, []string{"body"})
				// *main.owner は 32 バイト。4 KiB の境目の手前にあると後ろのフィールドが切れるので、先頭だけ比べる。
				if body.ConcreteType != "*main.owner" || !strings.HasPrefix(body.Text, "interface {}(*main.owner) *main.owner {Name: ") {
					t.Errorf("body = %+v", body)
				}
				if st, _ := find(fv.Args, []string{"st"}); st.ConcreteType != "main.code" || st.Text != "interface {}(main.code) 2" {
					t.Errorf("st = %+v", st)
				}
			})
			if !hit {
				t.Error("never stopped at main.describe")
			}
		})
	}
}

// TestFunctionsInInterface は、interface に入れた関数の値が、そのまま渡した関数と同じアドレスになること。関数の値はポインタの形なので、
// interface の data ワードには、関数の値そのものがある。data ワードが指す先を読むと、関数のコードのアドレスになってしまう。
func TestFunctionsInInterface(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			f := fn(t, bin, "main.boxed")
			prog, err := expr.CompileWithValues(bin, entryVars(t, bin, f), "", nil)
			if err != nil {
				t.Fatal(err)
			}
			hit := false
			stopAt(t, testtarget.Binary(t, b), "a\n", []uint64{f.Entry}, func(_ uint64, regs []uint64, mem expr.Memory) {
				hit = true
				args := prog.Values(expr.Run(prog, regs, mem), 0, classifier(t, bin, mem)).Args
				plain, ok := find(args, []string{"plain", "Label"})
				addr, found := strings.CutPrefix(plain.Text, "main.hook ")
				if !ok || !found {
					t.Fatalf("plain = %+v", plain)
				}
				for _, path := range [][]string{{"inIface", ""}, {"inStruct", "", "Label"}} {
					v, ok := find(args, path)
					if !ok || !strings.HasSuffix(v.Text, " "+addr) {
						t.Errorf("%q = %q (found %v), want the same address as plain, %s", path, v.Text, ok, addr)
					}
				}
				if v, _ := find(args, []string{"inIface"}); v.ConcreteType != "main.hook" {
					t.Errorf("the concrete type of inIface = %q, want main.hook", v.ConcreteType)
				}
			})
			if !hit {
				t.Error("never stopped at main.boxed")
			}
		})
	}
}

// TestPointersInInterface は、interface に入れた構造体の中のポインタが、そのまま渡したポインタと同じアドレスになること（#932）。大きさ 0 の
// フィールドとポインタ1つだけの構造体を、interface の data に直接置くかは、Go のバージョンで違う。式の .(型) でも同じに読む。
func TestPointersInInterface(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			f := fn(t, bin, "main.boxedLead")
			prog, err := expr.CompileWithValues(bin, entryVars(t, bin, f), "", []string{"inIface.(main.lead).p.Name", "inWide.(main.wide).q.Name"})
			if err != nil {
				t.Fatal(err)
			}
			hit := false
			stopAt(t, testtarget.Binary(t, b), "a\n", []uint64{f.Entry}, func(_ uint64, regs []uint64, mem expr.Memory) {
				hit = true
				frame := expr.Run(prog, regs, mem)
				if _, got := prog.Eval(frame, 0); !slices.Equal(got, []string{"a", "a"}) {
					t.Errorf("extracted %q, want the name of the owner twice", got)
				}
				args := prog.Values(frame, 0, classifier(t, bin, mem)).Args
				plain, ok := find(args, []string{"plain", "p"})
				if !ok || !strings.HasPrefix(plain.Text, "(*main.owner)(0x") {
					t.Fatalf("plain = %+v", plain)
				}
				for _, path := range [][]string{{"inIface", "", "p"}, {"inWide", "", "p"}, {"inWide", "", "q"}} {
					if v, ok := find(args, path); !ok || v.Text != plain.Text {
						t.Errorf("%q = %q (found %v), want the same address as plain, %s", path, v.Text, ok, plain.Text)
					}
				}
			})
			if !hit {
				t.Error("never stopped at main.boxedLead")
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
	fv := prog.Values(expr.Frame{}, 0, space.Classifier{})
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
	vs, err := bin.Vars(f, addr)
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

// classifier は、止めたプロセスのアドレスの空間を決める部品を作る（testtarget は PIE でないので bias は 0）。
func classifier(t *testing.T, bin *binfo.Binary, mem expr.Memory) space.Classifier {
	t.Helper()
	var c space.Classifier
	for _, s := range bin.Sections() {
		c.Sections = append(c.Sections, space.Section{Range: space.Range{Lo: s.Lo, Hi: s.Hi}, Space: s.Space})
	}
	h, err := bin.HeapArenas()
	if err != nil {
		t.Fatal(err)
	}
	c.Arenas = space.NewMemArenas(mem, space.HeapArenas{L1: h.L1, Base: h.Base, Shift: h.Shift, L2Entries: h.L2Entries})
	return c
}
