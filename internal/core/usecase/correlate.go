package usecase

import (
	"cmp"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// correlate は、記録した観測（ステップとアクセスの ID と同じ順）から、観測どうしの関連付け、まとまり、関連付けられ
// なかったステップを計算する。ids[i] は obs[i] のステップかアクセスの ID。
//
//   - 捨てたイベントの知らせ（domain.Event.Lost）と、変種を1つだけ持たない観測はルールに渡さず、関連付けられなかった
//     ものにする。
//   - 関連付けの候補は、ルールごとに同じキーを持つ観測の組だけを Link で判定して作る（Link の根拠は両方のキーに
//     含まれる）。候補をルールの Select に渡し、返ったもののうち候補にあるものだけを関連付けにする。
//   - まとまりは、ルールごとに Merges で求める。
//   - 関連付けにもまとまりにも入らないものを、関連付けられなかったものにする。
func correlate(rules []port.CorrelationRule, obs []domain.Observation, ids []domain.StepID) domain.TraceResult {
	var observed []int // ルールに渡す観測の添字
	for i, o := range obs {
		if passedToRules(o) {
			observed = append(observed, i)
		}
	}
	toRules := make([]domain.Observation, len(observed))
	for j, i := range observed {
		toRules[j] = obs[i]
	}

	var result domain.TraceResult
	correlated := make([]bool, len(obs))
	for _, rule := range rules {
		for _, l := range linksOf(rule, toRules) {
			from, to := observed[l.From], observed[l.To]
			result.Links = append(result.Links, domain.Link{From: ids[from], To: ids[to], Rule: rule.Name(), Basis: l.Basis})
			correlated[from], correlated[to] = true, true
		}
		for _, g := range rule.Merges(toRules) {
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
	for i := range obs {
		if !correlated[i] {
			result.Uncorrelated = append(result.Uncorrelated, ids[i])
		}
	}
	return result
}

// passedToRules は、観測をルールに渡すかを返す。変種を1つだけ持ち、捨てたイベントの知らせでないものを渡す。
func passedToRules(o domain.Observation) bool {
	return o.Validate() == nil && (o.Event == nil || o.Event.Lost == 0)
}

// observationsOf は、記録したイベントを、同じ順の観測にする。
func observationsOf(events []domain.Event) []domain.Observation {
	out := make([]domain.Observation, len(events))
	for i, e := range events {
		out[i] = domain.ObservedEvent(e)
	}
	return out
}

// linksOf は、1つのルールでの関連付けを、From、To の順に返す。添字は obs のもの。
func linksOf(rule port.CorrelationRule, obs []domain.Observation) []domain.ObservationLink {
	candidates := candidatesOf(rule, obs)
	type pair struct{ from, to int }
	byPair := make(map[pair]domain.ObservationLink, len(candidates))
	for _, c := range candidates {
		byPair[pair{c.From, c.To}] = c
	}
	// Select が候補にない組や、根拠を変えた組を返しても、候補のとおりに使う。
	seen := map[pair]bool{}
	var out []domain.ObservationLink
	for _, l := range rule.Select(obs, slices.Clone(candidates)) {
		p := pair{l.From, l.To}
		c, ok := byPair[p]
		if !ok || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, c)
	}
	slices.SortFunc(out, func(x, y domain.ObservationLink) int {
		return cmp.Or(cmp.Compare(x.From, y.From), cmp.Compare(x.To, y.To))
	})
	return out
}

// candidatesOf は、同じキーを持つ観測の組を Link で判定し、結べた組を From、To の順に返す。1つのキーを k 件の
// 観測が持つと Link を k×(k-1) 回呼ぶ。
func candidatesOf(rule port.CorrelationRule, obs []domain.Observation) []domain.ObservationLink {
	byKey := map[domain.CorrelationKey][]int{}
	var keyOrder []domain.CorrelationKey
	for i, o := range obs {
		for _, k := range rule.Keys(o) {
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
	var out []domain.ObservationLink
	for _, k := range keyOrder {
		members := byKey[k]
		for _, a := range members {
			for _, b := range members {
				p := pair{a, b}
				if a == b || tried[p] {
					continue
				}
				tried[p] = true
				if basis, ok := rule.Link(obs[a], obs[b]); ok && len(basis) > 0 {
					out = append(out, domain.ObservationLink{From: a, To: b, Basis: basis})
				}
			}
		}
	}
	slices.SortFunc(out, func(x, y domain.ObservationLink) int {
		return cmp.Or(cmp.Compare(x.From, y.From), cmp.Compare(x.To, y.To))
	})
	return out
}
