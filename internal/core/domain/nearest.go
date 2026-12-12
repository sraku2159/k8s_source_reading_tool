package domain

import "slices"

// NearestInComponent は、関連付けのうち from と to が同じコンポーネントのものを、from と to の観測する箇所の組ごとに、
// from より後で最も近い to の1件に絞る。コンポーネントをまたぐ関連付けは、すべて残す。events は観測した順に並んだ
// イベント、links の From、To は events の添字。返す関連付けは links の部分集合で、links の順を保つ。
//
// 時刻が同じなら、並びで from の後にあるもの、その中で近いものを採る。同じプロセスの中の処理の前後を表すルールが
// CorrelationRule.Select から使う（workqueue の追加は直後の sync の1回に結び、後の sync には結ばない）。
func NearestInComponent(events []Event, links []EventLink) []EventLink {
	type group struct {
		from    int
		toProbe ProbeID
	}
	inRange := func(i int) bool { return i >= 0 && i < len(events) }
	closer := func(from, x, y int) bool { // x が y より from に近いか
		tx, ty := events[x].Time, events[y].Time
		if !tx.Equal(ty) {
			return tx.Before(ty)
		}
		ax, ay := x > from, y > from
		if ax != ay {
			return ax
		}
		return abs(x-from) < abs(y-from)
	}
	best := map[group]int{} // links の添字
	keep := make([]bool, len(links))
	for i, l := range links {
		if !inRange(l.From) || !inRange(l.To) {
			continue
		}
		if events[l.From].Component != events[l.To].Component {
			keep[i] = true
			continue
		}
		g := group{l.From, events[l.To].Probe}
		if j, ok := best[g]; !ok || closer(l.From, l.To, links[j].To) {
			best[g] = i
		}
	}
	for _, i := range best {
		keep[i] = true
	}
	out := make([]EventLink, 0, len(links))
	for i, l := range links {
		if keep[i] {
			out = append(out, EventLink{From: l.From, To: l.To, Basis: slices.Clone(l.Basis)})
		}
	}
	return out
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
