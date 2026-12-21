// Package builtin は port.ProbeCatalog の本物の実装。フェーズ1のコントロールプレーン（componentcatalog/builtin）で
// 観測する箇所を、実験で選んだ案から定義する。
//
// 定義は Go のコードではなく、api/catalog/v1/probe.proto の ProbeCatalog を YAML で書いたファイル（probes.yaml）で持ち、
// //go:embed で組み込む（docs/decisions/0012-portable-formats.md の移す順番の4、#331）。どの実験のどの案から選んだか、
// 行をどの版で確かめたかは probes.yaml に書く。
//
// 関数の入口と戻りの定義は、参照先（domain.ResolvedSource）によらず同じものを返す。行は参照先のバージョンで変わるので、
// 行の定義は行番号ではなく、関数の本体の中のコードの並び（probes.yaml の anchor）で持ち、参照先のコミットのファイルを
// FileReader（port.SourceBrowser の ReadFile）で読んで行を探す（#783）。ちょうど1つの行が見つかるときだけ、その行で返す。見つからないとき、
// 2つ以上見つかるとき、ファイルを読めないとき、作業ツリーに書きかけの変更があるときは、行を推測せず、その行の定義を
// 返さない（port.ProbeCatalog の決まり）。返さなかった行の定義と理由は UnplacedFor で返す（#786）。関数、行、式が読む変数が参照先のソースに実在することは sourcecheck_test.go
// （build tag sourcecheck）で確かめる。
//
// 取り出す値の名前（domain.Extraction.Name）は、関連付けのルール（correlationrule/builtin、#32）との約束。
// 同じ意味の値には、コンポーネントをまたいで同じ名前を使う（uid、namespace、name、resourceVersion、key、revision など）。
package builtin

