// Package builtin は、組み込みの関連付けのルール（port.CorrelationRule）。
//
// ルールはコードではなく定義（Definition）として持つ。どの観測する箇所のイベントからどの値を取り出し、
// どの箇所からどの箇所へ結ぶかを書いた定義を1つ足せば、ルールが1つ増える（拡張性の受入条件の
// 「新しい観測箇所と関連付けのルールを定義だけで追加し、データを送信する」）。
//
// 値は domain.Event.Extracted から、観測する箇所の定義（port.ProbeCatalog）の Extraction.Name で引く。
// 名前の決まりは builtin.go の Field で始まる定数。
package builtin

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// FieldGoroutine は、取り出した値の代わりに domain.Event.Goroutine を使うことを表す、Endpoint.Fields の名前。
const FieldGoroutine = "$goroutine"

// valueSep は、Endpoint.Fields が2つ以上のときに、値をつなぐ区切り（例: etcd のキーと revision の `/registry/a@12`）。
const valueSep = "@"

// Endpoint は、関連付けの片方の端。Probe のイベントから Fields の値を取り出して、キーの値にする。
type Endpoint struct {
	Probe domain.ProbeID
	// Fields は、キーの値を作る Extracted の名前。2つ以上なら valueSep でつなぐ。どれかが空なら、キーを作らない。
	Fields []string
}

// Edge は、From の端のイベントから To の端のイベントへの関連付け。両端の値が一致したときに結ぶ。
type Edge struct {
	From, To Endpoint
}

// Merge は、1回の処理にまとまるイベントの決まり（workqueue のように、同じキーの追加が1回の取り出しにまとまる）。
// Add の端のイベントは、同じ値の Drain の端のイベントが来るまでのあいだ、1つの組にまとまる。
type Merge struct {
	Add   []Endpoint
	Drain []Endpoint
}

// Definition は、1つの関連付けのルールの定義。
type Definition struct {
	// Name はルールの名前。domain.Link.Rule に入る。
	Name string
	// Kind は、根拠として表示するキーの種類。
	Kind  domain.CorrelationKeyKind
	Edges []Edge
	// Require は、イベントがその名前の値を持つときに求める値（例: 成功した Txn だけを結ぶ `etcd.succeeded=true`）。
	// 値を持たないイベントには求めない。
	Require map[string]string
	// SameComponent が true なら、キーの値の頭にコンポーネントの名前を付ける。goroutine の ID のように、
	// プロセスの中だけで決まる値に使う。値が同じでも、別のコンポーネントのイベントとは結ばない。
	SameComponent bool
	// Ordered が true なら、From のイベントの時刻が To のイベントの時刻より後のときは結ばず、Select で同じ
	// コンポーネントの関連付けを、from と to の観測する箇所の組ごとに from の後で最も近い to の1件に絞る。同じプロセスの中の
	// 前後にだけ使う（プロセスどうしでは、観測の時刻が処理の順を表さないため。例: kube-apiserver の書き込みの戻りは、
	// etcd の保存より後に観測される）。
	Ordered bool
	Merge   *Merge
}

// Rule は Definition に従う port.CorrelationRule。New で作る。
type Rule struct {
	def Definition
}

var _ port.CorrelationRule = Rule{}

// New は定義を確かめて Rule を作る。
func New(def Definition) (Rule, error) {
	if def.Name == "" || def.Kind == "" {
		return Rule{}, fmt.Errorf("correlation rule %q: name and kind are required", def.Name)
	}
	if len(def.Edges) == 0 && def.Merge == nil {
		return Rule{}, fmt.Errorf("correlation rule %q: no edges and no merge", def.Name)
	}
	check := func(e Endpoint) error {
		if e.Probe == "" || len(e.Fields) == 0 || slices.Contains(e.Fields, "") {
			return fmt.Errorf("correlation rule %q: endpoint %+v needs a probe and field names", def.Name, e)
		}
		return nil
	}
	for _, e := range def.Edges {
		if err := check(e.From); err != nil {
			return Rule{}, err
		}
		if err := check(e.To); err != nil {
			return Rule{}, err
		}
	}
	if m := def.Merge; m != nil {
		if len(m.Add) == 0 || len(m.Drain) == 0 {
			return Rule{}, fmt.Errorf("correlation rule %q: merge needs add and drain endpoints", def.Name)
		}
		for _, e := range slices.Concat(m.Add, m.Drain) {
			if err := check(e); err != nil {
				return Rule{}, err
			}
		}
	}
	return Rule{def: def}, nil
}

