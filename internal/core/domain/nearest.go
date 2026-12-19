package domain

import "slices"

// NearestInComponent は、関連付けのうち from と to が同じコンポーネントのものを、from と to の観測する箇所の組ごとに、
// from より後で最も近い to の1件に絞る。to がアクセスのときは、アクセスを観測する箇所の1つとみなす。
// コンポーネントをまたぐ関連付けは、すべて残す。obs は観測した順に並んだ観測、links の From、To は obs の添字。
// 返す関連付けは links の部分集合で、links の順を保つ。
//
// 時刻が同じなら、並びで from の後にあるもの、その中で近いものを採る。同じプロセスの中の処理の前後を表すルールが
// CorrelationRule.Select から使う（workqueue の追加は直後の sync の1回に結び、後の sync には結ばない）。
func NearestInComponent(obs []Observation, links []ObservationLink) []ObservationLink {
	type point struct {
		probe  ProbeID
		access bool
	}
	pointOf := func(o Observation) point {
		if o.Event != nil {
			return point{probe: o.Event.Probe}
		}
		return point{access: o.Access != nil}
	}
	type group struct {
		from int
		to   point
	}
	inRange := func(i int) bool { return i >= 0 && i < len(obs) }
	closer := func(from, x, y int) bool { // x が y より from に近いか
		tx, ty := obs[x].Time(), obs[y].Time()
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
		if obs[l.From].Component() != obs[l.To].Component() {
			keep[i] = true
			continue
		}
		g := group{l.From, pointOf(obs[l.To])}
		if j, ok := best[g]; !ok || closer(l.From, l.To, links[j].To) {
			best[g] = i
		}
	}
	for _, i := range best {
		keep[i] = true
	}
	out := make([]ObservationLink, 0, len(links))
	for i, l := range links {
		if keep[i] {
			out = append(out, ObservationLink{From: l.From, To: l.To, Basis: slices.Clone(l.Basis)})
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
