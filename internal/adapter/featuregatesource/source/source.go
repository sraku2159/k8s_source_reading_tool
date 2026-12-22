// Package source は port.FeatureGateSource を、参照先のソースコードにある feature gate の定義を読んで満たす実装。
//
// feature gate は、Go のソースの map[featuregate.Feature]featuregate.VersionedSpecs（Kubernetes）か
// map[featuregate.Feature]featuregate.FeatureSpec（etcd と、古い Kubernetes）の複合リテラルで定義される。
// これを標準ライブラリの go/parser で読み、Kubernetes の test/compatibility_lifecycle（feature gate の一覧を
// 作る道具）と同じ決まりで取り出す
// （https://github.com/kubernetes/kubernetes/blob/v1.36.0/test/compatibility_lifecycle/cmd/feature_gates.go?plain=1#L393）。
//   - 名前は map のキーの識別子の名前（genericfeatures.X なら X）。
//   - VersionedSpecs は、Version が最も新しい項目を、その参照先での定義とする。
//   - KEP は、キーの識別子を定義した const の doc コメントの "kep: <URL>" の行から取る。
//   - 定義の位置（Definition）は、キーの識別子を定義した const の識別子の位置。const が見つからなければ、表の項目の
//     キーの位置。
//
// どのファイルを読むかは、置き場所の定義（Layout、組み込みは layouts.yaml）で決める。参照先がどの置き場所かは、定義の条件
// （参照先にファイルがあるか）で選ぶ（docs/decisions/0036-dynamic-capabilities.md）。1つの参照先からビルドするコンポーネントは同じ feature gate の定義を共有するので
// （Kubernetes の各コンポーネントは pkg/features を読み込む）、List はコンポーネントによらず、参照先で定義された
// feature gate をすべて返す。
package source

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// FileReader は、参照先のコミットのファイルを読む。port.SourceBrowser が満たす。
type FileReader interface {
	// ReadFile は、ファイルがなければ domain.ErrNotFound を包んだ error を返す。
	ReadFile(ctx context.Context, src domain.ResolvedSource, path string) ([]byte, error)
}

// cacheSize は、読んだ結果を覚えておくコミットの数。
const cacheSize = 8

// Source は port.FeatureGateSource の、参照先のソースコードを読む実装。
type Source struct {
	files FileReader
	// current は、いまの置き場所を返す。返した値は書き換えない。
	current func() []Layout

	mu     sync.Mutex
	reader *reader
}

var _ port.FeatureGateSource = (*Source)(nil)

// reader は、1つの置き場所の集まりでの読み方と、読んだ結果。置き場所が変わったら作り直す。
type reader struct {
	files      FileReader
	layouts    []Layout
	candidates []domain.Candidate[Layout]

	mu    sync.Mutex
	cache map[string]*gateSet // コミットのハッシュごと。同じハッシュのファイルの中身は同じ
	order []string
}

func newReader(files FileReader, layouts []Layout) (*reader, error) {
	cands, err := candidates(layouts)
	if err != nil {
		return nil, fmt.Errorf("feature gate source: %w", err)
	}
	return &reader{files: files, layouts: layouts, candidates: cands, cache: map[string]*gateSet{}}, nil
}

type gateSet struct {
	list   []domain.FeatureGate
	byName map[string]domain.FeatureGate
}

// New は、files で参照先のファイルを読む Source を返す。layouts を省くと組み込みの置き場所（Layouts）を使う。
func New(files FileReader, layouts ...Layout) (*Source, error) {
	if len(layouts) == 0 {
		layouts = Layouts()
	}
	fixed := slices.Clone(layouts)
	return NewFrom(files, func() []Layout { return fixed })
}

