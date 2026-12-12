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
//   - 関連付けの候補は、ルールごとに同じキーを持つイベントの組だけを Link で判定して作る（Link の根拠は両方のキーに
//     含まれる）。候補をルールの Select に渡し、返ったもののうち候補にあるものだけを関連付けにする。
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
		for _, l := range linksOf(rule, observedEvents) {
			from, to := observed[l.From], observed[l.To]
			result.Links = append(result.Links, domain.Link{From: ids[from], To: ids[to], Rule: rule.Name(), Basis: l.Basis})
			correlated[from], correlated[to] = true, true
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

// linksOf は、1つのルールでの関連付けを、From、To の順に返す。添字は events のもの。
func linksOf(rule port.CorrelationRule, events []domain.Event) []domain.EventLink {
	candidates := candidatesOf(rule, events)
	type pair struct{ from, to int }
	byPair := make(map[pair]domain.EventLink, len(candidates))
	for _, c := range candidates {
		byPair[pair{c.From, c.To}] = c
	}
	// Select が候補にない組や、根拠を変えた組を返しても、候補のとおりに使う。
	seen := map[pair]bool{}
	var out []domain.EventLink
	for _, l := range rule.Select(events, slices.Clone(candidates)) {
		p := pair{l.From, l.To}
		c, ok := byPair[p]
		if !ok || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, c)
	}
	slices.SortFunc(out, func(x, y domain.EventLink) int {
		return cmp.Or(cmp.Compare(x.From, y.From), cmp.Compare(x.To, y.To))
	})
	return out
}

// candidatesOf は、同じキーを持つイベントの組を Link で判定し、結べた組を From、To の順に返す。1つのキーを k 件の
// イベントが持つと Link を k×(k-1) 回呼ぶ。
func candidatesOf(rule port.CorrelationRule, events []domain.Event) []domain.EventLink {
	byKey := map[domain.CorrelationKey][]int{}
	var keyOrder []domain.CorrelationKey
	for i, e := range events {
		for _, k := range rule.Keys(e) {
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
	var out []domain.EventLink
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
					out = append(out, domain.EventLink{From: a, To: b, Basis: basis})
				}
			}
		}
	}
	slices.SortFunc(out, func(x, y domain.EventLink) int {
		return cmp.Or(cmp.Compare(x.From, y.From), cmp.Compare(x.To, y.To))
	})
	return out
}
