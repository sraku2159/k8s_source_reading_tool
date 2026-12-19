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

// valueSep は、Endpoint.Fields が2つ以上のときに、値をつなぐ既定の区切り（例: etcd のキーと revision の `/registry/a@12`）。
const valueSep = "@"

// Endpoint は、関連付けの片方の端。Probe のイベントから Fields の値を取り出して、キーの値にする。
type Endpoint struct {
	Probe domain.ProbeID
	// Fields は、キーの値を作る Extracted の名前。2つ以上なら Sep でつなぐ。どれかが空なら、キーを作らない。
	Fields []string
	// Sep は、Fields の値をつなぐ区切り。空なら valueSep。workqueue のキー（`namespace/name`）と比べるときは "/" にする。
	Sep string
}

// Edge は、From の端のイベントから To の端のイベントへの関連付け。両端の値が一致したときに結ぶ。
// Next、UnlessNext、UnlessObserved、Latest は、記録全体を見て結ぶかを決める（Select）。
type Edge struct {
	From, To Endpoint
	// Next が true なら、To が From と同じコンポーネントの同じ goroutine で、From の次に観測したイベントのときだけ結ぶ
	// （1回の関数の呼び出しの中の、続けて通る2つの箇所）。goroutine の ID がないイベントからは結ばない。
	Next bool
	// UnlessNext は、From と同じコンポーネントの同じ goroutine で、From の次に観測したイベントがこの観測する箇所なら
	// 結ばない（workqueue の Add の中の分岐で、続きの行を通ったときは積み直しに結ばない）。
	UnlessNext []domain.ProbeID
	// UnlessObserved は、記録にこの観測する箇所のイベントが1つでもあれば結ばない（細かい箇所を観測していないときだけ
	// 使う、粗い規則）。
	UnlessObserved []domain.ProbeID
	// Latest が true なら、Ordered の定義で、from ごとに後で最も近い to に絞る代わりに、to ごとに前で最も近い from に
	// 絞る（1回の sync の中の作成を、その sync に結ぶ。sync の後の作成がいくつあっても、すべて結ぶ）。
	Latest bool
	// Via があれば、その決まりでも確かめる。
	Via *Via
}

