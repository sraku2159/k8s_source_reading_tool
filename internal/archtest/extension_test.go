package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// sessionInterfaces は、ほかの interface のメソッドが返す interface。
// 契約テストと偽の実装は、返す側の interface のものに含める。
var sessionInterfaces = map[string]string{
	"TraceSession": "Tracer",
	"DebugSession": "Debugger",
}

// jointInterfaces は、キーの interface を、値の interface と同じ実装がまとめて満たすことを表す。
// 状態を共有するので、別々に実装しない（port の BuildRunner の doc）。契約テストは interface ごとに置き、
// 値の interface の偽の実装が、キーの interface の契約テストも通す。
var jointInterfaces = map[string]string{
	"BuildRunner":  "ProcessSupervisor",
	"LogSource":    "ProcessSupervisor",
	"DataResetter": "ProcessSupervisor",
}

// TestEveryExtensionPointHasContractAndFake は、CLAUDE.md の「拡張点ごとに、共通の契約テスト、
// 偽の実装、依存の向きのテストの3つをそろえる」を確かめる。internal/core/port の interface ごとに、
// internal/core/contract の Run<名前> と、internal/adapter/<小文字の名前>/fake の、Run<名前> を呼ぶテストがあること。
// jointInterfaces の interface は、まとめて満たす相手の interface の偽の実装に、Run<名前> を呼ぶテストがあること。
func TestEveryExtensionPointHasContractAndFake(t *testing.T) {
	root := moduleRoot(t)
	ifaces := exportedDecls(t, filepath.Join(root, "internal", "core", "port"), func(s *ast.TypeSpec) bool {
		_, ok := s.Type.(*ast.InterfaceType)
		return ok
	})
	if len(ifaces) == 0 {
		t.Fatal("no interfaces found in internal/core/port")
	}
	runs := exportedFuncs(t, filepath.Join(root, "internal", "core", "contract"))
	for name := range jointInterfaces {
		if !slices.Contains(ifaces, name) {
			t.Errorf("jointInterfaces has %s, but %s is not in internal/core/port", name, name)
		}
	}

	for _, name := range ifaces {
		if parent, ok := sessionInterfaces[name]; ok {
			if !slices.Contains(ifaces, parent) {
				t.Errorf("%s is covered by %s, but %s is not in internal/core/port", name, parent, parent)
			}
			continue
		}
		run := "Run" + name
		if !runs[run] {
			t.Errorf("%s has no contract test: add contract.%s in internal/core/contract", name, run)
		}
		owner := name
		if joint, ok := jointInterfaces[name]; ok {
			if !slices.Contains(ifaces, joint) {
				t.Errorf("%s is implemented together with %s, but %s is not in internal/core/port", name, joint, joint)
			}
			owner = joint
		}
		fakeDir := filepath.Join(root, "internal", "adapter", strings.ToLower(owner), "fake")
		if !testsCall(t, fakeDir, "contract."+run) {
			t.Errorf("%s has no fake passing the contract: add a test calling contract.%s in %s", name, run, fakeDir)
		}
	}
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

func exportedDecls(t *testing.T, dir string, keep func(*ast.TypeSpec) bool) []string {
	t.Helper()
	var names []string
	for _, f := range parseDir(t, dir) {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.TYPE {
				continue
			}
			for _, s := range g.Specs {
				ts := s.(*ast.TypeSpec)
				if ts.Name.IsExported() && keep(ts) {
					names = append(names, ts.Name.Name)
				}
			}
		}
	}
	return names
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
