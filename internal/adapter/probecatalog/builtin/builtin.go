// Package builtin は port.ProbeCatalog の本物の実装。フェーズ1のコントロールプレーン（componentcatalog/builtin）で
// 観測する箇所を、実験で選んだ案から定義する。
//
// 定義は Go のコードではなく、api/catalog/v1/probe.proto の ProbeCatalog を YAML で書いたファイル（probes.yaml）で持ち、
// //go:embed で組み込む（docs/decisions/0012-portable-formats.md の移す順番の4、#331）。どの実験のどの案から選んだか、
// 行をどのバージョンで確かめたかは probes.yaml に書く。
//
// 定義は、参照先（domain.ResolvedSource）のコミットのソースを SourceFiles（port.SourceBrowser の ReadFile と ListDir）で
// 読んで確かめ、置けるものだけを返す（#783、#786）。バージョンによっては、関数や処理そのものがない（消えた、名前が
// 変わった、書き直された）ので、近い行や別の関数に付けず、置けなかった定義と理由を UnplacedFor で返す。
//   - 関数の入口と戻り: 関数の宣言がパッケージにあり、式が読む変数が見えること。コンパイラが作る関数（probes.yaml の
//     generated）は、requires の型だけを確かめる。
//   - 関数の中の行: 行番号ではなく、関数の本体の中のコードの並び（probes.yaml の anchor）で持ち、ちょうど1つの行が
//     見つかり、式が読む変数がその行で見えるときだけ、その行で返す。
//
// 同じ処理をする関数でも、名前、引数、型はバージョンで違うことがある。定義は、ほかのバージョンでの書き方（probes.yaml の
// variants）も持ち、順に確かめて最初に置けた書き方で返す（#801）。どの書き方で置くかは、バージョンの番号ではなく、
// 参照先のソースにあるもので決まる（docs/decisions/0035-version-differences.md）。
//
// コミットのない参照先（まだビルドしていない）、作業ツリーに書きかけの変更がある参照先（ビルドした中身とコミットの
// 中身がずれうる）、ソースを読めない参照先では、関数の入口と戻りの定義は確かめずに新しいバージョンの書き方で返し、行の
// 定義は返さない。
// どのバージョンでどの定義が置けるかは sourcecheck_test.go（build tag sourcecheck）で確かめる。
//
// 取り出す値の名前（domain.Extraction.Name）は、値を読む側（extracted と correlationrule/builtin）との約束。
// 同じ意味の値には、コンポーネントをまたいで同じ名前を使う（uid、namespace、name、resourceVersion、key、revision など）。
package builtin

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前。
const Name = "builtin"

// 取り出す値の名前。関連付けのルールはこの名前で Event.Extracted を読む。probes.yaml は、これらの名前を文字列で書く。
const (
	ValueUID             = "uid"
	ValueNamespace       = "namespace"
	ValueName            = "name"
	ValueResourceVersion = "resourceVersion"
	ValueOwnerUID        = "ownerUID"
	ValueGenerateName    = "generateName"
	ValueResource        = "resource"
	// ValueKey は、workqueue と sync のキー（namespace/name）と、etcd のキー（/registry/...）の両方に使う。
	// どちらの意味かは観測する箇所（StepKind）で決まる。
	ValueKey      = "key"
	ValueRevision = "revision"
	ValueNode     = "node"
	ValueAttempts = "attempts"
	ValueCode     = "code"
	// ValueParentGoroutine は、観測した goroutine を作った goroutine の ID。0003 で binding cycle の goroutine を
	// スケジューリングの goroutine に結ぶのに使った。
	ValueParentGoroutine = "parentGoroutine"
	// ValueSucceeded は、etcd の Txn が比べた条件を満たして書き込んだか（true か false）。失敗した Txn は結ばない（0009 の案A）。
	ValueSucceeded = "succeeded"
	// ValueExpectedRevision は、kube-apiserver が etcd に書くときに比べたキーの ModRevision。0 で成功なら作成（#624）。
	ValueExpectedRevision = "expectedRevision"
	// ValueWatchID と ValueIndex は、etcd が watch の応答に入れるイベントの、watch の ID と応答の中の位置（0009 の C3）。
	ValueWatchID = "watchID"
	ValueIndex   = "index"
	// ValuePodIP は、Pod の status の更新の Pod の IP（status.podIPs の最初のもの。関連付けのルールの pod-endpoint）。
	ValuePodIP = "podIP"
	// ValueRequester は、kube-apiserver に作成を要求したユーザーの名前（objectidentifier/builtin の Created）。
	ValueRequester = "requester"
	// ValueMethod と ValuePath は、kube-apiserver が受け取った要求の HTTP のメソッドと URL のパス。
	ValueMethod = "method"
	ValuePath   = "path"
	// ValueGroup、ValueVersion、ValueKind は、要求の本文をデコードするときの group、version、kind。本文に書いてあれば、本文の値が使われる。
	ValueGroup   = "group"
	ValueVersion = "version"
	ValueKind    = "kind"
	// ValueOperation と ValueSubresource は、admission plugin に渡す操作（CREATE、UPDATE、DELETE、CONNECT）とサブリソース。
	ValueOperation   = "operation"
	ValueSubresource = "subresource"
)