// NewFrom は、呼ばれるたびに current の返す置き場所で読む Source を返す。外の定義を重ねた、いまの置き場所
// （definitions.Kind.Current）を渡すのに使う。
func NewFrom(files FileReader, current func() []Layout) (*Source, error) {
	if files == nil || current == nil {
		return nil, fmt.Errorf("feature gate source: no file reader or layouts: %w", domain.ErrInvalidArgument)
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

// List は port.FeatureGateSource を満たす。並びはファイルの順、ファイルの中では定義の順。
func (s *Source) List(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.FeatureGate, error) {
	if component == "" {
		return nil, fmt.Errorf("feature gate source: component is empty: %w", domain.ErrInvalidArgument)
	}
	set, err := s.load(ctx, src)
	if err != nil {
		return nil, err
	}
	out := make([]domain.FeatureGate, len(set.list))
	for i, g := range set.list {
		out[i] = cloneGate(g)
	}
	return out, nil
}

// Get は port.FeatureGateSource を満たす。
func (s *Source) Get(ctx context.Context, name string, src domain.ResolvedSource) (domain.FeatureGate, error) {
	set, err := s.load(ctx, src)
	if err != nil {
		return domain.FeatureGate{}, err
	}
	g, ok := set.byName[name]
	if !ok {
		return domain.FeatureGate{}, fmt.Errorf("feature gate source: %q at %s: %w", name, src.Commit, domain.ErrNotFound)
	}
	return cloneGate(g), nil
}

func cloneGate(g domain.FeatureGate) domain.FeatureGate {
	if g.KEP != nil {
		k := *g.KEP
		g.KEP = &k
	}
	return g
}

func (s *Source) load(ctx context.Context, src domain.ResolvedSource) (*gateSet, error) {
	if src.Commit == "" {
		return nil, fmt.Errorf("feature gate source: source has no commit: %w", domain.ErrInvalidArgument)
	}
	r, err := s.now()
	if err != nil {
		return nil, err
	}
	return r.load(ctx, src)
}

func (r *reader) load(ctx context.Context, src domain.ResolvedSource) (*gateSet, error) {
	r.mu.Lock()
	set, ok := r.cache[src.Commit]
	r.mu.Unlock()
	if ok {
		return set, nil
	}
	set, err := r.read(ctx, src)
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
		r.cache[src.Commit] = set
		r.order = append(r.order, src.Commit)
	}
	return set, nil
}

func (r *reader) read(ctx context.Context, src domain.ResolvedSource) (*gateSet, error) {
	layout, err := r.layout(ctx, src)
	if err != nil {
		return nil, err
	}
	var files []File
	for _, path := range layout.Files {
		body, err := r.files.ReadFile(ctx, src, path)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files = append(files, File{Path: path, Body: body})
	}
	gates, err := Parse(files...)
	if err != nil {
		return nil, fmt.Errorf("feature gate source: %w", err)
	}
	set := &gateSet{list: gates, byName: map[string]domain.FeatureGate{}}
	for _, g := range gates {
		set.byName[g.Name] = g
	}
	return set, nil
}

// layout は、参照先に合う最初の置き場所を返す。書いた順に1つずつ調べ、合うものが見つかれば、うしろの置き場所の条件は調べない。
func (r *reader) layout(ctx context.Context, src domain.ResolvedSource) (Layout, error) {
	for i := range r.candidates {
		facts, err := r.facts(ctx, src, r.candidates[i].When)
		if err != nil {
			return Layout{}, err
		}
		if c := domain.SelectCandidate(r.candidates[i:i+1], facts).Chosen; c != nil {
			return c.Value, nil
		}
	}
	return Layout{}, fmt.Errorf("feature gate source: no feature gate definitions found at %s: %w", src.Commit, domain.ErrNotFound)
}

// facts は、conds のファイルが参照先にあるかを調べる。
func (r *reader) facts(ctx context.Context, src domain.ResolvedSource, conds []domain.Condition) (domain.Facts, error) {
	var facts domain.Facts
	for _, c := range conds {
		_, path := c.Fact.Split()
		_, err := r.files.ReadFile(ctx, src, path)
		switch {
		case err == nil:
			facts.Set(c.Fact, "")
		case errors.Is(err, domain.ErrNotFound):
			facts.SetAbsent(c.Fact)
		default:
			return domain.Facts{}, err
		}
	}
	return facts, nil
}

// File は、読む Go のソースのファイル。
type File struct {
	Path string
	Body []byte
}

// Parse は、Go のソースのファイルから feature gate の定義を取り出す。並びはファイルの順、ファイルの中では定義の順。
// 同じ名前が2回出たら、前のものを使う（pkg/features が genericfeatures.X を載せ直したものなど）。名前は、キーの
// 識別子を定義した const の文字列で、識別子の名前と違うことがある（RuntimeClassInImageCriApi の識別子は
// RuntimeClassInImageCriAPI）。キーが別のパッケージの識別子なら、渡したほかのファイルの const から引く。
// 引けなければ識別子の名前を使う。定義の位置のファイルは File.Path。
func Parse(files ...File) ([]domain.FeatureGate, error) {
	fset := token.NewFileSet()
	parsed := make([]*ast.File, len(files))
	perFile := make([]decls, len(files))
	global := decls{names: map[string]string{}, keps: map[string]domain.KEP{}, defs: map[string]domain.Position{}}
	for i, f := range files {
		file, err := parser.ParseFile(fset, f.Path, f.Body, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		parsed[i], perFile[i] = file, fileDecls(fset, file)
		for k, v := range perFile[i].names {
			if _, ok := global.names[k]; !ok {
				global.names[k] = v
			}
		}
		for k, v := range perFile[i].keps {
			if _, ok := global.keps[k]; !ok {
				global.keps[k] = v
			}
		}
		for k, v := range perFile[i].defs {
			if _, ok := global.defs[k]; !ok {
				global.defs[k] = v
			}
		}
	}
	var out []domain.FeatureGate
	seen := map[string]bool{}
	for i, file := range parsed {
		gates, err := parseFile(fset, file, perFile[i], global)
		if err != nil {
			return nil, err
		}
		for _, g := range gates {
			if !seen[g.Name] {
				seen[g.Name] = true
				out = append(out, g)
			}
		}
	}
	return out, nil
}

func parseFile(fset *token.FileSet, file *ast.File, local, global decls) ([]domain.FeatureGate, error) {
	var out []domain.FeatureGate
	var perr error
	ast.Inspect(file, func(n ast.Node) bool {
		if perr != nil {
			return false
		}
		lit, versioned, ok := specMap(n)
		if !ok {
			return true
		}
		gates, err := parseSpecMap(fset, lit, versioned, local, global)
		out = append(out, gates...)
		perr = err
		return false // 表の中は見ない
	})
	return out, perr
}

// specMap は、n が feature gate の定義の表（map[...]FeatureSpec か map[...]VersionedSpecs の値）なら、その表と、
// 版ごとの定義（VersionedSpecs）かを返す。
func specMap(n ast.Node) (lit *ast.CompositeLit, versioned, ok bool) {
	lit, ok = n.(*ast.CompositeLit)
	if !ok {
		return nil, false, false
	}
	mt, ok := lit.Type.(*ast.MapType)
	if !ok {
		return nil, false, false
	}
	switch identName(mt.Value) {
	case "VersionedSpecs":
		return lit, true, true
	case "FeatureSpec":
		return lit, false, true
	default:
		return nil, false, false
	}
}

// parseSpecMap は、定義の表 lit の項目を FeatureGate にする。名前と KEP は、キーがこのファイルの識別子なら local、
// pkg.Name なら global の宣言から引く。エラーになったら、そこまでに作ったものとエラーを返す。
func parseSpecMap(fset *token.FileSet, lit *ast.CompositeLit, versioned bool, local, global decls) ([]domain.FeatureGate, error) {
	var out []domain.FeatureGate
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		ident := identName(kv.Key)
		g, skip, err := parseGate(kv.Value, versioned, local.bools)
		if err != nil {
			return out, fmt.Errorf("feature gate %s at %s: %w", ident, fset.Position(kv.Pos()), err)
		}
		if skip || ident == "" {
			continue
		}
		d := global
		if _, isLocal := kv.Key.(*ast.Ident); isLocal {
			d = local
		}
		g.Name = ident
		if name, ok := d.names[ident]; ok {
			g.Name = name
		}
		if k, ok := d.keps[ident]; ok {
			g.KEP = &k
		}
		g.Definition = positionOf(fset, kv.Key)
		if p, ok := d.defs[ident]; ok {
			g.Definition = p
		}
		out = append(out, g)
	}
	return out, nil
}

// identName は、識別子の名前を返す。pkg.Name なら Name。
func identName(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		return v.Sel.Name
	}
	return ""
}

