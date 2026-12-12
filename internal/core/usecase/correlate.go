package usecase

import (
	"cmp"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// correlate は、記録したイベント（ステップと同じ順）から、ステップどうしの関連付け、まとまり、関連付けられなかった
// ステップを計算する。ids[i] は events[i] のステップの ID。
//
//   - 捨てたイベントの知らせ（domain.Event.Lost）はルールに渡さず、関連付けられなかったステップにする。
//   - 関連付けは、ルールごとに同じキーを持つイベントの組だけを Link で判定する（Link の根拠は両方のキーに含まれる）。
//   - Ordered のルールでは、from と to が同じコンポーネントの関連付けを、from と to の観測する箇所の組ごとに、
//     from より後で最も近い to の1件に絞る（port.CorrelationRule.Ordered）。
//   - まとまりは、ルールごとに Merges で求める。
//   - 関連付けにもまとまりにも入らないステップを、関連付けられなかったステップにする。
func correlate(rules []port.CorrelationRule, events []domain.Event, ids []domain.StepID) domain.TraceResult {
	var observed []int // ルールに渡すイベントの添字
	for i, e := range events {
		if e.Lost == 0 {
			observed = append(observed, i)
		}
	}
	observedEvents := make([]domain.Event, len(observed))
	for j, i := range observed {
		observedEvents[j] = events[i]
	}

	var result domain.TraceResult
	correlated := make([]bool, len(events))
	for _, rule := range rules {
		for _, l := range linksOf(rule, events, observed) {
			result.Links = append(result.Links, domain.Link{From: ids[l.from], To: ids[l.to], Rule: rule.Name(), Basis: l.basis})
			correlated[l.from], correlated[l.to] = true, true
		}
		for _, g := range rule.Merges(observedEvents) {
			var steps []domain.StepID
			idx := make([]int, 0, len(g.Indices))
			for _, j := range g.Indices {
				if j >= 0 && j < len(observed) && !slices.Contains(idx, observed[j]) {
					idx = append(idx, observed[j])
				}
			}
			if len(idx) < 2 {
				continue
			}
			slices.Sort(idx)
			for _, i := range idx {
				steps = append(steps, ids[i])
				correlated[i] = true
			}
			result.Merges = append(result.Merges, domain.MergeGroup{Steps: steps, Key: g.Key})
		}
	}
	for i := range events {
		if !correlated[i] {
			result.Uncorrelated = append(result.Uncorrelated, ids[i])
		}
	}
	return result
}

type link struct {
	from, to int
	basis    []domain.CorrelationKey
}

// linksOf は、1つのルールでの関連付けを、from、to の添字の順に返す。同じキーを持つイベントの組をすべて判定するので、
// 1つのキーを k 件のイベントが持つと Link を k×(k-1) 回呼ぶ。
func linksOf(rule port.CorrelationRule, events []domain.Event, observed []int) []link {
	// 同じキーを持つイベントの組だけが候補になる。
	byKey := map[domain.CorrelationKey][]int{}
	var keyOrder []domain.CorrelationKey
	for _, i := range observed {
		for _, k := range rule.Keys(events[i]) {
			if _, ok := byKey[k]; !ok {
				keyOrder = append(keyOrder, k)
			}
			if !slices.Contains(byKey[k], i) {
				byKey[k] = append(byKey[k], i)
			}
		}
	}
	type pair struct{ from, to int }
	tried := map[pair]bool{}
	var out []link
	for _, k := range keyOrder {
		members := byKey[k]
		for _, a := range members {
			for _, b := range members {
				p := pair{a, b}
				if a == b || tried[p] {
					continue
				}
				tried[p] = true
				if basis, ok := rule.Link(events[a], events[b]); ok && len(basis) > 0 {
					out = append(out, link{from: a, to: b, basis: basis})
				}
			}
		}
	}
	if rule.Ordered() {
		out = nearest(out, events)
	}
	slices.SortFunc(out, func(x, y link) int {
		return cmp.Or(cmp.Compare(x.from, y.from), cmp.Compare(x.to, y.to))
	})
	return out
}

// nearest は、同じコンポーネントの中の関連付けを、from と to の観測する箇所の組ごとに、from より後で最も近い to の
// 1件に絞る。時刻が同じなら、記録した順で from の後にあるもの、その中で近いものを採る。コンポーネントをまたぐ
// 関連付けは、すべて残す。
func nearest(links []link, events []domain.Event) []link {
	type group struct {
		from    int
		toProbe domain.ProbeID
	}
	best := map[group]int{} // links の添字
	var out []link
	closer := func(from, x, y int) bool { // x が y より from に近いか
		tx, ty := events[x].Time, events[y].Time
		if !tx.Equal(ty) {
			return tx.Before(ty)
		}
		ax, ay := x > from, y > from
		if ax != ay {
			return ax
		}
		return absInt(x-from) < absInt(y-from)
	}
	for i, l := range links {
		if events[l.from].Component != events[l.to].Component {
			out = append(out, l)
			continue
		}
		g := group{l.from, events[l.to].Probe}
		if j, ok := best[g]; !ok || closer(l.from, l.to, links[j].to) {
			best[g] = i
		}
	}
	for _, i := range best {
		out = append(out, links[i])
	}
	return out
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
