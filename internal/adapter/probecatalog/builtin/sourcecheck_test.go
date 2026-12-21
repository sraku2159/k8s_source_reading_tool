//go:build sourcecheck

package builtin

// 観測する箇所の関数が参照先のソースに実在し、式が読む変数がその位置で見えることを確かめる。見える変数は、
// 関数の入口では引数とレシーバ、戻りではそれに名前のある戻り値を足したもの、行ではさらにその行より前で宣言され、
// その行を囲むスコープにあるローカル変数。行の定義は、ProbesFor が参照先のソースから行を探せること（anchor が関数の
// 本体の中のちょうど1つの行を指すこと）と、その行が宣言したファイルの関数の本体の中にあることも確かめる。同じ関数の
// 入口も観測するときは、行が関数の最初の文でないことも確かめる（名前のある戻り値のない関数では、入口と最初の文が
// 同じ番地になりえて、Delve は同じ番地に2つを置けない。#88、PR #108）。
//
// 参照先のソースが要るので build tag で分ける。バージョンごとに、タグを取り出した git のリポジトリを渡して動かす。
// 定義はそのリポジトリの HEAD のコミットで ProbesFor から得る。
//
//	KAIDOKU_K8S_SRC=/path/to/kubernetes@v1.36.0 KAIDOKU_ETCD_SRC=/path/to/etcd@v3.6.8 \
//	  go test -count=1 -tags sourcecheck ./internal/adapter/probecatalog/builtin/
//
// etcd のバージョンは、Kubernetes の build/dependencies.yaml の etcd のバージョン（v1.35.0 は 3.6.6、v1.36.0 は 3.6.8、
// v1.37.0 は 3.7.0）。Kubernetes の側で読むファイルは pkg/controller、pkg/scheduler、pkg/proxy、pkg/registry/core/pod、
// staging/src/k8s.io/client-go/util/workqueue、staging/src/k8s.io/apiserver/pkg/storage/etcd3、
// vendor/go.etcd.io/etcd/client/v3/kubernetes の下だけなので、sparse checkout でよい。式の型（フィールドが実在するか）は
// 確かめない。式の評価は本物の Delve で確かめる。

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// modulePaths は、Go のパッケージのパスの前置きから、リポジトリの中のディレクトリへ。
var modulePaths = map[string][][2]string{
	"kubernetes": {
		{"k8s.io/kubernetes/", ""},
		{"k8s.io/apiserver/", "staging/src/k8s.io/apiserver/"},
		{"k8s.io/client-go/", "staging/src/k8s.io/client-go/"},
		// kube-apiserver が書き込みに使う etcd のクライアント（OptimisticPut）。Kubernetes の vendor の版を読む。
		{"go.etcd.io/etcd/client/v3/", "vendor/go.etcd.io/etcd/client/v3/"},
	},
	"etcd": {
		{"go.etcd.io/etcd/server/v3/", "server/"},
		{"go.etcd.io/etcd/api/v3/", "api/"},
		{"go.etcd.io/etcd/client/v3/", "client/v3/"},
	},
}

func TestProbeFunctionsExistInSource(t *testing.T) {
	roots := map[string]string{"kubernetes": os.Getenv("KAIDOKU_K8S_SRC"), "etcd": os.Getenv("KAIDOKU_ETCD_SRC")}
	for repo, root := range roots {
		if root == "" {
			t.Fatalf("set KAIDOKU_K8S_SRC and KAIDOKU_ETCD_SRC (the %s source is missing)", repo)
		}
	}
	components := []domain.ComponentName{
		componentbuiltin.Etcd, componentbuiltin.KubeAPIServer, componentbuiltin.KubeControllerManager, componentbuiltin.KubeScheduler,
		componentbuiltin.KubeProxy,
	}
	lines := map[string]int{}
	files, err := gitbrowser.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := New(files)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range components {
		repo := "kubernetes"
		if c == componentbuiltin.Etcd {
			repo = "etcd"
		}
		root := roots[repo]
		probes, err := catalog.ProbesFor(context.Background(), c, domain.ResolvedSource{Commit: headCommit(t, root), WorkTree: root})
		if err != nil {
			t.Fatal(err)
		}
		entries := map[string]bool{}
		for _, p := range probes {
			if p.Point() == domain.ProbeEntry {
				entries[p.Function] = true
			}
		}
		for _, p := range probes {
			t.Run(string(p.ID), func(t *testing.T) {
				checkProbe(t, root, repo, p, entries[p.Function])
			})
			if p.Point() == domain.ProbeLine {
				lines[repo]++
			}
		}
	}
	// 行の定義は、すべて参照先のソースで行が見つかる。
	want := map[string]int{}
	for _, l := range builtinDefinitions().lines {
		repo := "kubernetes"
		if l.probe.Component == componentbuiltin.Etcd {
			repo = "etcd"
		}
		want[repo]++
		src := domain.ResolvedSource{Commit: headCommit(t, roots[repo]), WorkTree: roots[repo]}
		if pl := catalog.place(context.Background(), src, []lineProbe{l})[0]; pl.err != nil {
			t.Errorf("%v", pl.err)
		}
	}
	for repo := range roots {
		if lines[repo] != want[repo] {
			t.Errorf("%d of the %d line probes are placed in the %s source", lines[repo], want[repo], repo)
		}
	}
}