import (
	"context"
	"errors"
	"fmt"
	"slices"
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

// lineProbe は、関数の中の行を観測する定義。Probe の Line は空にしておき、行は参照先のソースの中身から探す。
type lineProbe struct {
	probe domain.Probe
	// recv と fn は、Probe.Function のレシーバの型の名前（関数なら空）と関数の名前。
	recv, fn string
	anchor   lineAnchor
}

// place は、行の定義のファイルの中身 src から行を探し、その行の定義を返す。探せなければ error を返す。純粋な関数。
func (l lineProbe) place(src []byte) (domain.Probe, error) {
	n, err := locateLine(src, l.recv, l.fn, l.anchor)
	if err != nil {
		return domain.Probe{}, fmt.Errorf("probe %q: %s: %w", l.probe.ID, l.probe.File, err)
	}
	p := l.probe
	p.Line = n
	p.Extract = slices.Clone(p.Extract)
	return p, nil
}

// placedKey は、行を探した結果を覚えるキー。コミットの中身は変わらないので、コミットと定義で決まる。
type placedKey struct {
	commit string
	id     domain.ProbeID
}

// placement は、行を探した結果。err が nil でなければ、行の定義は返さない。
type placement struct {
	probe domain.Probe
	err   error
}

// FileReader は、参照先のファイルの中身を読む（port.SourceBrowser の ReadFile。sourcebrowser/git が満たす）。
// 存在しないファイルには domain.ErrNotFound を包んだ error を返す。
type FileReader interface {
	ReadFile(ctx context.Context, src domain.ResolvedSource, path string) ([]byte, error)
}

var _ FileReader = port.SourceBrowser(nil)

// Catalog は port.ProbeCatalog の本物の実装。複数の goroutine から呼んでよい。
type Catalog struct {
	files  FileReader
	probes map[domain.ComponentName][]domain.Probe
	lines  map[domain.ComponentName][]lineProbe

	mu sync.Mutex
	// placed は、行を探した結果（行の定義の ID ごと）。読めなかったファイルの結果は、あとで読めることがあるので覚えない。
	placed map[placedKey]placement
}

var _ port.ProbeCatalog = (*Catalog)(nil)

// New は、組み込みの定義（probes.yaml）を持ち、行の定義の行を files で読んだ参照先のソースから探す Catalog を返す。
// files が nil なら error を返す。
func New(files FileReader) (*Catalog, error) {
	if files == nil {
		return nil, errors.New("builtin probe catalog: a file reader is required")
	}
	d := builtinDefinitions()
	c := &Catalog{
		files:  files,
		probes: map[domain.ComponentName][]domain.Probe{},
		lines:  map[domain.ComponentName][]lineProbe{},
		placed: map[placedKey]placement{},
	}
	for _, p := range d.probes {
		c.probes[p.Component] = append(c.probes[p.Component], p)
	}
	for _, l := range d.lines {
		c.lines[l.probe.Component] = append(c.lines[l.probe.Component], l)
	}
	return c, nil
}

// ProbesFor は port.ProbeCatalog を満たす。関数の入口と戻りの定義はいつも返し、行の定義は参照先のソースで行が
// ちょうど1つ見つかったものだけを、その行で返す（パッケージの doc）。
func (c *Catalog) ProbesFor(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.Probe, error) {
	out := clone(c.probes[component])
	if src.Dirty || src.Commit == "" {
		return out, nil
	}
	for _, pl := range c.place(ctx, src, c.lines[component]) {
		if pl.err == nil {
			out = append(out, pl.probe)
		}
	}
	return out, nil
}

// UnplacedFor は port.ProbeCatalog を満たす。行の定義のうち、参照先のソースで行が決まらなかったものを、理由と一緒に
// 定義の順に返す。作業ツリーに書きかけの変更があるときは、すべての行の定義を UnplacedUncommittedChanges で返す。
// コミットのない参照先（まだビルドしていない）では空を返す。関数の入口と戻りの定義はまだ確かめない（#786）。
func (c *Catalog) UnplacedFor(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.UnplacedProbe, error) {
	lines := c.lines[component]
	if src.Commit == "" || len(lines) == 0 {
		return nil, nil
	}
	if src.Dirty {
		out := make([]domain.UnplacedProbe, len(lines))
		for i, l := range lines {
			out[i] = l.unplaced(domain.UnplacedUncommittedChanges)
		}
		return out, nil
	}
	var out []domain.UnplacedProbe
	for i, pl := range c.place(ctx, src, lines) {
		if pl.err != nil {
			out = append(out, unplacedOf(lines[i], pl.err))
		}
	}
	return out, nil
}

// unplaced は、l を reason で置けなかった定義にする。
func (l lineProbe) unplaced(reason domain.UnplacedReason) domain.UnplacedProbe {
	p := l.probe
	p.Extract = slices.Clone(p.Extract)
	return domain.UnplacedProbe{Probe: p, Point: domain.ProbeLine, Reason: reason}
}

// unplacedOf は、行を探したときの誤り err を、置けなかった理由に直す。純粋な関数。
func unplacedOf(l lineProbe, err error) domain.UnplacedProbe {
	var amb ambiguousError
	switch {
	case errors.As(err, &amb):
		u := l.unplaced(domain.UnplacedLineAmbiguous)
		u.Lines = slices.Clone(amb.lines)
		return u
	case errors.Is(err, errAnchorNotFound):
		return l.unplaced(domain.UnplacedLineNotFound)
	case errors.Is(err, errFuncNotFound):
		return l.unplaced(domain.UnplacedFunctionMissing)
	case errors.Is(err, domain.ErrNotFound):
		return l.unplaced(domain.UnplacedFileMissing)
	default:
		return l.unplaced(domain.UnplacedSourceUnreadable)
	}
}

// place は、lines の行を src のソースから探した結果を、lines の順に返す。同じファイルは1回だけ読む。
func (c *Catalog) place(ctx context.Context, src domain.ResolvedSource, lines []lineProbe) []placement {
	out := make([]placement, len(lines))
	files := map[string]fileRead{}
	for i, l := range lines {
		key := placedKey{commit: src.Commit, id: l.probe.ID}
		if pl, ok := c.cached(key); ok {
			out[i] = pl
			continue
		}
		f, ok := files[l.probe.File]
		if !ok {
			f = c.read(ctx, src, l.probe.File)
			files[l.probe.File] = f
		}
		if f.err != nil {
			out[i] = placement{err: fmt.Errorf("probe %q: %w", l.probe.ID, f.err)}
			if !f.lasting {
				continue
			}
		} else {
			p, err := l.place(f.content)
			out[i] = placement{probe: p, err: err}
		}
		c.remember(key, out[i])
	}
	return out
}

// fileRead は、参照先のファイルを読んだ結果。lasting は、誤りがコミットの中身によるもので（ファイルがない）、
// 読み直しても変わらないこと。
type fileRead struct {
	content []byte
	err     error
	lasting bool
}

func (c *Catalog) read(ctx context.Context, src domain.ResolvedSource, path string) fileRead {
	b, err := c.files.ReadFile(ctx, src, path)
	if err != nil {
		return fileRead{err: fmt.Errorf("read %s: %w", path, err), lasting: errors.Is(err, domain.ErrNotFound)}
	}
	return fileRead{content: b}
}

func (c *Catalog) cached(key placedKey) (placement, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pl, ok := c.placed[key]
	if ok && pl.err == nil {
		pl.probe.Extract = slices.Clone(pl.probe.Extract)
	}
	return pl, ok
}

func (c *Catalog) remember(key placedKey, pl placement) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if pl.err == nil {
		pl.probe.Extract = slices.Clone(pl.probe.Extract)
	}
	c.placed[key] = pl
}

// clone は、呼び出し側が書き換えても定義が変わらないように、Extract まで写す。
func clone(probes []domain.Probe) []domain.Probe {
	if len(probes) == 0 {
		return nil
	}
	out := slices.Clone(probes)
	for i := range out {
		out[i].Extract = slices.Clone(out[i].Extract)
	}
	return out
}

// Probes は、参照先のバージョンによらない組み込みの定義（関数の入口と戻り）をすべて返す。コンポーネントごとの順に
// 並べる。行の定義は参照先のソースで行を探すので含めない（ProbesFor で参照先を指定して得る）。
func Probes() []domain.Probe {
	return clone(builtinDefinitions().probes)
}
