package ebpf

import (
	"go/parser"
	"go/token"
	"maps"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const oldSource = `package p

func f(n int) (total int, err error) {
	a := n
	if err := g(); err != nil {
		inner := 1
		return inner, err
	}
	b := a
	return b, nil
}

var h, i = func() {}, func() {}

func (r recv) long(n,
	m int) (total int, err error) {
	run(func() {
		err = g(n)
		use(err)
		if m, err := g(
			n); err != nil {
			use(m, err)
		}
	})
	return
}
`

func parseOld(t *testing.T, line int) *declarations {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", oldSource, 0)
	if err != nil {
		t.Fatal(err)
	}
	return declarationsAt(fset, f, line)
}

// Go 1.9 以前のデバッグ情報の形の変数（宣言の行と、戻り値かどうかがない）。
var oldVars = []binfo.Var{
	{Name: "n", Param: true, MaybeReturn: true},
	{Name: "total", Param: true, MaybeReturn: true},
	{Name: "~r1", Param: true, Return: true},
	{Name: "a"}, {Name: "&b"}, {Name: "inner"}, {Name: "captured"},
}

func TestSettled(t *testing.T) {
	f, long, literal := parseOld(t, 3), parseOld(t, 16), parseOld(t, 17)
	if f == nil || long == nil || literal == nil {
		t.Fatal("no declarations")
	}
	twice := []binfo.Var{{Name: "err"}, {Name: "err#1"}}
	noSource, sameName := string(domain.DoubtNoSource), string(domain.DoubtSameName)
	const unassigned = "unassigned"
	for name, tc := range map[string]struct {
		vars    []binfo.Var
		at      moment
		src     *declarations
		literal bool
		want    map[string]string
	}{
		"entry":                {oldVars[:3], moment{}, f, false, map[string]string{"n": "", "total": "return", "~r1": "return"}},
		"entry without source": {oldVars[:3], moment{}, nil, false, map[string]string{"n": noSource, "total": noSource, "~r1": "return"}},
		// Go 1.8 は、同じ名前のローカル変数があると、引数と戻り値の名前にも番号を付ける。
		"entry with a numbered result": {[]binfo.Var{{Name: "err#4", Param: true, MaybeReturn: true}}, moment{}, f, false,
			map[string]string{"err#4": "return"}},
		"the line that declares a": {oldVars[3:], moment{line: 4}, f, false,
			map[string]string{"a": unassigned, "&b": unassigned, "inner": unassigned, "captured": ""}},
		"in the block":    {oldVars[3:], moment{line: 7}, f, false, map[string]string{"a": "", "&b": unassigned, "inner": "", "captured": ""}},
		"after the block": {oldVars[3:], moment{line: 10}, f, false, map[string]string{"a": "", "&b": "", "inner": unassigned, "captured": ""}},
		"at the return in the block": {oldVars[3:], moment{line: 6, done: true}, f, false,
			map[string]string{"a": "", "&b": unassigned, "inner": "", "captured": ""}},
		"line without source":             {oldVars[3:5], moment{line: 10}, nil, false, map[string]string{"a": noSource, "&b": noSource}},
		"one variable of a name in scope": {twice[:1], moment{line: 7}, f, false, map[string]string{"err": ""}},
		"a moved result and a variable of its name": {[]binfo.Var{{Name: "&err"}, {Name: "err#1"}}, moment{line: 10}, f, false,
			map[string]string{"&err": sameName, "err#1": unassigned}},
		"two variables of a name, one assigned": {twice, moment{line: 7}, f, false, map[string]string{"err": sameName, "err#1": sameName}},
		"two variables of a name, none assigned": {twice, moment{line: 10}, f, false,
			map[string]string{"err": unassigned, "err#1": unassigned}},
		"a captured variable": {twice[:1], moment{line: 19}, literal, true, map[string]string{"err": ""}},
		"a captured variable and one of its name": {twice, moment{line: 19}, literal, true,
			map[string]string{"err": sameName, "err#1": sameName}},
		"a statement on two lines": {[]binfo.Var{{Name: "m"}}, moment{line: 21}, literal, true, map[string]string{"m": unassigned}},
		"after the statement":      {[]binfo.Var{{Name: "m"}}, moment{line: 22}, literal, true, map[string]string{"m": ""}},
		"declared in the debug information": {[]binfo.Var{{Name: "b", DeclLine: 9}, {Name: "c", DeclLine: 10}, {Name: "n", Param: true}},
			moment{line: 10}, nil, false, map[string]string{"b": "", "c": unassigned, "n": ""}},
		// Go 1.13 以前は、受け取った変数の宣言の行を、最初に使う行にする。
		"captured, declared where it is used": {[]binfo.Var{{Name: "n", DeclLine: 18}}, moment{line: 18}, literal, true, map[string]string{"n": ""}},
		"declared in the literal":             {[]binfo.Var{{Name: "err", DeclLine: 20}}, moment{line: 20}, literal, true, map[string]string{"err": unassigned}},
		"in a literal without source":         {[]binfo.Var{{Name: "n", DeclLine: 18}}, moment{line: 18}, nil, true, map[string]string{"n": noSource}},
	} {
		got := map[string]string{}
		for _, v := range settled(tc.vars, tc.at, tc.src, tc.literal) {
			got[v.Name] = string(v.Doubt)
			if v.Return {
				got[v.Name] += "return"
			}
			if v.Unassigned {
				got[v.Name] += unassigned
			}
		}
		if !maps.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
	if got := settled([]binfo.Var{{Name: "err#2", Param: true, MaybeReturn: true}}, moment{}, long, false); !got[0].Return {
		t.Errorf("a result of a function whose signature has two lines: %+v", got[0])
	}
}

func TestNeedsSource(t *testing.T) {
	declared, param := binfo.Var{Name: "b", DeclLine: 9}, binfo.Var{Name: "n", Param: true}
	for name, tc := range map[string]struct {
		v       binfo.Var
		at      moment
		literal bool
		want    bool
	}{
		"declared before":               {declared, moment{line: 10}, true, false},
		"declared on the line":          {declared, moment{line: 9}, false, false},
		"on the line, in a literal":     {declared, moment{line: 9}, true, true},
		"on the return, in a literal":   {declared, moment{line: 9, done: true}, true, false},
		"a parameter":                   {param, moment{line: 9}, true, false},
		"a parameter or a result":       {binfo.Var{Name: "n", Param: true, MaybeReturn: true}, moment{}, false, true},
		"no line":                       {binfo.Var{Name: "b"}, moment{line: 9}, false, true},
		"no line, but not read (entry)": {binfo.Var{Name: "b"}, moment{}, false, false},
	} {
		if got := needsSource([]binfo.Var{tc.v}, tc.at, tc.literal); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestIsLiteral(t *testing.T) {
	for name, want := range map[string]bool{
		"p.F.func1": true, "p.(*T).M.func2.1": true, "p.glob..func3": true, "p.F": false, "p.F.func1.G": false, "p.funcs": false,
	} {
		if got := isLiteral(name); got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}

// 行に関数がないか、2つ以上あれば、宣言を決めない。
func TestDeclarationsAt(t *testing.T) {
	for _, line := range []int{4, 13} {
		if d := parseOld(t, line); d != nil {
			t.Errorf("line %d: got %+v, want none", line, d)
		}
	}
}
