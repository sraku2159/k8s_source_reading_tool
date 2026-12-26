package builtin

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// このファイルは、使う人が足した定義を、記録する前に参照先のソースで確かめる（port.ProbeCatalog の Check）。
//
// 組み込みの定義と違い、どの関数でも書けるので、ソースの読み方で分かる範囲だけを確かめる。次のものは、ないと言い切れないので
// 「分からない」（nil）にし、記録するときに追跡の方式がバイナリで確かめるのに任せる。
//   - パッケージの場所が分からない関数（ほかのモジュール、標準ライブラリ）
//   - 関数リテラル（.func1）など、コンパイラが名前を付ける関数
//   - ほかの型を埋め込む構造体のメソッド（埋め込んだ型のメソッドかもしれない）

// Check は port.ProbeCatalog を満たす。コミットのない参照先、書きかけの変更がある参照先、ソースを読めない参照先では、置けないとは
// 言わない。
func (c *Catalog) Check(ctx context.Context, p domain.Probe, src domain.ResolvedSource) (domain.UnplacedProbe, bool, error) {
	if _, bad := c.uncheckable(ctx, src); bad {
		return domain.UnplacedProbe{}, false, nil
	}
	d := definition{probe: p, point: p.Point()}
	err := check(ctx, newSourceReader(c.files, src), d)
	if err == nil {
		return domain.UnplacedProbe{}, false, nil
	}
	if u := unplacedOf(d, err); u.Reason != domain.UnplacedSourceUnreadable {
		return u, true, nil
	}
	return domain.UnplacedProbe{}, false, nil
}

// check は、足した定義 d を r のソースで確かめ、置けないと分かれば、その理由のエラーを返す。
func check(ctx context.Context, r *sourceReader, d definition) error {
	pkg, recv, fn, ok := splitDeclared(d.probe.Function)
	if !ok {
		return nil
	}
	dir, known, err := r.checkDir(ctx, pkg)
	if err != nil {
		return err
	}
	if !known {
		return nil
	}
	if dir == "" {
		return errFuncNotFound
	}
	fd, err := r.declaredIn(ctx, dir, recv, fn)
	if err != nil || fd == nil {
		return err
	}
	visible := visibleAtEntry(fd, d.point == domain.ProbeReturn)
	if d.point == domain.ProbeLine {
		if visible, err = r.visibleAtProbeLine(ctx, d.probe, recv, fn); err != nil || visible == nil {
			return err
		}
	}
	if d.point == domain.ProbeReturn {
		// 戻りで読めるローカル変数は、戻る場所ごとに違い、ソースでは決まらない。宣言があれば、見えるものとして扱う。
		visible = append(visible, declaredLocals(fd)...)
	}
	missing, err := missingVariables(d.exprs(), visible)
	if err != nil || len(missing) == 0 {
		return nil // rootIdents が読めない式は、ここでは確かめない
	}
	return variableError{names: missing}
}

// declaredIn は、ディレクトリ dir のパッケージから関数の宣言を探す。ないと言い切れなければ、どちらも nil を返す。
func (r *sourceReader) declaredIn(ctx context.Context, dir, recv, fn string) (*ast.FuncDecl, error) {
	var fd *ast.FuncDecl
	embedding := false
	found, err := r.eachFileIn(ctx, dir, func(f parsedFile) (ok bool) {
		if recv != "" {
			_, e := f.embeds(recv)
			embedding = embedding || e
		}
		fd, ok = f.funcIn(recv, fn)
		return ok
	})
	if err != nil || found {
		return fd, err
	}
	if embedding {
		return nil, nil
	}
	return nil, fmt.Errorf("%s in %s: %w", fn, dir, errFuncNotFound)
}

