package usecase

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ReferenceFinder は、component の参照先で、位置 pos（版を重ねてビルドしていれば版の中身の行）にある識別子を参照して
// いる箇所を返す。*SourceView が満たす。
type ReferenceFinder interface {
	References(ctx context.Context, component domain.ComponentName, pos domain.Position) ([]SourceLink, error)
}

var _ ReferenceFinder = (*SourceView)(nil)

// NameReferences は、説明パネルの「関連」のタブのために、名前を使っている箇所をソースの参照検索（gopls の
// References）で返す（docs/decisions/0023-goal-driven-reading.md の「3. 説明パネル」、B の案1）。
//
//   - kind: その kind の informer を取り出すメソッド（client-go の informers の Interface の `Pods()` など）を呼んで
//     いる箇所。コントローラが watch する入口になる。dynamic informer など、ほかの書き方で watch する箇所は出ない。
//   - feature gate: 名前の const を参照している箇所（Enabled(features.X) で調べている箇所など）。
//   - 起動オプション: 値を入れる変数（`fs.IntVar(&o.X, "name", ...)` の o.X）を参照している箇所。
//
// どれも、そのコンポーネントを最後にビルドした参照先で探す。テストのファイルと、偽の実装やテストの補助のパッケージ、
// 探し始めた定義のファイル自身は除く。位置は、書き換えた版を重ねてビルドしていれば版の中身の行にする。
type NameReferences struct {
	sources SourceLister
	browser port.SourceBrowser
	kinds   port.KindDefinitionSource
	flags   port.FlagDefinitionSource
	gates   port.FeatureGateSource
	refs    ReferenceFinder
	edits   port.SourceEdits
}

// NameReferencesOption は、NewNameReferences に渡す任意の設定。
type NameReferencesOption func(*NameReferences)

// WithNameReferencesEdits は、書き換えた版の置き場を渡す（SourceView の WithEdits と同じ置き場を渡す）。
func WithNameReferencesEdits(edits port.SourceEdits) NameReferencesOption {
	return func(r *NameReferences) { r.edits = edits }
}

// NameReference は、名前を使っている1つの箇所。Function は、その箇所を囲む関数（メソッドなら `(*T).M`）。
// 関数の外（パッケージの変数の初期化など）なら空。
type NameReference struct {
	Link     SourceLink
	Function string
}

// References は、名前を使っている箇所と、その位置を開くコンポーネント。Searched が false なら、探し始める位置
// （informer を取り出すメソッド、値を入れる変数、const の定義）が見つからず、探していない。
type References struct {
	Component domain.ComponentName
	Searched  bool
	// Items は、ファイルのパスと行の順に並べた箇所。見つからなければ空。
	Items []NameReference
}

// NewNameReferences は NameReferences を返す。入力に欠けがあれば error を返す。
func NewNameReferences(sources SourceLister, browser port.SourceBrowser, kinds port.KindDefinitionSource, flags port.FlagDefinitionSource, gates port.FeatureGateSource, refs ReferenceFinder, opts ...NameReferencesOption) (*NameReferences, error) {
	if sources == nil || browser == nil || kinds == nil || flags == nil || gates == nil || refs == nil {
		return nil, errors.New("name references: sources, browser, kinds, flags, gates and refs are required")
	}
	r := &NameReferences{sources: sources, browser: browser, kinds: kinds, flags: flags, gates: gates, refs: refs}
	for _, opt := range opts {
		opt(r)
	}
	return r, nil
}