// kube-proxy の転送のルールの書き込み（関連付けのルールの service-access）の値の名前。ClusterIP は net.IP のバイト列で、
// 式では文字列の表記にできないので、長さとバイトを数で取り出す（4バイトの形の 0〜3、16バイトの形の 10〜15）。
const (
	ValueServicePort  = "servicePort" // Service のポートの名前（namespace/name:port）
	ValueChain        = "chain"       // 書いた chain の名前
	ValueClusterIPLen = "clusterIPLen"
	ValuePort         = "port"
	ValueProtocol     = "protocol"
)

// ValueClusterIPBytes は、ClusterIP のバイトの値の名前（clusterIP0 など）。
var ValueClusterIPBytes = []string{
	"clusterIP0", "clusterIP1", "clusterIP2", "clusterIP3",
	"clusterIP10", "clusterIP11", "clusterIP12", "clusterIP13", "clusterIP14", "clusterIP15",
}

// definition は、組み込みの1つの定義と、参照先のソースで確かめるための情報。
type definition struct {
	// probe は定義。行の定義は Line が 0 で、行は参照先のソースから探す。
	probe domain.Probe
	point domain.ProbePoint
	// pkg、recv、fn は、Probe.Function のパッケージのパス、レシーバの型の名前（関数なら空）、関数の名前。
	pkg, recv, fn string
	// anchor は、行の定義の行を探す手がかり。
	anchor lineAnchor
	// generated は、関数がコンパイラの作るもので、ソースでは requires だけを確かめること。
	generated bool
	// requires は、この書き方で置くために、参照先のソースにあるべき（absent なら、あってはいけない）型。
	requires []requirement
	// variants は、別のバージョンでの書き方。ID、コンポーネント、観測する位置の種類は同じで、variants は持たない。
	variants []definition
}

// requirement は、参照先のソースにあるべき構造体 typ と、それが直接持つ項目 field。absent なら、ないこと。
type requirement struct {
	pkg, typ, field string
	absent          bool
}

// exprs は、定義の条件と取り出す式。
func (d definition) exprs() []string {
	out := []string{d.probe.Condition}
	for _, x := range d.probe.Extract {
		out = append(out, x.Expr)
	}
	return out
}

// unplaced は、d を reason で置けなかった定義にする。
func (d definition) unplaced(reason domain.UnplacedReason) domain.UnplacedProbe {
	return domain.UnplacedProbe{Probe: copyProbe(d.probe), Point: d.point, Reason: reason}
}

// placedKey は、定義を確かめた結果を覚えるキー。コミットの中身は変わらないので、コミットと定義で決まる。
type placedKey struct {
	commit string
	id     domain.ProbeID
}

// placement は、定義を確かめた結果。err が nil なら probe を返し、nil でなければ def を置けなかった。lasting は、err が
// コミットの中身によるもので、確かめ直しても変わらないこと（読めなかっただけなら false）。
type placement struct {
	probe   domain.Probe
	def     definition
	err     error
	lasting bool
}

// SourceFiles は、参照先のファイルとディレクトリを読む（port.SourceBrowser の ReadFile と ListDir。sourcebrowser/git が
// 満たす）。存在しないファイルとディレクトリには domain.ErrNotFound を包んだ error を返す。
type SourceFiles interface {
	ReadFile(ctx context.Context, src domain.ResolvedSource, path string) ([]byte, error)
	ListDir(ctx context.Context, src domain.ResolvedSource, dir string) ([]domain.DirEntry, error)
}