// visibleAtProbeLine は、行の定義 p の行で見える変数を返す。その行が関数の本体になければ errAnchorNotFound を返す。vendor の下の
// ファイルは、参照先ではシンボリックリンクのことがあり、ないと言い切れないので、なければ nil を返す。
func (r *sourceReader) visibleAtProbeLine(ctx context.Context, p domain.Probe, recv, fn string) ([]string, error) {
	f, err := r.parse(ctx, p.File)
	if errors.Is(err, domain.ErrNotFound) && strings.HasPrefix(p.File, "vendor/") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	fd, ok := f.funcIn(recv, fn)
	if !ok || p.Line < f.fset.Position(fd.Pos()).Line || p.Line > f.fset.Position(fd.End()).Line {
		return nil, errAnchorNotFound
	}
	return append([]string{}, f.visibleAtLine(fd, p.Line)...), nil
}

// declaredLocals は、関数の本体のどこかで宣言しているローカル変数の名前を返す。純粋な関数。
func declaredLocals(fd *ast.FuncDecl) []string {
	var out []string
	add := func(exprs ...ast.Expr) {
		for _, e := range exprs {
			if id, ok := e.(*ast.Ident); ok {
				out = append(out, id.Name)
			}
		}
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.AssignStmt:
			if v.Tok == token.DEFINE {
				add(v.Lhs...)
			}
		case *ast.RangeStmt:
			if v.Tok == token.DEFINE {
				add(v.Key, v.Value)
			}
		case *ast.ValueSpec:
			for _, id := range v.Names {
				add(id)
			}
		}
		return true
	})
	return out
}

// checkDir は、パッケージ pkg の、参照先にあるディレクトリを返す。ディレクトリの場所が分かるのに参照先になければ、空と true を
// 返す。場所が分からなければ false を返す。
func (r *sourceReader) checkDir(ctx context.Context, pkg string) (dir string, known bool, err error) {
	dirs, err := r.packageDirs(ctx, pkg)
	if err != nil || len(dirs) == 0 {
		return "", false, err
	}
	module, staging := stagingModule(pkg)
	if staging {
		dirs = append(dirs[:len(dirs):len(dirs)], "vendor/"+pkg)
	}
	dir, ok, err := r.firstDir(ctx, dirs)
	if err != nil || ok {
		return dir, ok, err
	}
	if staging {
		// staging にモジュールがなければ、k8s.io/klog のような、リポジトリの外のモジュールかもしれない。
		_, ok, err := r.firstDir(ctx, []string{module})
		return "", ok, err
	}
	return "", true, nil
}

// stagingModule は、pkg が k8s.io/kubernetes のほかの k8s.io のパッケージなら、そのモジュールの staging のディレクトリと true を
// 返す。純粋な関数。
func stagingModule(pkg string) (string, bool) {
	rest, ok := strings.CutPrefix(pkg, "k8s.io/")
	if !ok || strings.HasPrefix(rest, "kubernetes/") {
		return "", false
	}
	name, _, _ := strings.Cut(rest, "/")
	return "staging/src/k8s.io/" + name, true
}

// compilerNamed は、コンパイラが関数リテラルや包む関数に付ける名前。
var compilerNamed = regexp.MustCompile(`^(func|gowrap|deferwrap)\d+$`)

// splitDeclared は、足した定義の関数の名前を、パッケージのパス、レシーバの型の名前（なければ空）、関数の名前に分ける。型引数は
// 除き、vendor の下のパッケージの名前の頭（古いバージョンのバイナリの k8s.io/kubernetes/vendor/ など）も除く。ソースに同じ名前の宣言がある形（pkg.F、pkg.T.F、pkg.(*T).F）でなければ ok が false。純粋な関数。
func splitDeclared(symbol string) (pkg, recv, fn string, ok bool) {
	pkg, recv, fn, ok = splitSymbol(stripTypeArgs(symbol))
	if !ok || !token.IsIdentifier(fn) || compilerNamed.MatchString(fn) || (recv != "" && !token.IsIdentifier(recv)) {
		return "", "", "", false
	}
	if i := strings.LastIndex(pkg, "/vendor/"); i >= 0 {
		pkg = pkg[i+len("/vendor/"):]
	}
	return pkg, recv, fn, true
}

// stripTypeArgs は、関数の名前から型引数（[...] の中）を除く。純粋な関数。
func stripTypeArgs(symbol string) string {
	var b strings.Builder
	depth := 0
	for _, r := range symbol {
		switch {
		case r == '[':
			depth++
		case r == ']':
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return b.String()
}
