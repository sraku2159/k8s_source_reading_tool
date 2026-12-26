package usecase

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Function は、component の参照先で path の line 行目を含む関数の名前を、観測する箇所の定義に書く形
// （例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）で返す。無名関数の中の行には、それを
// 囲む関数の名前を返す。関数の外の行と、パッケージの import パスが分からないファイルには domain.ErrNotFound を返す。バージョンで
// 書き換えたファイルでは、バージョンの中身の行を読む。
func (d *LineDetails) Function(ctx context.Context, component domain.ComponentName, file string, line int) (string, error) {
	fail := func(err error) (string, error) {
		return "", fmt.Errorf("line details: function at %s %s:%d: %w", component, file, line, err)
	}
	build, p, err := d.locate(component, file, line)
	if err != nil {
		return "", err
	}
	ver, err := editVersionOf(ctx, d.edits, build)
	if err != nil {
		return fail(err)
	}
	read := func(name string) ([]byte, error) {
		if f, ok := ver.File(name); ok {
			return f.Content, nil
		}
		return d.browser.ReadFile(ctx, build.Resolved, name)
	}
	content, err := read(p)
	if err != nil {
		return fail(err)
	}
	pkg, fn, err := functionAt(content, line)
	if err != nil {
		return fail(err)
	}
	if pkg != "main" {
		if pkg, err = importPathOf(path.Dir(p), read); err != nil {
			return fail(err)
		}
	}
	return pkg + "." + fn, nil
}

// functionAt は、Go のファイル src のパッケージの名前と、line 行目を含む関数の、パッケージの中での名前（(*T).M の形）を返す。
// 関数の外の行なら domain.ErrNotFound を返す。
func functionAt(src []byte, line int) (pkg, name string, err error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return "", "", fmt.Errorf("parse: %w", err)
	}
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if ok && fset.Position(fd.Pos()).Line <= line && line <= fset.Position(fd.End()).Line {
			return f.Name.Name, symbolName(fd), nil
		}
	}
	return "", "", fmt.Errorf("the line is not in a function: %w", domain.ErrNotFound)
}

// symbolName は、関数の宣言 fd の、パッケージの中でのシンボルの名前。型引数のある型と関数には [...] を付ける。
func symbolName(fd *ast.FuncDecl) string {
	name := fd.Name.Name
	if fd.Type.TypeParams != nil {
		name += "[...]"
	}
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return name
	}
	typ, pointer := fd.Recv.List[0].Type, false
	if star, ok := typ.(*ast.StarExpr); ok {
		typ, pointer = star.X, true
	}
	generic := ""
	switch t := typ.(type) {
	case *ast.IndexExpr:
		typ, generic = t.X, "[...]"
	case *ast.IndexListExpr:
		typ, generic = t.X, "[...]"
	}
	recv := generic
	if id, ok := typ.(*ast.Ident); ok {
		recv = id.Name + generic
	}
	if pointer {
		recv = "(*" + recv + ")"
	}
	return recv + "." + name
}

// importPathOf は、リポジトリのディレクトリ dir のパッケージの import パスを返す。vendor の中はその下のパス、ほかは、いちばん近い
// go.mod の module から決める。read はリポジトリのファイルを読み、ないファイルには domain.ErrNotFound を返す。どちらでも
// 決まらなければ（go.mod のない古いソース）domain.ErrNotFound を返す。
func importPathOf(dir string, read func(string) ([]byte, error)) (string, error) {
	if i := strings.LastIndex("/"+dir, "/vendor/"); i >= 0 {
		return ("/" + dir)[i+len("/vendor/"):], nil
	}
	for root := dir; ; root = path.Dir(root) {
		b, err := read(path.Join(root, "go.mod"))
		if err == nil {
			if module := modulePath(b); module != "" {
				return path.Join(module, strings.TrimPrefix(strings.TrimPrefix(dir, root), "/")), nil
			}
		} else if !errors.Is(err, domain.ErrNotFound) {
			return "", err
		}
		if root == "." {
			return "", fmt.Errorf("the import path of %s is unknown: %w", dir, domain.ErrNotFound)
		}
	}
}

// modulePath は、go.mod の中身 b の module の行のパスを返す。なければ空を返す。
func modulePath(b []byte) string {
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
			return strings.Trim(f[1], `"`)
		}
	}
	return ""
}
