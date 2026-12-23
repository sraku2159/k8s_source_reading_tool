// Package source は port.KindDefinitionSource を、参照先のソースコードにある API の型の定義を読んで満たす実装。
//
// Kubernetes の API の型は、グループとバージョンごとのディレクトリ（staging/src/k8s.io/api/apps/v1 など）に置かれる。どの
// ディレクトリがどのグループかは、ディレクトリの名前からは決まらない（internal.apiserver.k8s.io は apiserverinternal、
// apiextensions.k8s.io は別のモジュール）。そこで、各ディレクトリの register.go の const GroupName を読んでグループを
// 決め、ディレクトリの名前をバージョンとする。種類の型は、そのディレクトリの Go のファイルの type <Kind> struct。
// ファイルは標準ライブラリの go/parser で読む。
//
// どのディレクトリを読むかは、置き場所の定義（Layout、組み込みは layouts.yaml）で決める。参照先がどの置き場所かは、定義の条件
// （参照先にファイルがあるか）で選ぶ（docs/decisions/0036-dynamic-capabilities.md）。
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

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcefacts"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Browser は、参照先のコミットのファイルとディレクトリを読む。port.SourceBrowser が満たす。
type Browser interface {
	ReadFile(ctx context.Context, src domain.ResolvedSource, path string) ([]byte, error)
	ListDir(ctx context.Context, src domain.ResolvedSource, dir string) ([]domain.DirEntry, error)
}

// cacheSize は、読んだ結果を覚えておくコミットの数。
const cacheSize = 8

// Source は port.KindDefinitionSource の、参照先のソースコードを読む実装。
type Source struct {
	files Browser
	// current は、いまの置き場所を返す。返した値は書き換えない。
	current func() []Layout

	mu     sync.Mutex
	reader *reader
}

var _ port.KindDefinitionSource = (*Source)(nil)

type groupVersion struct{ group, version string }

// reader は、1つの置き場所の集まりでの読み方と、読んだ結果。置き場所が変わったら作り直す。
type reader struct {
	files      Browser
	layouts    []Layout
	candidates []domain.Candidate[Layout]

	mu    sync.Mutex
	cache map[string]map[groupVersion]string // コミットのハッシュごとの、グループとバージョンからディレクトリ
	order []string
}

func newReader(files Browser, layouts []Layout) (*reader, error) {
	cands, err := candidates(layouts)
	if err != nil {
		return nil, fmt.Errorf("kind definition source: %w", err)
	}
	return &reader{files: files, layouts: layouts, candidates: cands, cache: map[string]map[groupVersion]string{}}, nil
}

// New は、files で参照先を読む Source を返す。layouts を省くと組み込みの置き場所（Layouts）を使う。
func New(files Browser, layouts ...Layout) (*Source, error) {
	if len(layouts) == 0 {
		layouts = Layouts()
	}
	fixed := slices.Clone(layouts)
	return NewFrom(files, func() []Layout { return fixed })
}

// NewFrom は、呼ばれるたびに current の返す置き場所で読む Source を返す。外の定義を重ねた、いまの置き場所
// （definitions.Kind.Current）を渡すのに使う。
func NewFrom(files Browser, current func() []Layout) (*Source, error) {
	if files == nil || current == nil {
		return nil, fmt.Errorf("kind definition source: no browser or layouts: %w", domain.ErrInvalidArgument)
	}
	r, err := newReader(files, current())
	if err != nil {
		return nil, err
	}
	return &Source{files: files, current: current, reader: r}, nil
}

// now は、いまの置き場所で読む reader を返す。
func (s *Source) now() (*reader, error) {
	layouts := s.current()
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.EqualFunc(layouts, s.reader.layouts, Layout.equal) {
		return s.reader, nil
	}
	r, err := newReader(s.files, layouts)
	if err != nil {
		return nil, err
	}
	s.reader = r
	return r, nil
}

// Definition は port.KindDefinitionSource を満たす。
func (s *Source) Definition(ctx context.Context, src domain.ResolvedSource, gvk domain.GroupVersionKind) (domain.Position, error) {
	if gvk.Version == "" || gvk.Kind == "" {
		return domain.Position{}, fmt.Errorf("kind definition source: %+v has no version or kind: %w", gvk, domain.ErrInvalidArgument)
	}
	if src.Commit == "" {
		return domain.Position{}, fmt.Errorf("kind definition source: source has no commit: %w", domain.ErrInvalidArgument)
	}
	r, err := s.now()
	if err != nil {
		return domain.Position{}, err
	}
	index, err := r.load(ctx, src)
	if err != nil {
		return domain.Position{}, err
	}
	dir, ok := index[groupVersion{gvk.Group, gvk.Version}]
	if !ok {
		return domain.Position{}, fmt.Errorf("kind definition source: no Go types for %s at %s: %w", gvk.APIVersion(), src.Commit, domain.ErrNotFound)
	}
	return r.findType(ctx, src, dir, gvk.Kind)
}