// Kind は、種類 gvk の informer を取り出すメソッドを呼んでいる箇所を、KindComponent の参照先で返す。Go の型がない
// 種類（CRD）や、client-go に informer がない種類は Searched を false にする。KindComponent をまだビルドしていなければ
// domain.ErrNotFound を返す。
func (r *NameReferences) Kind(ctx context.Context, gvk domain.GroupVersionKind) (References, error) {
	s, err := r.start(ctx, KindComponent)
	if err != nil {
		return References{}, err
	}
	def, err := r.kinds.Definition(ctx, s.build.Resolved, gvk)
	if errors.Is(err, domain.ErrNotFound) {
		return References{Component: KindComponent}, nil
	}
	if err != nil {
		return References{}, fmt.Errorf("name references: kind %s %s: %w", gvk.APIVersion(), gvk.Kind, err)
	}
	file := InformerInterfaceFile(def.File)
	if file == "" {
		return References{Component: KindComponent}, nil
	}
	content, err := r.content(ctx, s, file)
	if errors.Is(err, domain.ErrNotFound) {
		return References{Component: KindComponent}, nil
	}
	if err != nil {
		return References{}, fmt.Errorf("name references: kind %s: %w", gvk.Kind, err)
	}
	line, col, ok := InformerAccessor(content, gvk.Kind)
	if !ok {
		return References{Component: KindComponent}, nil
	}
	// client-go の informers の中（実装、ほかの版、ForResource など）は、コントローラが取り出す箇所ではないので除く。
	return r.search(ctx, s, domain.Position{File: file, Line: line, Column: col}, InformersDir(def.File))
}

// FeatureGate は、component の feature gate name の名前の const を参照している箇所を、component の参照先で返す。
// 定義の位置が分からなければ Searched を false にする。component をまだビルドしていなければ domain.ErrNotFound、
// name が参照先にない feature gate でも domain.ErrNotFound を返す。
func (r *NameReferences) FeatureGate(ctx context.Context, component domain.ComponentName, name string) (References, error) {
	if name == "" {
		return References{}, fmt.Errorf("name references: feature gate name is empty: %w", domain.ErrInvalidArgument)
	}
	s, err := r.start(ctx, component)
	if err != nil {
		return References{}, err
	}
	g, err := r.gates.Get(ctx, name, s.build.Resolved)
	if err != nil {
		return References{}, fmt.Errorf("name references: feature gate %s: %w", name, err)
	}
	if g.Definition == (domain.Position{}) {
		return References{Component: component}, nil
	}
	pos, ok, err := s.lines.forwardPosition(ctx, g.Definition)
	if err != nil {
		return References{}, fmt.Errorf("name references: feature gate %s: %w", name, err)
	}
	if !ok {
		return References{Component: component}, nil
	}
	// 定義のパッケージの中（feature gate の一覧への登録など）は、使う箇所ではないので除く。
	return r.search(ctx, s, pos, path.Dir(pos.File)+"/")
}

// Flag は、component の起動オプション name（先頭の -- を付けない）の値を入れる変数を参照している箇所を、
// component の参照先で返す。定義の候補のうち、値を入れる変数を読み取れた最初の候補で探す。どの候補からも変数を
// 読み取れなければ（`fs.String("name", ...)` のように変数を渡さない書き方など）Searched を false にする。
// component をまだビルドしていなければ domain.ErrNotFound、name が空なら domain.ErrInvalidArgument を返す。
func (r *NameReferences) Flag(ctx context.Context, component domain.ComponentName, name string) (References, error) {
	if name == "" {
		return References{}, fmt.Errorf("name references: flag name is empty: %w", domain.ErrInvalidArgument)
	}
	s, err := r.start(ctx, component)
	if err != nil {
		return References{}, err
	}
	defs, err := r.flags.Definitions(ctx, component, s.build.Resolved, name)
	if err != nil {
		return References{}, fmt.Errorf("name references: flag %s of %s: %w", name, component, err)
	}
	for _, d := range defs {
		pos, ok, err := s.lines.forwardPosition(ctx, d)
		if err != nil {
			return References{}, fmt.Errorf("name references: flag %s: %w", name, err)
		}
		if !ok {
			continue
		}
		content, err := r.content(ctx, s, pos.File)
		if err != nil {
			return References{}, fmt.Errorf("name references: flag %s: %w", name, err)
		}
		line, col, ok := FlagVariable(content, pos.Line, name)
		if !ok {
			continue
		}
		return r.search(ctx, s, domain.Position{File: pos.File, Line: line, Column: col}, "")
	}
	return References{Component: component}, nil
}

// searchState は、1回の問い合わせのあいだの、コンポーネントと最後のビルドと、版の行の対応。
type searchState struct {
	component domain.ComponentName
	build     domain.BuildSource
	ver       domain.EditVersion
	lines     *editedLineMaps
}

