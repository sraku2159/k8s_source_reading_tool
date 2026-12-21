// Package source は port.KindDefinitionSource を、参照先のソースコードにある API の型の定義を読んで満たす実装。
//
// Kubernetes の API の型は、グループと版ごとのディレクトリ（staging/src/k8s.io/api/apps/v1 など）に置かれる。どの
// ディレクトリがどのグループかは、ディレクトリの名前からは決まらない（internal.apiserver.k8s.io は apiserverinternal、
// apiextensions.k8s.io は別のモジュール）。そこで、各ディレクトリの register.go の const GroupName を読んでグループを
// 決め、ディレクトリの名前を版とする。種類の型は、そのディレクトリの Go のファイルの type <Kind> struct。
// ファイルは標準ライブラリの go/parser で読む。
package source

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Browser は、参照先のコミットのファイルとディレクトリを読む。port.SourceBrowser が満たす。
type Browser interface {
	ReadFile(ctx context.Context, src domain.ResolvedSource, path string) ([]byte, error)
	ListDir(ctx context.Context, src domain.ResolvedSource, dir string) ([]domain.DirEntry, error)
}

// KubernetesRoots は、kubernetes/kubernetes で API の型のグループのディレクトリを並べたディレクトリ。
// <root>/<グループのディレクトリ>/<版>/register.go を読む。
var KubernetesRoots = []string{
	"staging/src/k8s.io/api",
	"staging/src/k8s.io/apiextensions-apiserver/pkg/apis",
	"staging/src/k8s.io/kube-aggregator/pkg/apis",
}

// cacheSize は、読んだ結果を覚えておくコミットの数。
const cacheSize = 8

// Source は port.KindDefinitionSource の、参照先のソースコードを読む実装。
type Source struct {
	files Browser
	roots []string

	mu    sync.Mutex
	cache map[string]map[groupVersion]string // コミットのハッシュごとの、グループと版からディレクトリ
	order []string
}

var _ port.KindDefinitionSource = (*Source)(nil)

type groupVersion struct{ group, version string }

// New は、files で参照先を読む Source を返す。roots を省くと KubernetesRoots を使う。
func New(files Browser, roots ...string) (*Source, error) {
	if files == nil {
		return nil, fmt.Errorf("kind definition source: no browser: %w", domain.ErrInvalidArgument)
	}
	if len(roots) == 0 {
		roots = KubernetesRoots
	}
	return &Source{files: files, roots: slices.Clone(roots), cache: map[string]map[groupVersion]string{}}, nil
}

// Definition は port.KindDefinitionSource を満たす。
func (s *Source) Definition(ctx context.Context, src domain.ResolvedSource, gvk domain.GroupVersionKind) (domain.Position, error) {
	if gvk.Version == "" || gvk.Kind == "" {
		return domain.Position{}, fmt.Errorf("kind definition source: %+v has no version or kind: %w", gvk, domain.ErrInvalidArgument)
	}
	index, err := s.load(ctx, src)
	if err != nil {
		return domain.Position{}, err
	}
	dir, ok := index[groupVersion{gvk.Group, gvk.Version}]
	if !ok {
		return domain.Position{}, fmt.Errorf("kind definition source: no Go types for %s at %s: %w", gvk.APIVersion(), src.Commit, domain.ErrNotFound)
	}
	return s.findType(ctx, src, dir, gvk.Kind)
}

func (s *Source) load(ctx context.Context, src domain.ResolvedSource) (map[groupVersion]string, error) {
	if src.Commit == "" {
		return nil, fmt.Errorf("kind definition source: source has no commit: %w", domain.ErrInvalidArgument)
	}
	s.mu.Lock()
	index, ok := s.cache[src.Commit]
	s.mu.Unlock()
	if ok {
		return index, nil
	}
	index, err := s.read(ctx, src)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.cache[src.Commit]; !ok {
		if len(s.order) >= cacheSize {
			delete(s.cache, s.order[0])
			s.order = s.order[1:]
		}
		s.cache[src.Commit] = index
		s.order = append(s.order, src.Commit)
	}
	return s.cache[src.Commit], nil
}