// InformerFile は、参照先 src の置き場所で、種類の型を定義したファイル typeFile（例: staging/src/k8s.io/api/apps/v1/types.go）と
// 同じグループとバージョンの informer を取り出す Interface のファイルと、informer のファクトリーのディレクトリを返す。
// informer のない型なら ok が false。usecase.InformerLocator として使う。
func (s *Source) InformerFile(ctx context.Context, src domain.ResolvedSource, typeFile string) (file, factoryDir string, ok bool, err error) {
	r, err := s.now()
	if err != nil {
		return "", "", false, err
	}
	layout, ok, err := r.layout(ctx, src)
	if err != nil || !ok {
		return "", "", false, err
	}
	file, factoryDir, ok = layout.informerFile(typeFile)
	return file, factoryDir, ok, nil
}

func (r *reader) load(ctx context.Context, src domain.ResolvedSource) (map[groupVersion]string, error) {
	r.mu.Lock()
	index, ok := r.cache[src.Commit]
	r.mu.Unlock()
	if ok {
		return index, nil
	}
	index, err := r.read(ctx, src)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.cache[src.Commit]; !ok {
		if len(r.order) >= cacheSize {
			delete(r.cache, r.order[0])
			r.order = r.order[1:]
		}
		r.cache[src.Commit] = index
		r.order = append(r.order, src.Commit)
	}
	return r.cache[src.Commit], nil
}

// read は、参照先に合う置き場所のディレクトリの register.go を読んで、グループとバージョンからディレクトリへの表を作る。前の
// Root にあるものを優先する。どの置き場所にも合わない参照先（etcd など）では空の表を返す。
func (r *reader) read(ctx context.Context, src domain.ResolvedSource) (map[groupVersion]string, error) {
	index := map[groupVersion]string{}
	layout, ok, err := r.layout(ctx, src)
	if err != nil || !ok {
		return index, err
	}
	for _, root := range layout.Roots {
		groups, err := r.groupDirs(ctx, src, root)
		if err != nil {
			return nil, err
		}
		for _, g := range groups {
			versions, err := r.subdirs(ctx, src, g)
			if err != nil {
				return nil, err
			}
			for _, v := range versions {
				dir := path.Join(g, v)
				group, ok, err := r.groupName(ctx, src, dir)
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

// layout は、参照先に合う最初の置き場所を返す。どれにも合わなければ ok が false。
func (r *reader) layout(ctx context.Context, src domain.ResolvedSource) (Layout, bool, error) {
	sel, err := sourcefacts.Select(r.candidates, r.lookup(ctx, src))
	if err != nil {
		return Layout{}, false, fmt.Errorf("kind definition source: %w", err)
	}
	if sel.Chosen == nil {
		return Layout{}, false, nil
	}
	return sel.Chosen.Value, true, nil
}

// lookup は、条件の事実（file:<パス>）を参照先のファイルで調べる関数を返す。
func (r *reader) lookup(ctx context.Context, src domain.ResolvedSource) sourcefacts.Lookup {
	return func(key domain.FactKey) (string, bool, error) {
		_, name := key.Split()
		b, err := r.files.ReadFile(ctx, src, name)
		if errors.Is(err, domain.ErrNotFound) {
			return "", false, nil
		}
		return string(b), err == nil, err
	}
}

// groupDirs は、root のグループのディレクトリを返す。
func (r *reader) groupDirs(ctx context.Context, src domain.ResolvedSource, root Root) ([]string, error) {
	if root.GroupDir != "" {
		return []string{root.GroupDir}, nil
	}
	names, err := r.subdirs(ctx, src, root.GroupsDir)
	if err != nil {
		return nil, err
	}
	dirs := make([]string, len(names))
	for i, n := range names {
		dirs[i] = path.Join(root.GroupsDir, n)
	}
	return dirs, nil
}

// subdirs は dir の中のディレクトリの名前を返す。dir がなければ空。
func (r *reader) subdirs(ctx context.Context, src domain.ResolvedSource, dir string) ([]string, error) {
	entries, err := r.files.ListDir(ctx, src, dir)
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
func (r *reader) groupName(ctx context.Context, src domain.ResolvedSource, dir string) (string, bool, error) {
	body, err := r.files.ReadFile(ctx, src, path.Join(dir, "register.go"))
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
func (r *reader) findType(ctx context.Context, src domain.ResolvedSource, dir, kind string) (domain.Position, error) {
	entries, err := r.files.ListDir(ctx, src, dir)
	if err != nil {
		return domain.Position{}, err
	}
	files := goSources(entries)
	for _, name := range files {
		p := path.Join(dir, name)
		body, err := r.files.ReadFile(ctx, src, p)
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