func (r *NameReferences) start(ctx context.Context, component domain.ComponentName) (searchState, error) {
	build, err := lastBuild(r.sources, component)
	if err != nil {
		return searchState{}, fmt.Errorf("name references: %w", err)
	}
	ver, err := editVersionOf(ctx, r.edits, build)
	if err != nil {
		return searchState{}, fmt.Errorf("name references: %s: %w", component, err)
	}
	return searchState{
		component: component,
		build:     build,
		ver:       ver,
		lines:     &editedLineMaps{browser: r.browser, src: build.Resolved, ver: ver},
	}, nil
}

// content は、版を重ねた中身のファイル p を返す（版で書き換えていなければ参照先のコミットの中身）。
func (r *NameReferences) content(ctx context.Context, s searchState, p string) ([]byte, error) {
	if f, ok := s.ver.File(p); ok {
		return f.Content, nil
	}
	return r.browser.ReadFile(ctx, s.build.Resolved, p)
}

// search は、pos（版の中身の位置）を参照している箇所を探し、除く箇所を除いて、囲む関数を付けて返す。pos の行
// そのものは除く。excludePrefix が空でなければ、パスがそれで始まるファイルも除く。
func (r *NameReferences) search(ctx context.Context, s searchState, pos domain.Position, excludePrefix string) (References, error) {
	links, err := r.refs.References(ctx, s.component, pos)
	if err != nil {
		return References{}, fmt.Errorf("name references: %w", err)
	}
	kept := slices.DeleteFunc(slices.Clone(links), func(l SourceLink) bool {
		return (l.Position.File == pos.File && l.Position.Line == pos.Line) || IgnoredReferenceFile(l.Position.File) ||
			(excludePrefix != "" && strings.HasPrefix(l.Position.File, excludePrefix))
	})
	slices.SortFunc(kept, func(a, b SourceLink) int {
		if c := strings.Compare(a.Position.File, b.Position.File); c != 0 {
			return c
		}
		return a.Position.Line - b.Position.Line
	})
	kept = slices.CompactFunc(kept, func(a, b SourceLink) bool {
		return a.Position.File == b.Position.File && a.Position.Line == b.Position.Line
	})
	items := make([]NameReference, len(kept))
	funcs := map[string][]funcRange{}
	for i, l := range kept {
		ranges, ok := funcs[l.Position.File]
		if !ok {
			content, err := r.content(ctx, s, l.Position.File)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return References{}, fmt.Errorf("name references: %s: %w", l.Position.File, err)
			}
			ranges = funcRanges(content)
			funcs[l.Position.File] = ranges
		}
		items[i] = NameReference{Link: l, Function: enclosingFunc(ranges, l.Position.Line)}
	}
	return References{Component: s.component, Searched: true, Items: items}, nil
}

// InformerInterfaceFile は、k8s.io/api の型を定義したファイル typeFile（例:
// staging/src/k8s.io/api/apps/v1/types.go）から、同じ group と version の client-go の informer の Interface の
// ファイル（staging/src/k8s.io/client-go/informers/apps/v1/interface.go）を返す。k8s.io/api の型でなければ空を返す。
func InformerInterfaceFile(typeFile string) string {
	const api = "k8s.io/api/"
	i := strings.LastIndex(typeFile, api)
	if i < 0 {
		return ""
	}
	groupVersion := path.Dir(typeFile[i+len(api):])
	if strings.Count(groupVersion, "/") != 1 {
		return ""
	}
	return InformersDir(typeFile) + groupVersion + "/interface.go"
}

// InformersDir は、typeFile と同じリポジトリの client-go の informers のディレクトリ（末尾に / を付ける）を返す。
// k8s.io/api の型でなければ空を返す。
func InformersDir(typeFile string) string {
	i := strings.LastIndex(typeFile, "k8s.io/api/")
	if i < 0 {
		return ""
	}
	return typeFile[:i] + "k8s.io/client-go/informers/"
}

// InformerAccessor は、client-go の informer の Interface のファイルの中身 content から、種類 kind の informer を
// 取り出すメソッド（`Pods() PodInformer` の Pods）の行と列（1から、バイトで数える）を返す。なければ ok が false。
func InformerAccessor(content []byte, kind string) (line, col int, ok bool) {
	re := regexp.MustCompile(`^\s*([A-Z][A-Za-z0-9_]*)\(\)\s+` + regexp.QuoteMeta(kind) + `Informer\s*$`)
	for i, text := range strings.Split(string(content), "\n") {
		if m := re.FindStringSubmatchIndex(text); m != nil {
			return i + 1, m[2] + 1, true
		}
	}
	return 0, 0, false
}