// Via は、From が持つ値を、記録の中のほかのイベントを通して To の値と比べる決まり（持ち主の UID から、持ち主の
// workqueue のキーを引く）。From の Field の値を Match に持つ、Lookup の端のイベントのどれかから作った値が、To の
// 端の値と一致すれば結ぶ。そのようなイベントが記録になければ結ばない。
type Via struct {
	Field  string
	Match  string
	Lookup []Endpoint
	To     Endpoint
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
	// etcd の保存より後に観測される）。Edge.Next と Edge.Latest の Edge は、それぞれの決まりで絞る。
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
		if e.Latest && !def.Ordered {
			return Rule{}, fmt.Errorf("correlation rule %q: latest needs an ordered definition", def.Name)
		}
		if e.Next && e.Latest {
			return Rule{}, fmt.Errorf("correlation rule %q: an edge cannot be both next and latest", def.Name)
		}
		if v := e.Via; v != nil {
			if v.Field == "" || v.Match == "" || len(v.Lookup) == 0 {
				return Rule{}, fmt.Errorf("correlation rule %q: via needs a field, a match and lookup endpoints", def.Name)
			}
			for _, l := range append(slices.Clone(v.Lookup), v.To) {
				if err := check(l); err != nil {
					return Rule{}, err
				}
			}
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

// Select は port.CorrelationRule を満たす。関連付けごとに、両端の値が一致した Edge の決まり（Next、UnlessNext、
// UnlessObserved）で残すかを決め、どれか1つの Edge で残れば残す。そのうえで Ordered の定義では、同じコンポーネントの
// 関連付けを、Next の Edge のものはそのまま、Latest の Edge のものは to ごとに前で最も近い from に、それ以外は from と
// to の観測する箇所の組ごとに from の後で最も近い to の1件に絞る（domain.NearestInComponent）。
// イベントの変種だけを見る（stepEvents）。
func (r Rule) Select(obs []domain.Observation, links []domain.ObservationLink) []domain.ObservationLink {
	events := stepEvents(obs)
	inRange := func(i int) bool { return i >= 0 && i < len(events) }
	observed := map[domain.ProbeID]bool{}
	for _, o := range obs {
		if o.Event != nil {
			observed[o.Event.Probe] = true
		}
	}
	next := nextOnGoroutine(events)
	var exact, nearest, latest []domain.ObservationLink
	for _, l := range links {
		if !inRange(l.From) || !inRange(l.To) {
			continue
		}
		k := r.match(events, l, observed, next)
		switch {
		case k.next:
			exact = append(exact, l)
		case !r.def.Ordered && (k.latest || k.nearest):
			exact = append(exact, l)
		default:
			if k.latest {
				latest = append(latest, l)
			}
			if k.nearest {
				nearest = append(nearest, l)
			}
		}
	}
	keep := map[[2]int]bool{}
	for _, l := range slices.Concat(exact, domain.NearestInComponent(obs, nearest), latestInComponent(events, latest)) {
		keep[[2]int{l.From, l.To}] = true
	}
	out := make([]domain.ObservationLink, 0, len(keep))
	for _, l := range links {
		if k := [2]int{l.From, l.To}; keep[k] {
			out = append(out, l)
			delete(keep, k)
		}
	}
	return out
}

// edgeMatch は、1つの関連付けが、どの種類の Edge で残りうるか。
type edgeMatch struct {
	next    bool // Next の Edge で、to が同じ goroutine の次のイベント
	latest  bool // Latest の Edge
	nearest bool // それ以外の Edge
}

// match は、関連付け l について、両端の値が一致し、UnlessObserved、UnlessNext、Via の決まりを満たす Edge を
// 種類ごとに調べる。observed は記録に出てくる観測する箇所、next は同じ goroutine の次のイベントの添字。
func (r Rule) match(events []domain.Event, l domain.ObservationLink, observed map[domain.ProbeID]bool, next map[int]int) edgeMatch {
	from, to := events[l.From], events[l.To]
	var m edgeMatch
	for _, edge := range r.def.Edges {
		if v := r.value(from, edge.From); v == "" || v != r.value(to, edge.To) {
			continue
		}
		if slices.ContainsFunc(edge.UnlessObserved, func(p domain.ProbeID) bool { return observed[p] }) {
			continue
		}
		n, ok := next[l.From]
		if ok && slices.Contains(edge.UnlessNext, events[n].Probe) {
			continue
		}
		if edge.Via != nil && !r.via(events, from, to, *edge.Via) {
			continue
		}
		switch {
		case edge.Next:
			m.next = m.next || (ok && n == l.To)
		case edge.Latest:
			m.latest = true
		default:
			m.nearest = true
		}
	}
	return m
}

// via は、Via の決まりで from と to が合うかを返す。
func (r Rule) via(events []domain.Event, from, to domain.Event, v Via) bool {
	want := from.Extracted[v.Field]
	got := r.value(to, v.To)
	if want == "" || got == "" {
		return false
	}
	for _, e := range events {
		// SameComponent の定義では、引いた値の頭にイベントのコンポーネントが付くので、別のコンポーネントのイベントの値は
		// To の値と一致しない。
		if e.Extracted[v.Match] != want {
			continue
		}
		for _, l := range v.Lookup {
			if r.value(e, l) == got {
				return true
			}
		}
	}
	return false
}

// nextOnGoroutine は、イベントの添字から、同じコンポーネントの同じ goroutine で次に観測したイベントの添字への表を作る。
// goroutine の ID がないイベントは入れない。
func nextOnGoroutine(events []domain.Event) map[int]int {
	type g struct {
		c  domain.ComponentName
		id domain.GoroutineID
	}
	last := map[g]int{}
	next := map[int]int{}
	for i, e := range events {
		if e.Goroutine <= 0 {
			continue
		}
		k := g{e.Component, e.Goroutine}
		if j, ok := last[k]; ok {
			next[j] = i
		}
		last[k] = i
	}
	return next
}

// latestInComponent は、関連付けのうち from と to が同じコンポーネントのものを、to と from の観測する箇所の組ごとに、
// to より前で最も近い from の1件に絞る。コンポーネントをまたぐ関連付けは、すべて残す。時刻が同じなら、並びで to の
// 前にあるもの、その中で近いものを採る（domain.NearestInComponent の向きを逆にしたもの）。
func latestInComponent(events []domain.Event, links []domain.ObservationLink) []domain.ObservationLink {
	type group struct {
		to        int
		fromProbe domain.ProbeID
	}
	closer := func(to, x, y int) bool { // x が y より to に近いか
		tx, ty := events[x].Time, events[y].Time
		if !tx.Equal(ty) {
			return tx.After(ty)
		}
		bx, by := x < to, y < to
		if bx != by {
			return bx
		}
		return max(x-to, to-x) < max(y-to, to-y)
	}
	best := map[group]int{}
	var out []domain.ObservationLink
	for i, l := range links {
		if events[l.From].Component != events[l.To].Component {
			out = append(out, l)
			continue
		}
		g := group{l.To, events[l.From].Probe}
		if j, ok := best[g]; !ok || closer(l.To, l.From, links[j].From) {
			best[g] = i
		}
	}
	for _, i := range best {
		out = append(out, links[i])
	}
	return out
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
	sep := ep.Sep
	if sep == "" {
		sep = valueSep
	}
	v := strings.Join(parts, sep)
	if r.def.SameComponent {
		v = string(e.Component) + "/" + v
	}
	return v
}

func (r Rule) key(v string) domain.CorrelationKey {
	return domain.CorrelationKey{Kind: r.def.Kind, Value: v}
}

// stepEvents は、観測を同じ添字のイベントの並びにする。イベントでない観測（アクセスなど）はゼロ値のイベントにする。
// ゼロ値のイベントは観測する箇所を持たず、New が端に観測する箇所を求めるので、どの端の値も作らない（value が空を
// 返す）。goroutine の ID も持たないので、同じ goroutine の次のイベントにもならない。
func stepEvents(obs []domain.Observation) []domain.Event {
	out := make([]domain.Event, len(obs))
	for i, o := range obs {
		if o.Event != nil {
			out[i] = *o.Event
		}
	}
	return out
}

// Keys は port.CorrelationRule を満たす。定義の端のうち、イベントの観測する箇所に合うものから値を作る。
// イベントでない観測には何も返さない。
func (r Rule) Keys(o domain.Observation) []domain.CorrelationKey {
	if o.Event == nil {
		return nil
	}
	e := *o.Event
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
// ものの値を根拠にする。両端がイベントのときだけ結ぶ。
func (r Rule) Link(fromObs, toObs domain.Observation) ([]domain.CorrelationKey, bool) {
	if fromObs.Event == nil || toObs.Event == nil {
		return nil, false
	}
	from, to := *fromObs.Event, *toObs.Event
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

// Merges は port.CorrelationRule を満たす。obs は観測した順に並んでいるとみなし、イベントの変種だけを見る。Add の端のイベントを値ごとに
// 集め、同じ値の Drain の端のイベントが来たら、それまでの組を閉じる。2つ以上のイベントを含む組だけを返す。
// 組は、組の最初のイベントが現れた順に並べる。
func (r Rule) Merges(obs []domain.Observation) []domain.ObservationGroup {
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
	var out []domain.ObservationGroup
	closeGroup := func(v string) {
		if len(open[v]) >= 2 {
			out = append(out, domain.ObservationGroup{Indices: open[v], Key: r.key(v)})
		}
		delete(open, v)
	}
	for i, e := range stepEvents(obs) {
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
	slices.SortFunc(out, func(a, b domain.ObservationGroup) int { return a.Indices[0] - b.Indices[0] })
	return out
}
