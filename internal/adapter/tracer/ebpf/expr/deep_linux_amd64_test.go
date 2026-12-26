//go:build linux && amd64

package expr_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/space"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// recordBytes は、Frame を ring buffer に送るときの、コピーした文字列と値の場所のバイト数（uprobe の struct record の
// data のうち、スタックを除いた部分）。文字列は見出し 8 バイトと、8 バイトの境目まで詰めた中身。
func recordBytes(p *expr.Program, f expr.Frame) int {
	n := 8 * p.NumSlots
	for _, s := range f.Strings {
		if s != nil {
			n += 8 + (len(s)+7)/8*8
		}
	}
	return n
}

// TestDeepValuesOnLiveProcess は、ディープコピーする観測（#598）が、ポインタの先の中の文字列、ポインタ、スライスを
// たどってコピーすること。ふだんの観測はポインタを1回たどった先だけ。
func TestDeepValuesOnLiveProcess(t *testing.T) {
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			f := handle(t, bin)
			vars := entryVars(t, bin, f)
			step, err := expr.CompileWithValues(bin, vars, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			deep, err := expr.CompileWithValues(bin, vars, "", nil, expr.Deep())
			if err != nil {
				t.Fatal(err)
			}
			if deep.NumStrings > expr.MaxStrings || len(deep.Ops) > expr.MaxOps || deep.NumSlots > expr.MaxSlots {
				t.Fatalf("over the limits: %d strings, %d ops, %d slots", deep.NumStrings, len(deep.Ops), deep.NumSlots)
			}
			var stepText, deepText string
			stopAt(t, testtarget.Binary(t, b), "a\n", []uint64{f.Entry}, func(_ uint64, regs []uint64, mem expr.Memory) {
				cls := classifier(t, bin, mem)
				sf, df := expr.Run(step, regs, mem), expr.Run(deep, regs, mem)
				stepText = first(t, step.Values(sf, 0, cls), "r").Text
				r := first(t, deep.Values(df, 0, cls), "r")
				deepText = r.Text
				if err := r.CheckSpaces(); err != nil {
					t.Error(err)
				}
				// 記録の大きさ（PR に書く）。
				t.Logf("record bytes at the entry of main.handle: step %d (%d strings), deep %d (%d strings)",
					recordBytes(step, sf), step.NumStrings, recordBytes(deep, df), deep.NumStrings)
			})
			if want := "*main.request {Name: (string len 1, not read), Replicas: 3, Meta: (*main.meta)(0x"; !strings.HasPrefix(stepText, want) {
				t.Errorf("step r = %s, want the prefix %s", stepText, want)
			}
			// ポインタを3回たどった先（owner の中の文字列）はたどらない。
			for _, want := range []string{
				`*main.request {Name: "a", Replicas: 3, `,
				`Meta: *main.meta {Owner: *main.owner {Name: (string len 7, not read), ID: (string len 4, not read)}}, `,
				`Items: []*main.item len: 1, cap: 1, [*main.item {Key: []uint8 len: 3, cap: 8, (not read), Rev: 7}], `,
				`Body: interface {}(*main.owner) (not read), `,
				`Tags: main.labels len: 2, cap: 2, ["a","b"]}`,
			} {
				if !strings.Contains(deepText, want) {
					t.Errorf("deep r = %s\nwant %s", deepText, want)
				}
			}
		})
	}
}

// TestDeepValuesBudget は、ディープコピーする手順が上限に収まらないときも、上限の中で止め、先に足した変数はディープコピーすること。
func TestDeepValuesBudget(t *testing.T) {
	bin := open(t, testtarget.Build{})
	f := handle(t, bin)
	vars := entryVars(t, bin, f)
	r := vars[0]
	if r.Name != "r" || len(r.Loc.Pieces) != 1 || !r.Loc.Pieces[0].InReg {
		t.Fatalf("the first variable at the entry = %+v, want r in a register", r)
	}
	// 同じ型の変数を、別のレジスタに置いたことにして並べる（同じ手順は1度しか足さないので、別のものにする）。
	many := []binfo.Var{r}
	for reg := range 16 {
		if reg == r.Loc.Pieces[0].Reg || reg == 7 { // 7 は SP
			continue
		}
		v := r
		v.Name = fmt.Sprintf("r%d", reg)
		v.Loc = binfo.Location{Pieces: []binfo.Piece{{InReg: true, Reg: reg}}}
		many = append(many, v)
	}
	prog, err := expr.CompileWithValues(bin, many, "", nil, expr.Deep())
	if err != nil {
		t.Fatal(err)
	}
	// 収まらない先で止めるので、最後の先（スライスなら4つ）のぶん余ることがある。
	if prog.NumStrings < expr.MaxStrings-4 || prog.NumStrings > expr.MaxStrings || len(prog.Ops) > expr.MaxOps || prog.NumSlots > expr.MaxSlots {
		t.Fatalf("%d strings, %d ops, %d slots; want the strings nearly used up and all within the limits", prog.NumStrings, len(prog.Ops), prog.NumSlots)
	}
	stopAt(t, testtarget.Binary(t, testtarget.Build{}), "a\n", []uint64{f.Entry}, func(_ uint64, regs []uint64, mem expr.Memory) {
		if v := first(t, prog.Values(expr.Run(prog, regs, mem), 0, space.Classifier{}), "r"); !strings.Contains(v.Text, `Name: "a"`) {
			t.Errorf("r = %s, want it written deep", v.Text)
		}
	})
}

func first(t *testing.T, fv *domain.FrameValues, name string) domain.Value {
	t.Helper()
	for _, v := range append(append([]domain.Value{}, fv.Args...), fv.Locals...) {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("no value %s", name)
	return domain.Value{}
}