// flagVariableArg は、起動オプションの登録に渡す値の変数（`&o.Generic.ClientConnection.QPS` など）。
var flagVariableArg = regexp.MustCompile(`&\s*([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*)`)

// FlagVariable は、ファイルの中身 content の line 行目（起動オプション name の文字列 `"name"` がある行）で、
// その起動オプションに値を入れる変数（`fs.IntVar(&o.X, "name", ...)` の X）の識別子の行と列を返す。同じ行の
// 文字列より前の `&` の変数を使う。文字列が行の初めにあり（呼び出しを複数の行に分けた
// `fs.DurationVar(&o.X,\n\t"name", ...)`）、上の行が `,` で終わるなら、上の行の最後の `&` の変数を使う。
// 見つからなければ ok が false。
func FlagVariable(content []byte, line int, name string) (int, int, bool) {
	lines := strings.Split(string(content), "\n")
	if line < 1 || line > len(lines) {
		return 0, 0, false
	}
	text := lines[line-1]
	literal := strings.Index(text, strconv.Quote(name))
	if literal < 0 {
		return 0, 0, false
	}
	if col, ok := lastVariable(text[:literal]); ok {
		return line, col, true
	}
	if strings.TrimSpace(text[:literal]) != "" || line < 2 {
		return 0, 0, false
	}
	prev := strings.TrimRight(lines[line-2], " \t")
	if !strings.HasSuffix(prev, ",") {
		return 0, 0, false
	}
	if col, ok := lastVariable(prev); ok {
		return line - 1, col, true
	}
	return 0, 0, false
}

// lastVariable は、text の最後の `&` の変数の、最後の識別子の列（1から）を返す。
func lastVariable(text string) (int, bool) {
	ms := flagVariableArg.FindAllStringSubmatchIndex(text, -1)
	if len(ms) == 0 {
		return 0, false
	}
	m := ms[len(ms)-1]
	sel := text[m[2]:m[3]]
	return m[2] + strings.LastIndex(sel, ".") + 2, true
}

// IgnoredReferenceFile は、「関連」に出さないファイル（テストのファイル、偽の実装とテストの補助のパッケージ、
// リポジトリの test/ の下）かどうかを返す。
func IgnoredReferenceFile(p string) bool {
	if strings.HasSuffix(p, "_test.go") || strings.HasPrefix(p, "test/") {
		return true
	}
	for _, dir := range strings.Split(path.Dir(p), "/") {
		if dir == "fake" || dir == "testing" || dir == "testutil" {
			return true
		}
	}
	return false
}

// funcRange は、ファイルの中の1つの関数の宣言の行の範囲と名前。
type funcRange struct {
	from, to int
	name     string
}

// funcRanges は、Go のファイルの中身 content の関数の宣言の範囲を返す。読めなければ空を返す（囲む関数を出さない
// だけで、箇所は出す）。
func funcRanges(content []byte) []funcRange {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", content, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	var out []funcRange
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		out = append(out, funcRange{from: fset.Position(fd.Pos()).Line, to: fset.Position(fd.End()).Line, name: funcName(fd)})
	}
	return out
}

// funcName は、関数の名前。メソッドなら受け手の型を付ける（`(*DeploymentController).syncDeployment`）。
func funcName(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	return "(" + recvType(fd.Recv.List[0].Type) + ")." + fd.Name.Name
}

func recvType(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return "*" + recvType(t.X)
	case *ast.IndexExpr:
		return recvType(t.X)
	case *ast.IndexListExpr:
		return recvType(t.X)
	case *ast.Ident:
		return t.Name
	}
	return "?"
}

// enclosingFunc は、line 行目を囲む関数の名前を返す。関数の外なら空。
func enclosingFunc(ranges []funcRange, line int) string {
	for _, r := range ranges {
		if r.from <= line && line <= r.to {
			return r.name
		}
	}
	return ""
}
