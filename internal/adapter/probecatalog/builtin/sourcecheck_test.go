//go:build sourcecheck

package builtin_test

// 観測する箇所の関数が参照先のソースに実在し、式が読む変数がその関数の引数（とレシーバ）であることを確かめる。
// 参照先のソースが要るので build tag で分ける。版ごとに、ソースを取り出したディレクトリを渡して動かす。
//
//	KAIDOKU_K8S_SRC=/path/to/kubernetes@v1.36.0 KAIDOKU_ETCD_SRC=/path/to/etcd@v3.6.8 \
//	  go test -count=1 -tags sourcecheck ./internal/adapter/probecatalog/builtin/
//
// etcd の版は、Kubernetes の build/dependencies.yaml の etcd の版（v1.36.0 は 3.6.8、v1.37.0 は 3.7.0）。
// 関数の中の行や式の型（フィールドが実在するか）は確かめない。式の評価は本物の Delve で確かめる。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
)

// modulePaths は、Go のパッケージのパスの前置きから、リポジトリの中のディレクトリへ。
var modulePaths = map[string][][2]string{
	"kubernetes": {
		{"k8s.io/kubernetes/", ""},
		{"k8s.io/apiserver/", "staging/src/k8s.io/apiserver/"},
		{"k8s.io/client-go/", "staging/src/k8s.io/client-go/"},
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
	for _, p := range builtin.Probes() {
		repo := "kubernetes"
		if p.Component == componentbuiltin.Etcd {
			repo = "etcd"
		}
		t.Run(string(p.ID), func(t *testing.T) {
			pkg, recv, fn := splitSymbol(t, p.Function)
			dir := packageDir(t, roots[repo], repo, pkg)
			params, ok := findFunc(t, dir, recv, fn)
			if !ok {
				t.Fatalf("%s is not declared in %s", p.Function, dir)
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
					if !slices.Contains(params, v) {
						t.Errorf("expression %q reads %q, which is not a parameter of %s %v", e, v, p.Function, params)
					}
				}
			}
		})
	}
}

// splitSymbol は、Delve の関数の名前（例: k8s.io/kubernetes/pkg/controller.RealPodControl.createPods、
// k8s.io/client-go/util/workqueue.(*Typed[string]).Add）を、パッケージのパス、レシーバの型の名前、関数の名前に分ける。
func splitSymbol(t *testing.T, symbol string) (pkg, recv, fn string) {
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

// findFunc は、dir のパッケージ（テストを除く）から関数を探し、引数とレシーバの名前を返す。
func findFunc(t *testing.T, dir, recv, fn string) ([]string, bool) {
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
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Name.Name != fn || receiverName(fd) != recv {
				continue
			}
			var params []string
			if fd.Recv != nil {
				params = append(params, fieldNames(fd.Recv)...)
			}
			return append(params, fieldNames(fd.Type.Params)...), true
		}
	}
	return nil, false
}

func receiverName(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return ""
	}
	typ := fd.Recv.List[0].Type
	if s, ok := typ.(*ast.StarExpr); ok {
		typ = s.X
	}
	switch v := typ.(type) {
	case *ast.IndexExpr:
		typ = v.X
	case *ast.IndexListExpr:
		typ = v.X
	}
	if id, ok := typ.(*ast.Ident); ok {
		return id.Name
	}
	return ""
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

// rootIdents は、式が読む変数の名前（セレクタや添字の根元）を返す。組み込みの関数（string、len）と、Delve が
// 読める runtime の変数（runtime.curg）は除く。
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
			if v.Name != "runtime" {
				out = append(out, v.Name)
			}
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