var _ SourceFiles = port.SourceBrowser(nil)

// Catalog は port.ProbeCatalog の本物の実装。複数の goroutine から呼んでよい。
type Catalog struct {
	files SourceFiles
	defs  map[domain.ComponentName][]definition

	mu sync.Mutex
	// placed は、定義を確かめた結果。読めなかっただけの結果は、あとで読めることがあるので覚えない。
	placed map[placedKey]placement
}

var _ port.ProbeCatalog = (*Catalog)(nil)

// New は、組み込みの定義（probes.yaml）を持ち、定義を files で読んだ参照先のソースで確かめる Catalog を返す。
// files が nil なら error を返す。
func New(files SourceFiles) (*Catalog, error) {
	if files == nil {
		return nil, errors.New("builtin probe catalog: source files are required")
	}
	c := &Catalog{files: files, defs: map[domain.ComponentName][]definition{}, placed: map[placedKey]placement{}}
	for _, d := range builtinDefinitions() {
		c.defs[d.probe.Component] = append(c.defs[d.probe.Component], d)
	}
	return c, nil
}

// ProbesFor は port.ProbeCatalog を満たす。参照先のソースで確かめて置けた定義を、probes.yaml の順に返す
// （パッケージの doc）。
func (c *Catalog) ProbesFor(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.Probe, error) {
	var out []domain.Probe
	for _, pl := range c.placeAll(ctx, component, src) {
		if pl.err == nil {
			out = append(out, pl.probe)
		}
	}
	return out, nil
}

// UnplacedFor は port.ProbeCatalog を満たす。ProbesFor が返さない定義を、理由と一緒に probes.yaml の順に返す。
func (c *Catalog) UnplacedFor(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.UnplacedProbe, error) {
	var out []domain.UnplacedProbe
	for _, pl := range c.placeAll(ctx, component, src) {
		if pl.err != nil && !errors.Is(pl.err, errUnbuilt) {
			out = append(out, unplacedOf(pl.def, pl.err))
		}
	}
	return out, nil
}

// IDs は port.ProbeCatalog を満たす。ソースは読まず、component の定義の ID を probes.yaml の順に返す。
func (c *Catalog) IDs(_ context.Context, component domain.ComponentName) ([]domain.ProbeID, error) {
	var out []domain.ProbeID
	for _, d := range c.defs[component] {
		out = append(out, d.probe.ID)
	}
	return out, nil
}

// uncheckedError は、参照先のソースを確かめられなかったので、行の定義を返さないこと。理由は unchecked の値。
type uncheckedError struct{ reason domain.UnplacedReason }

func (e uncheckedError) Error() string { return "the source is not checked: " + string(e.reason) }

// placeAll は、component の定義を src のソースで確かめた結果を、定義の順に返す。src を確かめられないときは、関数の
// 入口と戻りの定義はそのまま、行の定義は返さない結果にする（パッケージの doc）。
func (c *Catalog) placeAll(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) []placement {
	defs := c.defs[component]
	if len(defs) == 0 {
		return nil
	}
	if reason, ok := c.uncheckable(ctx, src); ok {
		out := make([]placement, len(defs))
		for i, d := range defs {
			if d.point == domain.ProbeLine {
				// コミットのない参照先（まだビルドしていない）では、置けなかったと知らせない。
				if reason != "" {
					out[i] = placement{def: d, err: uncheckedError{reason: reason}}
				} else {
					out[i] = placement{def: d, err: errUnbuilt}
				}
				continue
			}
			out[i] = placement{probe: copyProbe(d.probe)}
		}
		return out
	}
	r := newSourceReader(c.files, src)
	out := make([]placement, len(defs))
	for i, d := range defs {
		key := placedKey{commit: src.Commit, id: d.probe.ID}
		pl, ok := c.cached(key)
		if !ok {
			pl = place(ctx, r, d)
			if pl.lasting {
				c.remember(key, pl)
			}
		}
		pl.probe = copyProbe(pl.probe)
		out[i] = pl
	}
	return out
}

