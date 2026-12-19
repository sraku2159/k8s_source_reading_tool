// Package builtin は port.ProbeCatalog の本物の実装。フェーズ1のコントロールプレーン（componentcatalog/builtin）で
// 観測する箇所を、実験で選んだ案から定義する。
//
// 定義は Go のコードではなく、api/catalog/v1/probe.proto の ProbeCatalog を YAML で書いたファイル（probes.yaml）で持ち、
// //go:embed で組み込む（docs/decisions/0012-portable-formats.md の移す順番の4、#331）。どの実験のどの案から選んだか、
// 行をどの版で確かめたかは probes.yaml に書く。
//
// 関数の入口と戻りの定義は、参照先（domain.ResolvedSource）によらず同じものを返す。行は参照先の版で変わるので、
// 行の定義は確かめた版（probes.yaml の sources のコミット）ごとに行番号を持ち、参照先のコミットがそのどれかで、
// 作業ツリーに書きかけの変更がないときだけ返す。知らない版では行を推測せず、行の定義を返さない（port.ProbeCatalog の
// 決まり）。関数、行、式が読む変数が参照先のソースに実在することは sourcecheck_test.go（build tag sourcecheck）で確かめる。
//
// 取り出す値の名前（domain.Extraction.Name）は、関連付けのルール（correlationrule/builtin、#32）との約束。
// 同じ意味の値には、コンポーネントをまたいで同じ名前を使う（uid、namespace、name、resourceVersion、key、revision など）。
package builtin

import (
	"context"
	"slices"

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

// sourceVersion は、行を確かめた参照先の版の名前（probes.yaml の sources の name）。
type sourceVersion string

// lineProbe は、関数の中の行を観測する定義。Probe の Line は空にしておき、版ごとの行番号を lines に持つ。
type lineProbe struct {
	probe domain.Probe
	lines map[sourceVersion]int
}

// at は、版 v での定義を返す。その版の行を持たなければ false を返す。
func (l lineProbe) at(v sourceVersion) (domain.Probe, bool) {
	n, ok := l.lines[v]
	if !ok {
		return domain.Probe{}, false
	}
	p := l.probe
	p.Line = n
	return p, true
}

// Catalog は port.ProbeCatalog の本物の実装。
type Catalog struct {
	// sources は、行を確かめた版のコミットから版の名前を引く表。
	sources map[string]sourceVersion
	probes  map[domain.ComponentName][]domain.Probe
	lines   map[domain.ComponentName][]lineProbe
}

var _ port.ProbeCatalog = (*Catalog)(nil)

// New は、組み込みの定義（probes.yaml）を持つ Catalog を返す。
func New() *Catalog {
	d := builtinDefinitions()
	c := &Catalog{sources: d.sources, probes: map[domain.ComponentName][]domain.Probe{}, lines: map[domain.ComponentName][]lineProbe{}}
	for _, p := range d.probes {
		c.probes[p.Component] = append(c.probes[p.Component], p)
	}
	for _, l := range d.lines {
		c.lines[l.probe.Component] = append(c.lines[l.probe.Component], l)
	}
	return c
}

// versionOf は、参照先が行を確かめた版のどれかなら、その版を返す。作業ツリーに書きかけの変更があるときは、
// 行がずれうるので知らない版として扱う。
func (c *Catalog) versionOf(src domain.ResolvedSource) (sourceVersion, bool) {
	if src.Dirty {
		return "", false
	}
	v, ok := c.sources[src.Commit]
	return v, ok
}

// ProbesFor は port.ProbeCatalog を満たす。関数の入口と戻りの定義はいつも返し、行の定義は参照先が確かめた版の
// ときだけ、その版の行で返す（パッケージの doc）。
func (c *Catalog) ProbesFor(_ context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.Probe, error) {
	out := clone(c.probes[component])
	if v, ok := c.versionOf(src); ok {
		for _, l := range c.lines[component] {
			if p, ok := l.at(v); ok {
				p.Extract = slices.Clone(p.Extract)
				out = append(out, p)
			}
		}
	}
	return out, nil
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

// Probes は、参照先の版によらない組み込みの定義（関数の入口と戻り）をすべて返す。コンポーネントごとの順に並べる。
// 行の定義は版ごとなので含めない（ProbesFor で版を指定して得る）。
func Probes() []domain.Probe {
	return clone(builtinDefinitions().probes)
}