var kepURL = regexp.MustCompile(`(?i)\bkep:\s*(?:https?://)?(kep\.k8s\.io/(\d+)|github\.com/kubernetes/enhancements/issues/(\d+))`)

// decls は、1つのファイル（か、すべてのファイル）の、識別子から引く値。
type decls struct {
	names map[string]string          // 文字列の const
	keps  map[string]domain.KEP      // const の doc コメントにある KEP
	bools map[string]bool            // 真偽値の const と var
	defs  map[string]domain.Position // 文字列の const の識別子の位置
}

// positionOf は、n の始まりの位置を返す。ファイルは Parse に渡した File.Path。
func positionOf(fset *token.FileSet, n ast.Node) domain.Position {
	p := fset.Position(n.Pos())
	return domain.Position{File: p.Filename, Line: p.Line, Column: p.Column}
}

func fileDecls(fset *token.FileSet, file *ast.File) decls {
	d := decls{names: map[string]string{}, keps: map[string]domain.KEP{}, bools: map[string]bool{}, defs: map[string]domain.Position{}}
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || (gd.Tok != token.CONST && gd.Tok != token.VAR) {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				switch v := vs.Values[i].(type) {
				case *ast.Ident:
					if v.Name == "true" || v.Name == "false" {
						d.bools[name.Name] = v.Name == "true"
					}
				case *ast.BasicLit:
					if s, err := strconv.Unquote(v.Value); err == nil && v.Kind == token.STRING && gd.Tok == token.CONST {
						d.names[name.Name] = s
						d.defs[name.Name] = positionOf(fset, name)
					}
				}
			}
			if gd.Tok != token.CONST || vs.Doc == nil || len(vs.Names) != 1 {
				continue
			}
			if m := kepURL.FindStringSubmatch(vs.Doc.Text()); m != nil {
				if n, err := strconv.Atoi(m[2] + m[3]); err == nil && n > 0 {
					d.keps[vs.Names[0].Name] = domain.KEP{Number: n, URL: "https://" + m[1]}
				}
			}
		}
	}
	return d
}