// errUnbuilt は、参照先にコミットがない（まだビルドしていない）ので、行の定義を返さないこと。置けなかったとは
// 知らせない（unplacedOf が除く）。
var errUnbuilt = errors.New("the source has no commit")

// uncheckable は、src のソースを確かめられないとき、その理由と true を返す。コミットがないときの理由は空。
func (c *Catalog) uncheckable(ctx context.Context, src domain.ResolvedSource) (domain.UnplacedReason, bool) {
	switch {
	case src.Commit == "":
		return "", true
	case src.Dirty:
		return domain.UnplacedUncommittedChanges, true
	}
	if _, err := c.files.ListDir(ctx, src, ""); err != nil {
		return domain.UnplacedSourceUnreadable, true
	}
	return "", false
}

// place は、d を r のソースで確かめる。d の書き方で置けなければ variants を順に確かめ、最初に置けた書き方の結果を返す。
// どの書き方でも置けなければ、いちばん先まで確かめられた書き方（同じなら前のもの）の結果を返す。読めなかったときは、
// 前の書き方を飛ばしてあとの書き方で置くことがないよう、そこで止める。
func place(ctx context.Context, r *sourceReader, d definition) placement {
	best := placeOne(ctx, r, d)
	for _, v := range d.variants {
		if best.err == nil || !best.lasting {
			return best
		}
		pl := placeOne(ctx, r, v)
		if pl.err == nil || !pl.lasting || progress(pl.err) > progress(best.err) {
			best = pl
		}
	}
	return best
}

// progress は、置けなかったエラー err が、どこまで確かめたあとのものか。関数がない、関数はあるが行がない、それより先の順に
// 大きい。純粋な関数。
func progress(err error) int {
	switch {
	case errors.Is(err, errFuncNotFound), errors.Is(err, domain.ErrNotFound):
		return 0
	case errors.Is(err, errAnchorNotFound):
		return 1
	default:
		return 2
	}
}

// placeOne は、d の書き方だけを r のソースで確かめる。
func placeOne(ctx context.Context, r *sourceReader, d definition) placement {
	for _, q := range d.requires {
		if err := r.checkField(ctx, q); err != nil {
			return failed(d, err)
		}
	}
	if d.generated {
		return placement{probe: d.probe, lasting: true}
	}
	if d.point == domain.ProbeLine {
		return placeLine(ctx, r, d)
	}
	fd, err := r.funcInPackage(ctx, d.pkg, d.recv, d.fn)
	if err != nil {
		return failed(d, err)
	}
	return checkVariables(d, d.probe, visibleAtEntry(fd, d.point == domain.ProbeReturn))
}

// placeLine は、行の定義 d の行を、d のファイルの関数の本体から探す。ファイルが d の関数のパッケージのものでなければ、
// 関数がないとする（etcd の 3.4 と 3.3 は、ファイルの場所が同じでパッケージのパスが違う）。
func placeLine(ctx context.Context, r *sourceReader, d definition) placement {
	dirs, err := r.packageDirs(ctx, d.pkg)
	if err != nil {
		return failed(d, err)
	}
	if !slices.Contains(dirs, path.Dir(d.probe.File)) {
		return failed(d, fmt.Errorf("%s is not in package %s: %w", d.probe.File, d.pkg, errFuncNotFound))
	}
	f, err := r.parse(ctx, d.probe.File)
	if err != nil {
		return failed(d, err)
	}
	fd, ok := f.funcIn(d.recv, d.fn)
	if !ok {
		return failed(d, errFuncNotFound)
	}
	n, err := f.lineIn(fd, d.anchor)
	if err != nil {
		return failed(d, err)
	}
	p := d.probe
	p.Line = n
	return checkVariables(d, p, f.visibleAtLine(fd, n))
}

// checkVariables は、d の式が読む変数がすべて visible にあれば p を置ける結果に、なければ見えない変数のエラーにする。
func checkVariables(d definition, p domain.Probe, visible []string) placement {
	missing, err := missingVariables(d.exprs(), visible)
	if err != nil {
		return failed(d, err)
	}
	if len(missing) > 0 {
		return failed(d, variableError{names: missing})
	}
	return placement{probe: p, lasting: true}
}