// read は、roots の下の <グループのディレクトリ>/<版>/register.go を読んで、グループと版からディレクトリへの表を作る。
// 参照先にない root は飛ばす。前の root にあるものを優先する。
func (s *Source) read(ctx context.Context, src domain.ResolvedSource) (map[groupVersion]string, error) {
	index := map[groupVersion]string{}
	for _, root := range s.roots {
		groups, err := s.subdirs(ctx, src, root)
		if err != nil {
			return nil, err
		}
		for _, g := range groups {
			versions, err := s.subdirs(ctx, src, path.Join(root, g))
			if err != nil {
				return nil, err
			}
			for _, v := range versions {
				dir := path.Join(root, g, v)
				group, ok, err := s.groupName(ctx, src, dir)
				if err != nil {
					return nil, err
				}
				key := groupVersion{group, v}
				if _, dup := index[key]; ok && !dup {
					index[key] = dir
				}
			}
		}
	}
	return index, nil
}

// subdirs は dir の中のディレクトリの名前を返す。dir がなければ空。
func (s *Source) subdirs(ctx context.Context, src domain.ResolvedSource, dir string) ([]string, error) {
	entries, err := s.files.ListDir(ctx, src, dir)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Dir {
			out = append(out, e.Name)
		}
	}
	return out, nil
}

// groupName は dir/register.go の const GroupName の値を返す。ファイルか const がなければ ok は false。
func (s *Source) groupName(ctx context.Context, src domain.ResolvedSource, dir string) (string, bool, error) {
	body, err := s.files.ReadFile(ctx, src, path.Join(dir, "register.go"))
	if errors.Is(err, domain.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	file, err := parser.ParseFile(token.NewFileSet(), "register.go", body, parser.SkipObjectResolution)
	if err != nil {
		return "", false, nil // 読めないファイルは、型のディレクトリと見なさない
	}
	name, ok := stringConst(file, "GroupName")
	return name, ok, nil
}

// stringConst は、ファイルの const name の文字列の値を返す。
func stringConst(file *ast.File, name string) (string, bool) {
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, n := range vs.Names {
				if n.Name != name || i >= len(vs.Values) {
					continue
				}
				if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if v, err := strconv.Unquote(lit.Value); err == nil {
						return v, true
					}
				}
			}
		}
	}
	return "", false
}

// findType は、dir の Go のファイル（テストと生成したコードを除く）から type kind struct を探す。types.go を先に読む。
func (s *Source) findType(ctx context.Context, src domain.ResolvedSource, dir, kind string) (domain.Position, error) {
	entries, err := s.files.ListDir(ctx, src, dir)
	if err != nil {
		return domain.Position{}, err
	}
	files := goSources(entries)
	for _, name := range files {
		p := path.Join(dir, name)
		body, err := s.files.ReadFile(ctx, src, p)
		if err != nil {
			return domain.Position{}, err
		}
		if pos, ok := structPosition(p, body, kind); ok {
			return pos, nil
		}
	}
	return domain.Position{}, fmt.Errorf("kind definition source: no type %s in %s at %s: %w", kind, dir, src.Commit, domain.ErrNotFound)
}

// goSources は、読む Go のファイルの名前を、types.go を先にして返す。
func goSources(entries []domain.DirEntry) []string {
	var out []string
	for _, e := range entries {
		if e.Dir || !strings.HasSuffix(e.Name, ".go") || strings.HasSuffix(e.Name, "_test.go") || strings.HasPrefix(e.Name, "zz_generated") || strings.HasPrefix(e.Name, "generated.") {
			continue
		}
		out = append(out, e.Name)
	}
	slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(readOrder(a), readOrder(b)) })
	return out
}

// readOrder は、ファイルを読む順。types.go を先にする。
func readOrder(name string) int {
	if name == "types.go" {
		return 0
	}
	return 1
}

// structPosition は、ファイル body（リポジトリの中のパス p）で type kind struct の識別子の位置を返す。
func structPosition(p string, body []byte, kind string) (domain.Position, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, p, body, parser.SkipObjectResolution)
	if err != nil {
		return domain.Position{}, false
	}
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || ts.Name.Name != kind {
				continue
			}
			if _, isStruct := ts.Type.(*ast.StructType); !isStruct {
				continue
			}
			pos := fset.Position(ts.Name.Pos())
			return domain.Position{File: p, Line: pos.Line, Column: pos.Column}, true
		}
	}
	return domain.Position{}, false
}