func headCommit(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("read the commit of %s: %v", dir, err)
	}
	return strings.TrimSpace(string(out))
}

// checkProbe は1つの定義を確かめる。withEntry は、同じ関数の入口の定義もあるか。
func checkProbe(t *testing.T, root, repo string, p domain.Probe, withEntry bool) {
	t.Helper()
	pkg, recv, fn := splitPackageSymbol(t, p.Function)
	dir := packageDir(t, root, repo, pkg)
	decl, ok := findFunc(t, dir, recv, fn)
	if !ok {
		t.Fatalf("%s is not declared in %s", p.Function, dir)
	}
	visible := decl.params
	switch p.Point() {
	case domain.ProbeReturn:
		visible = append(slices.Clone(visible), decl.results...)
	case domain.ProbeLine:
		if want := filepath.Join(root, filepath.FromSlash(p.File)); decl.file != want {
			t.Fatalf("%s is declared in %s, not in %s", p.Function, decl.file, p.File)
		}
		body := decl.fd.Body
		if l := decl.fset.Position(body.Lbrace).Line; p.Line <= l || p.Line >= decl.fset.Position(body.Rbrace).Line {
			t.Fatalf("line %d is not in the body of %s", p.Line, p.Function)
		}
		if withEntry && len(body.List) > 0 && decl.fset.Position(body.List[0].Pos()).Line == p.Line {
			t.Errorf("line %d is the first statement of %s, whose entry is also observed", p.Line, p.Function)
		}
		visible = append(append(slices.Clone(visible), decl.results...), localsAt(decl.fset, decl.fd, p.Line)...)
	}
	exprs := []string{p.Condition}
	for _, x := range p.Extract {
		exprs = append(exprs, x.Expr)
	}
	for _, e := range exprs {
		if e == "" {
			continue
		}
		for _, v := range rootIdents(t, e) {
			if !slices.Contains(visible, v) {
				t.Errorf("expression %q reads %q, which is not visible at the %s of %s %v", e, v, p.Point(), p.Function, visible)
			}
		}
	}
}

// localsAt は、関数の本体で line より前の行で宣言され、line を囲むスコープにあるローカル変数の名前を返す。
// 短い変数の宣言（:=）、var、range の変数を数える。関数リテラルの引数は数えない。
func localsAt(fset *token.FileSet, fd *ast.FuncDecl, line int) []string {
	var out []string
	var stack []ast.Node
	declare := func(names []*ast.Ident, scope ast.Node) {
		if scope == nil || fset.Position(scope.Pos()).Line > line || fset.Position(scope.End()).Line < line {
			return
		}
		for _, n := range names {
			if n.Name != "_" && fset.Position(n.Pos()).Line < line {
				out = append(out, n.Name)
			}
		}
	}
	enclosing := func() ast.Node {
		for i := len(stack) - 1; i >= 0; i-- {
			switch stack[i].(type) {
			case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause, *ast.IfStmt, *ast.ForStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt:
				return stack[i]
			}
		}
		return nil
	}
	idents := func(exprs ...ast.Expr) []*ast.Ident {
		var ids []*ast.Ident
		for _, e := range exprs {
			if id, ok := e.(*ast.Ident); ok {
				ids = append(ids, id)
			}
		}
		return ids
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		switch v := n.(type) {
		case *ast.AssignStmt:
			if v.Tok == token.DEFINE {
				declare(idents(v.Lhs...), enclosing())
			}
		case *ast.ValueSpec:
			declare(v.Names, enclosing())
		case *ast.RangeStmt:
			if v.Tok == token.DEFINE {
				declare(idents(v.Key, v.Value), v.Body)
			}
		}
		stack = append(stack, n)
		return true
	})
	return out
}