type spec struct {
	version       [3]int
	hasVersion    bool
	def, lock     bool
	preRelease    string
	hasPreRelease bool
}

// parseGate は map の値（VersionedSpecs か FeatureSpec）から定義を取り出す。その版でまだ使えない
// （PreAlpha の）ものは skip を true にする。
func parseGate(v ast.Expr, versioned bool, bools map[string]bool) (domain.FeatureGate, bool, error) {
	lit, ok := v.(*ast.CompositeLit)
	if !ok {
		return domain.FeatureGate{}, false, errors.New("value is not a composite literal")
	}
	var cur spec
	if versioned {
		if len(lit.Elts) == 0 {
			return domain.FeatureGate{}, true, nil
		}
		for i, e := range lit.Elts {
			sp, err := parseSpec(e, bools)
			if err != nil {
				return domain.FeatureGate{}, false, err
			}
			if i == 0 || !sp.hasVersion || compareVersion(sp.version, cur.version) >= 0 {
				cur = sp
			}
		}
	} else {
		sp, err := parseSpec(lit, bools)
		if err != nil {
			return domain.FeatureGate{}, false, err
		}
		cur = sp
	}
	if !cur.hasPreRelease {
		return domain.FeatureGate{}, false, errors.New("no PreRelease")
	}
	var stage domain.FeatureStage
	switch cur.preRelease {
	case "Alpha":
		stage = domain.StageAlpha
	case "Beta":
		stage = domain.StageBeta
	case "GA":
		stage = domain.StageGA
	case "Deprecated":
		stage = domain.StageDeprecated
	case "PreAlpha":
		return domain.FeatureGate{}, true, nil
	default:
		return domain.FeatureGate{}, false, fmt.Errorf("unknown PreRelease %q", cur.preRelease)
	}
	return domain.FeatureGate{Default: cur.def, Stage: stage, LockToDefault: cur.lock}, false, nil
}

func parseSpec(e ast.Expr, bools map[string]bool) (spec, error) {
	lit, ok := e.(*ast.CompositeLit)
	if !ok {
		return spec{}, errors.New("spec is not a composite literal")
	}
	var sp spec
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return spec{}, errors.New("spec has a field without a key")
		}
		var err error
		switch identName(kv.Key) {
		case "Default":
			sp.def, err = parseBool(kv.Value, bools)
		case "LockToDefault":
			sp.lock, err = parseBool(kv.Value, bools)
		case "PreRelease":
			sp.preRelease, sp.hasPreRelease = identName(kv.Value), true
		case "Version":
			sp.version, err = parseVersion(kv.Value)
			sp.hasVersion = err == nil
		}
		if err != nil {
			return spec{}, err
		}
	}
	return sp, nil
}

func parseBool(e ast.Expr, bools map[string]bool) (bool, error) {
	if id, ok := e.(*ast.Ident); ok {
		switch id.Name {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
		if b, ok := bools[id.Name]; ok {
			return b, nil
		}
	}
	return false, fmt.Errorf("cannot read a boolean from %T", e)
}

// parseVersion は version.MustParse("1.29") と version.MajorMinor(1, 29) を読む。
func parseVersion(e ast.Expr) ([3]int, error) {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return [3]int{}, errors.New("Version is not a function call")
	}
	var parts []string
	switch identName(call.Fun) {
	case "MustParse", "MustParseGeneric", "MustParseSemantic":
		if len(call.Args) != 1 {
			return [3]int{}, errors.New("Version has a wrong number of arguments")
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return [3]int{}, errors.New("Version is not a string literal")
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			return [3]int{}, err
		}
		parts = strings.Split(strings.TrimPrefix(s, "v"), ".")
	case "MajorMinor":
		for _, a := range call.Args {
			lit, ok := a.(*ast.BasicLit)
			if !ok || lit.Kind != token.INT {
				return [3]int{}, errors.New("Version is not an integer literal")
			}
			parts = append(parts, lit.Value)
		}
	default:
		return [3]int{}, fmt.Errorf("unknown Version function %q", identName(call.Fun))
	}
	var v [3]int
	if len(parts) < 2 || len(parts) > 3 {
		return [3]int{}, fmt.Errorf("Version %q is not major.minor[.patch]", strings.Join(parts, "."))
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return [3]int{}, fmt.Errorf("Version %q: %w", strings.Join(parts, "."), err)
		}
		v[i] = n
	}
	return v, nil
}

func compareVersion(a, b [3]int) int {
	for i := range a {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return 0
}