// failed は、d を err で置けなかった結果にする。読めなかっただけ（unreadableError）なら lasting を false にする。
func failed(d definition, err error) placement {
	var u unreadableError
	return placement{def: d, err: fmt.Errorf("probe %q: %w", d.probe.ID, err), lasting: !errors.As(err, &u)}
}

// unplacedOf は、定義を確かめたときのエラー err を、置けなかった理由に直す。純粋な関数。
func unplacedOf(d definition, err error) domain.UnplacedProbe {
	var amb ambiguousError
	var vars variableError
	var unchecked uncheckedError
	switch {
	case errors.As(err, &unchecked):
		return d.unplaced(unchecked.reason)
	case errors.As(err, &amb):
		u := d.unplaced(domain.UnplacedLineAmbiguous)
		u.Lines = slices.Clone(amb.lines)
		return u
	case errors.As(err, &vars):
		u := d.unplaced(domain.UnplacedVariableMissing)
		u.Variables = slices.Clone(vars.names)
		return u
	case errors.Is(err, errAnchorNotFound):
		return d.unplaced(domain.UnplacedLineNotFound)
	case errors.Is(err, errFuncNotFound):
		return d.unplaced(domain.UnplacedFunctionMissing)
	case errors.Is(err, domain.ErrNotFound):
		return d.unplaced(domain.UnplacedFileMissing)
	default:
		return d.unplaced(domain.UnplacedSourceUnreadable)
	}
}

func (c *Catalog) cached(key placedKey) (placement, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pl, ok := c.placed[key]
	return pl, ok
}

func (c *Catalog) remember(key placedKey, pl placement) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pl.probe = copyProbe(pl.probe)
	c.placed[key] = pl
}

// unreadableError は、参照先のファイルかディレクトリを、ないと分かったのではなく読めなかったエラー。
type unreadableError struct{ err error }

func (e unreadableError) Error() string { return e.err.Error() }
func (e unreadableError) Unwrap() error { return e.err }

// sourceReader は、1回の確かめのあいだ、参照先の読んだファイルとディレクトリを覚える。
type sourceReader struct {
	files SourceFiles
	src   domain.ResolvedSource
	read  map[string]parsedOrErr
	dirs  map[string][]string
	// mod は、リポジトリの直下の go.mod のモジュールのパス（go.mod がなければ空）。modRead は、もう読んだこと。
	mod     string
	modRead bool
}

type parsedOrErr struct {
	f   parsedFile
	err error
}

func newSourceReader(files SourceFiles, src domain.ResolvedSource) *sourceReader {
	return &sourceReader{files: files, src: src, read: map[string]parsedOrErr{}, dirs: map[string][]string{}}
}

// readErr は、読んだときのエラーを、ないこと（domain.ErrNotFound）と読めなかったこと（unreadableError）に分ける。
func readErr(what string, err error) error {
	if errors.Is(err, domain.ErrNotFound) {
		return fmt.Errorf("%s: %w", what, err)
	}
	return unreadableError{err: fmt.Errorf("%s: %w", what, err)}
}

// parse は、参照先のファイル file を読んで構文を解析する。
func (r *sourceReader) parse(ctx context.Context, file string) (parsedFile, error) {
	if x, ok := r.read[file]; ok {
		return x.f, x.err
	}
	var x parsedOrErr
	b, err := r.files.ReadFile(ctx, r.src, file)
	if err != nil {
		x.err = readErr("read "+file, err)
	} else if x.f, err = parseGo(b); err != nil {
		x.err = fmt.Errorf("%s: %w", file, err)
	}
	r.read[file] = x
	return x.f, x.err
}

// goFiles は、参照先のディレクトリ dir の、テストでない Go のファイルのパスを返す。
func (r *sourceReader) goFiles(ctx context.Context, dir string) ([]string, error) {
	if files, ok := r.dirs[dir]; ok {
		return files, nil
	}
	entries, err := r.files.ListDir(ctx, r.src, dir)
	if err != nil {
		return nil, readErr("list "+dir, err)
	}
	var files []string
	for _, e := range entries {
		if !e.Dir && strings.HasSuffix(e.Name, ".go") && !strings.HasSuffix(e.Name, "_test.go") {
			files = append(files, path.Join(dir, e.Name))
		}
	}
	r.dirs[dir] = files
	return files, nil
}

