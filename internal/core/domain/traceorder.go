package domain

import (
	"cmp"
	"slices"
	"time"
)

// InFlowOrder は、ステップを処理の流れの順に並べたトレースを返す。保存先はステップを届いた順に持つが、イベントはコンポーネント
// ごとに別のストリームで届くので、コンポーネントをまたぐと、届いた順は処理が起きた順と違うことがある。t は変えない。
//
// 並びは観測した時刻の順で、関連付け（Links）の元は、先より前に置く。関数の戻りで観測するステップ（kube-apiserver の etcd への
// 書き込みなど）は、その処理から始まったステップ（etcd の保存など）より時刻が後になるので、時刻だけではストリームが逆に見えるため。
// 同じ時刻のものは、届いた順を保つ。時刻のないステップは、届いた順で前にあるステップの時刻とみなす。
//
// 関連付けがまだない記録の途中と、起動の記録（TraceHeader.Startup）は、時刻の順だけで並べる。
func (t Trace) InFlowOrder() Trace {
	order := newStepOrder(t.Steps)
	if t.Result != nil && len(t.Header.Startup) == 0 {
		order.follow(t.Steps, t.Result.Links)
	}
	index := make([]int, len(t.Steps))
	for i := range index {
		index[i] = i
	}
	slices.SortStableFunc(index, order.compare)
	out := t
	out.Steps = make([]Step, len(index))
	for i, at := range index {
		out.Steps[i] = t.Steps[at]
	}
	return out
}

// stepOrder は、ステップの並びを決める値。どれも、並べる前のステップの添字で引く。
type stepOrder struct {
	// observed は、観測した時刻。
	observed []time.Time
	// placed は、並べるときに使う時刻。関連付けをたどった先のどれよりも後にならない。
	placed []time.Time
	// rank は、関連付けの元をたどれる数の最大。placed が同じとき、元を先に置くのに使う。
	rank []int
}

func newStepOrder(steps []Step) stepOrder {
	observed := make([]time.Time, len(steps))
	var last time.Time
	for i, s := range steps {
		if !s.Time.IsZero() {
			last = s.Time
		}
		observed[i] = last
	}
	return stepOrder{observed: observed, placed: slices.Clone(observed), rank: make([]int, len(steps))}
}

func (o stepOrder) compare(a, b int) int {
	return cmp.Or(o.placed[a].Compare(o.placed[b]), cmp.Compare(o.rank[a], o.rank[b]), o.observed[a].Compare(o.observed[b]))
}

// follow は、links の元が先より前に来るように、placed と rank を決める。関連付けが輪になっていれば、輪を閉じる関連付けを無視する。
func (o stepOrder) follow(steps []Step, links []Link) {
	next, prev := stepEdges(steps, links)
	visit(next, func(i, to int) {
		if o.placed[to].Before(o.placed[i]) {
			o.placed[i] = o.placed[to]
		}
	})
	visit(prev, func(i, from int) { o.rank[i] = max(o.rank[i], o.rank[from]+1) })
}

// stepEdges は、関連付けの先（next）と元（prev）を、ステップの添字で返す。トレースのステップでないものを指す関連付けは除く。
//
// 処理を受け取ったステップ r（etcd の受信など）は、値が一致せず、要求したステップ w に関連付けられないことがある。r の関連付けが、
// 同じコンポーネントの1つの先 d（etcd の応答など）だけで、d がほかのコンポーネントの w にも関連付いていれば、r は w の要求で
// 始まったとみて、w から r への線を足す。
func stepEdges(steps []Step, links []Link) (next, prev [][]int) {
	index := make(map[StepID]int, len(steps))
	for i, s := range steps {
		index[s.ID] = i
	}
	next, prev = make([][]int, len(steps)), make([][]int, len(steps))
	for _, l := range links {
		from, ok1 := index[l.From]
		to, ok2 := index[l.To]
		if ok1 && ok2 && from != to {
			next[from] = append(next[from], to)
			prev[to] = append(prev[to], from)
		}
	}
	type edge struct{ from, to int }
	var received []edge
	for r := range steps {
		if len(prev[r]) > 0 || len(next[r]) != 1 || steps[next[r][0]].Component != steps[r].Component {
			continue
		}
		for _, w := range prev[next[r][0]] {
			if steps[w].Component != steps[r].Component {
				received = append(received, edge{from: w, to: r})
			}
		}
	}
	for _, e := range received {
		next[e.from] = append(next[e.from], e.to)
		prev[e.to] = append(prev[e.to], e.from)
	}
	return next, prev
}

// visit は、edges をたどれる先から順に、点 i とその先 to の組ごとに use(i, to) を呼ぶ。use(i, to) を呼ぶときには、to から先の
// 組はすべて呼び終えている。輪を閉じる組では呼ばない。
func visit(edges [][]int, use func(i, to int)) {
	const (
		visiting = iota + 1
		done
	)
	state := make([]int, len(edges))
	var walk func(i int)
	walk = func(i int) {
		state[i] = visiting
		for _, to := range edges[i] {
			if state[to] == 0 {
				walk(to)
			}
			if state[to] == done {
				use(i, to)
			}
		}
		state[i] = done
	}
	for i := range edges {
		if state[i] == 0 {
			walk(i)
		}
	}
}