// splitPackageSymbol は、Delve の関数の名前（例: k8s.io/kubernetes/pkg/controller.RealPodControl.createPods、
// k8s.io/client-go/util/workqueue.(*Typed[string]).Add）を、パッケージのパス、レシーバの型の名前、関数の名前に分ける。
func splitPackageSymbol(t *testing.T, symbol string) (pkg, recv, fn string) {
	t.Helper()
	slash := strings.LastIndex(symbol, "/")
	dot := strings.Index(symbol[slash+1:], ".")
	if dot < 0 {
		t.Fatalf("cannot split %q", symbol)
	}
	pkg, rest := symbol[:slash+1+dot], symbol[slash+1+dot+1:]
	i := strings.LastIndex(rest, ".")
	if i < 0 {
		return pkg, "", rest
	}
	recv = strings.TrimSuffix(strings.TrimPrefix(rest[:i], "(*"), ")")
	if j := strings.Index(recv, "["); j >= 0 {
		recv = recv[:j]
	}
	return pkg, recv, rest[i+1:]
}

func packageDir(t *testing.T, root, repo, pkg string) string {
	t.Helper()
	for _, m := range modulePaths[repo] {
		if rel, ok := strings.CutPrefix(pkg+"/", m[0]); ok {
			return filepath.Join(root, filepath.FromSlash(m[1]+rel))
		}
	}
	t.Fatalf("no directory for package %s in %s", pkg, repo)
	return ""
}

// funcDecl は、見つけた関数の宣言。
type funcDecl struct {
	fset    *token.FileSet
	file    string
	fd      *ast.FuncDecl
	params  []string // レシーバと引数の名前
	results []string // 名前のある戻り値の名前
}

// findFunc は、dir のパッケージ（テストを除く）から関数を探す。
func findFunc(t *testing.T, dir, recv, fn string) (funcDecl, bool) {
	t.Helper()
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(dir, name)
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Name.Name != fn || receiverTypeName(fd) != recv {
				continue
			}
			decl := funcDecl{fset: fset, file: path, fd: fd}
			if fd.Recv != nil {
				decl.params = append(decl.params, fieldNames(fd.Recv)...)
			}
			decl.params = append(decl.params, fieldNames(fd.Type.Params)...)
			if fd.Type.Results != nil {
				decl.results = fieldNames(fd.Type.Results)
			}
			return decl, true
		}
	}
	return funcDecl{}, false
}

func fieldNames(fl *ast.FieldList) []string {
	var out []string
	for _, f := range fl.List {
		for _, n := range f.Names {
			out = append(out, n.Name)
		}
	}
	return out
}

// rootIdents は、式が読む変数の名前（セレクタや添字の根元）を返す。組み込みの関数（string、len）、定数（nil、
// true、false）、Delve が読める runtime の変数（runtime.curg）、型アサーションの型は除く。
func rootIdents(t *testing.T, expr string) []string {
	t.Helper()
	e, err := parser.ParseExpr(expr)
	if err != nil {
		t.Fatalf("expression %q: %v", expr, err)
	}
	var out []string
	var walk func(ast.Expr)
	walk = func(e ast.Expr) {
		switch v := e.(type) {
		case *ast.Ident:
			if !slices.Contains([]string{"runtime", "nil", "true", "false"}, v.Name) {
				out = append(out, v.Name)
			}
		case *ast.TypeAssertExpr:
			walk(v.X)
		case *ast.SelectorExpr:
			walk(v.X)
		case *ast.IndexExpr:
			walk(v.X)
			walk(v.Index)
		case *ast.CallExpr:
			if id, ok := v.Fun.(*ast.Ident); !ok || (id.Name != "string" && id.Name != "len") {
				walk(v.Fun)
			}
			for _, a := range v.Args {
				walk(a)
			}
		case *ast.BinaryExpr:
			walk(v.X)
			walk(v.Y)
		case *ast.ParenExpr:
			walk(v.X)
		case *ast.BasicLit:
		default:
			t.Fatalf("expression %q has an unsupported node %T", expr, e)
		}
	}
	walk(e)
	return out
}
