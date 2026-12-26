package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// sessionInterfaces は、ほかの interface のメソッドが返す interface。
// 契約テストとフェイク実装は、返す側の interface のものに含める。
var sessionInterfaces = map[string]string{
	"TraceSession":   "Tracer",
	"DebugSession":   "Debugger",
	"SnapshotView":   "SnapshotReader",
	"CaptureSession": "Capturer",
	"NetSession":     "NetObserver",
}

// TestEveryExtensionPointHasContractAndFake は、CLAUDE.md の「拡張点ごとに、共通の契約テスト、
// フェイク実装、依存の向きのテストの3つをそろえる」を確かめる。internal/core/port の interface ごとに、
// internal/core/contract の Run<名前> と、internal/adapter/<小文字の名前>/fake の、Run<名前> を呼ぶテストがあること。
//
// ほかの interface を埋め込んだだけの集約の interface（例: ComponentRuntime）は、自分の契約テストを持たない。
// 集約のフェイク実装（internal/adapter/<集約の小文字の名前>/fake）が、埋め込んだ interface の Run<名前> をすべて呼ぶこと。
// 集約に埋め込まれた interface は、集約のフェイク実装が Run<名前> を呼んでいれば、自分のフェイク実装はなくてよい。
func TestEveryExtensionPointHasContractAndFake(t *testing.T) {
	root := moduleRoot(t)
	ifaces := portInterfaces(t, filepath.Join(root, "internal", "core", "port"))
	if len(ifaces) == 0 {
		t.Fatal("no interfaces found in internal/core/port")
	}
	runs := exportedFuncs(t, filepath.Join(root, "internal", "core", "contract"))
	fakeCalls := func(owner, run string) bool {
		return testsCall(t, filepath.Join(root, "internal", "adapter", strings.ToLower(owner), "fake"), "contract."+run)
	}
	// aggregatesOf は、interface の名前から、それを埋め込んだ集約の名前へ。
	names := slices.Sorted(maps.Keys(ifaces))
	aggregatesOf := map[string][]string{}
	for _, n := range names {
		i := ifaces[n]
		if !i.aggregate() {
			continue
		}
		for _, e := range i.embeds {
			if _, ok := ifaces[e]; !ok {
				t.Errorf("%s embeds %s, which is not an interface in internal/core/port", i.name, e)
				continue
			}
			aggregatesOf[e] = append(aggregatesOf[e], i.name)
			if !fakeCalls(i.name, "Run"+e) {
				t.Errorf("the fake of %s does not pass the contract of the embedded %s: add a test calling contract.Run%s in internal/adapter/%s/fake",
					i.name, e, e, strings.ToLower(i.name))
			}
		}
	}

	for _, name := range names {
		i := ifaces[name]
		if i.aggregate() {
			continue
		}
		if parent, ok := sessionInterfaces[name]; ok {
			if _, ok := ifaces[parent]; !ok {
				t.Errorf("%s is covered by %s, but %s is not in internal/core/port", name, parent, parent)
			}
			continue
		}
		run := "Run" + name
		if !runs[run] {
			t.Errorf("%s has no contract test: add contract.%s in internal/core/contract", name, run)
		}
		owners := append([]string{name}, aggregatesOf[name]...)
		if !slices.ContainsFunc(owners, func(o string) bool { return fakeCalls(o, run) }) {
			t.Errorf("%s has no fake passing the contract: add a test calling contract.%s in internal/adapter/%s/fake",
				name, run, strings.ToLower(owners[len(owners)-1]))
		}
	}
}

// portInterface は、internal/core/port の interface の1つ。
type portInterface struct {
	name string
	// embeds は、埋め込んだ同じパッケージの interface の名前。methods は、自分で宣言したメソッドとほかのパッケージから
	// 埋め込んだ interface の数。
	embeds  []string
	methods int
}

// aggregate は、ほかの interface を埋め込んだだけの集約の interface かを返す。
func (i portInterface) aggregate() bool { return i.methods == 0 && len(i.embeds) > 0 }

// portInterfaces は、dir の公開された interface を名前で引けるように返す。
func portInterfaces(t *testing.T, dir string) map[string]portInterface {
	t.Helper()
	out := map[string]portInterface{}
	for _, f := range parseDir(t, dir) {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.TYPE {
				continue
			}
			for _, s := range g.Specs {
				ts := s.(*ast.TypeSpec)
				it, ok := ts.Type.(*ast.InterfaceType)
				if !ok || !ts.Name.IsExported() {
					continue
				}
				i := portInterface{name: ts.Name.Name}
				for _, m := range it.Methods.List {
					if id, ok := m.Type.(*ast.Ident); ok && len(m.Names) == 0 {
						i.embeds = append(i.embeds, id.Name)
					} else {
						i.methods++
					}
				}
				out[i.name] = i
			}
		}
	}
	return out
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	return filepath.Dir(goOutput(t, "env", "GOMOD"))
}

func parseDir(t *testing.T, dir string) []*ast.File {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	var files []*ast.File
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", e.Name(), err)
		}
		files = append(files, f)
	}
	return files
}

func exportedFuncs(t *testing.T, dir string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, f := range parseDir(t, dir) {
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.IsExported() {
				out[fn.Name.Name] = true
			}
		}
	}
	return out
}

// testsCall は、dir の _test.go のどれかが call（例: contract.RunTracer）を呼んでいるかを返す。
func testsCall(t *testing.T, dir, call string) bool {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	pkg, fn, _ := strings.Cut(call, ".")
	fset := token.NewFileSet()
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", e.Name(), err)
		}
		found := false
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, ok := c.Fun.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == pkg && sel.Sel.Name == fn {
					found = true
				}
			}
			return !found
		})
		if found {
			return true
		}
	}
	return false
}