// packageDirs は、パッケージ pkg の、参照先の中のディレクトリの候補を返す。リポジトリの直下が1つのモジュールの etcd
// （3.4 以前）のパッケージは、直下の go.mod が合うときだけ候補にする。
func (r *sourceReader) packageDirs(ctx context.Context, pkg string) ([]string, error) {
	m, dir, ok := rootModuleDir(pkg)
	if !ok {
		return packageDirs(pkg), nil
	}
	if !r.modRead {
		b, err := r.files.ReadFile(ctx, r.src, "go.mod")
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return nil, readErr("read go.mod", err)
		}
		r.modRead, r.mod = true, modulePath(b)
	}
	if r.mod != m.goMod {
		return nil, nil
	}
	return []string{dir}, nil
}

// eachFile は、パッケージ pkg のテストでない Go のファイルを順に解析し、visit が true を返したところで終わる。候補の
// ディレクトリのうち、参照先にある最初のものを読む。終わりまで true が返らなければ（ディレクトリがないときも）false を返す。
func (r *sourceReader) eachFile(ctx context.Context, pkg string, visit func(parsedFile) bool) (bool, error) {
	dirs, err := r.packageDirs(ctx, pkg)
	if err != nil {
		return false, err
	}
	dir, ok, err := r.firstDir(ctx, dirs)
	if err != nil || !ok {
		return false, err
	}
	return r.eachFileIn(ctx, dir, visit)
}

// firstDir は、dirs のうち、参照先にある最初のものを返す。どれもなければ false を返す。
func (r *sourceReader) firstDir(ctx context.Context, dirs []string) (string, bool, error) {
	for _, dir := range dirs {
		_, err := r.goFiles(ctx, dir)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		return dir, err == nil, err
	}
	return "", false, nil
}

// eachFileIn は、ディレクトリ dir のテストでない Go のファイルを順に解析し、visit が true を返したところで終わって true を返す。
func (r *sourceReader) eachFileIn(ctx context.Context, dir string, visit func(parsedFile) bool) (bool, error) {
	files, err := r.goFiles(ctx, dir)
	if err != nil {
		return false, err
	}
	for _, file := range files {
		f, err := r.parse(ctx, file)
		if err != nil {
			return false, err
		}
		if visit(f) {
			return true, nil
		}
	}
	return false, nil
}

// funcInPackage は、パッケージ pkg から、関数の宣言を探す。なければ errFuncNotFound を包んで返す。
func (r *sourceReader) funcInPackage(ctx context.Context, pkg, recv, fn string) (*ast.FuncDecl, error) {
	var fd *ast.FuncDecl
	ok, err := r.eachFile(ctx, pkg, func(f parsedFile) (found bool) {
		fd, found = f.funcIn(recv, fn)
		return found
	})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%s in package %s: %w", fn, pkg, errFuncNotFound)
	}
	return fd, nil
}

// checkField は、参照先に q の構造体があり、q の項目を直接持つこと（absent なら、ないこと）を確かめる。違えば、この書き方の
// 関数は参照先にないか、通らないので、errFuncNotFound を包んで返す。
func (r *sourceReader) checkField(ctx context.Context, q requirement) error {
	ok, err := r.eachFile(ctx, q.pkg, func(f parsedFile) bool { return f.hasField(q.typ, q.field) })
	if err != nil {
		return err
	}
	if ok == q.absent {
		return fmt.Errorf("struct %s with a field %s in package %s: found %t: %w", q.typ, q.field, q.pkg, ok, errFuncNotFound)
	}
	return nil
}

// copyProbe は、呼び出し側が書き換えても定義が変わらないように、Extract までコピーする。
func copyProbe(p domain.Probe) domain.Probe {
	p.Extract = slices.Clone(p.Extract)
	return p
}

// Probes は、参照先のソースによらずに返す組み込みの定義（関数の入口と戻り）を、確かめずにすべて返す。コンポーネント
// ごとの順に並べる。行の定義は参照先のソースで行を探すので含めない（ProbesFor で参照先を指定して得る）。
func Probes() []domain.Probe {
	var out []domain.Probe
	for _, d := range builtinDefinitions() {
		if d.point != domain.ProbeLine {
			out = append(out, copyProbe(d.probe))
		}
	}
	return out
}