// Name は port.CorrelationRule を満たす。
func (r Rule) Name() string { return r.def.Name }

// Select は port.CorrelationRule を満たす。Ordered の定義では、同じコンポーネントの関連付けを、from と to の観測する
// 箇所の組ごとに from の後で最も近い to の1件に絞る（domain.NearestInComponent）。そうでなければすべて残す。
func (r Rule) Select(events []domain.Event, links []domain.EventLink) []domain.EventLink {
	if r.def.Ordered {
		return domain.NearestInComponent(events, links)
	}
	return links
}

// Definition はルールの定義を返す。
func (r Rule) Definition() Definition { return r.def }

// value は、端の決まりでイベントからキーの値を作る。作れなければ空を返す。
func (r Rule) value(e domain.Event, ep Endpoint) string {
	if e.Lost > 0 || e.Probe != ep.Probe {
		return ""
	}
	for name, want := range r.def.Require {
		if got, ok := e.Extracted[name]; ok && got != want {
			return ""
		}
	}
	parts := make([]string, 0, len(ep.Fields))
	for _, f := range ep.Fields {
		var v string
		if f == FieldGoroutine {
			if e.Goroutine > 0 {
				v = strconv.FormatInt(int64(e.Goroutine), 10)
			}
		} else {
			v = e.Extracted[f]
		}
		if v == "" {
			return ""
		}
		parts = append(parts, v)
	}
	v := strings.Join(parts, valueSep)
	if r.def.SameComponent {
		v = string(e.Component) + "/" + v
	}
	return v
}

func (r Rule) key(v string) domain.CorrelationKey {
	return domain.CorrelationKey{Kind: r.def.Kind, Value: v}
}

// Keys は port.CorrelationRule を満たす。定義の端のうち、イベントの観測する箇所に合うものから値を作る。
func (r Rule) Keys(e domain.Event) []domain.CorrelationKey {
	var out []domain.CorrelationKey
	add := func(ep Endpoint) {
		if v := r.value(e, ep); v != "" && !slices.Contains(out, r.key(v)) {
			out = append(out, r.key(v))
		}
	}
	for _, edge := range r.def.Edges {
		add(edge.From)
		add(edge.To)
	}
	if m := r.def.Merge; m != nil {
		for _, ep := range slices.Concat(m.Add, m.Drain) {
			add(ep)
		}
	}
	return out
}

// Link は port.CorrelationRule を満たす。from と to の観測する箇所の組に合う Edge のうち、両端の値が一致した
// ものの値を根拠にする。
func (r Rule) Link(from, to domain.Event) ([]domain.CorrelationKey, bool) {
	if r.def.Ordered && to.Time.Before(from.Time) {
		return nil, false
	}
	var basis []domain.CorrelationKey
	for _, edge := range r.def.Edges {
		a := r.value(from, edge.From)
		if a == "" || a != r.value(to, edge.To) || slices.Contains(basis, r.key(a)) {
			continue
		}
		basis = append(basis, r.key(a))
	}
	return basis, len(basis) > 0
}

// Merges は port.CorrelationRule を満たす。events は観測した順に並んでいるとみなす。Add の端のイベントを値ごとに
// 集め、同じ値の Drain の端のイベントが来たら、それまでの組を閉じる。2つ以上のイベントを含む組だけを返す。
// 組は、組の最初のイベントが現れた順に並べる。
func (r Rule) Merges(events []domain.Event) []domain.EventGroup {
	m := r.def.Merge
	if m == nil {
		return nil
	}
	first := func(e domain.Event, eps []Endpoint) string {
		for _, ep := range eps {
			if v := r.value(e, ep); v != "" {
				return v
			}
		}
		return ""
	}
	open := map[string][]int{}
	var out []domain.EventGroup
	closeGroup := func(v string) {
		if len(open[v]) >= 2 {
			out = append(out, domain.EventGroup{Indices: open[v], Key: r.key(v)})
		}
		delete(open, v)
	}
	for i, e := range events {
		if v := first(e, m.Drain); v != "" {
			closeGroup(v)
			continue
		}
		if v := first(e, m.Add); v != "" {
			open[v] = append(open[v], i)
		}
	}
	// 取り出しを観測する前に記録が終わった組も、次の1回の処理にまとまる。
	var rest []string
	for v := range open {
		rest = append(rest, v)
	}
	slices.SortFunc(rest, func(a, b string) int { return open[a][0] - open[b][0] })
	for _, v := range rest {
		closeGroup(v)
	}
	slices.SortFunc(out, func(a, b domain.EventGroup) int { return a.Indices[0] - b.Indices[0] })
	return out
}
