package usecase

import (
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// narrow は、docs/decisions/0016-trace-filtering.md の決まり（案B）で、result を送信したデータに関係する処理に絞る。
// ids[i] は記録した観測（ステップかアクセス）の ID、objects[i] はその観測が指すオブジェクト（アクセスには空）、lost[i] は
// それが捨てたイベントの知らせか、access[i] はアクセスか（どれも correlate と同じ並び）。アクセスはオブジェクトを指さない
// ので、関連付けでたどれたときか、5 のときだけ関係するものになる。
//
//  1. 送信したオブジェクト（名前空間と名前）を指すステップを起点に、関連付けとまとまりで（向きを問わず）たどれる
//     ステップを関係するものとする。
//  2. たどれないステップでも、関係するオブジェクトを指すものは関係するものとし、「関連付けられなかった処理」
//     （Uncorrelated）に入れる。関係するオブジェクトは、送信したオブジェクト、たどれたステップが指すオブジェクト、
//     持ち主の UID が関係するオブジェクトの UID のもの、名前が「関係するオブジェクトの名前-」で始まり名前空間が同じもの。
//     2で関係するとしたオブジェクトからも、さらに広げる（Deployment から ReplicaSet、Pod へ）。
//  3. 捨てたイベントのステップは、関係するかが分からないので Uncorrelated に残す。
//  4. 残りを関係しないステップ（Unrelated）にし、Uncorrelated から外す。関連付けとまとまりは、元のデータとして残す。
//  5. 2 で関係するとしたステップに関連付けでつながるアクセスも、関係するもの（たどれたもの）にする。関係する Pod の
//     status の更新につながったアクセス（届いた先がその Pod）が、これに当たる（docs/decisions/0030-service-access-events.md）。
//     アクセスからさらに先へは広げない。
//
// 送信したオブジェクトの名前が空なら絞らない。kubectl で送る前に始めた記録では、呼び出す側が startObject で
// 起点を決めてから渡す。
func narrow(object domain.SubmittedObject, lost, access []bool, ids []domain.StepID, objects [][]domain.ObjectRef, result domain.TraceResult) domain.TraceResult {
	if object.Name == "" {
		return result
	}
	index := make(map[domain.StepID]int, len(ids))
	for i, id := range ids {
		index[id] = i
	}
	adj := adjacency(index, result)
	reached := reach(object, lost, objects, adj)

	rel := newRelatedObjects(object)
	for i, ok := range reached {
		if ok {
			rel.addAll(objects[i])
		}
	}
	kept := slices.Clone(reached)
	for changed := true; changed; {
		changed = false
		for i := range ids {
			if kept[i] || lost[i] || !rel.anyRelated(objects[i]) {
				continue
			}
			kept[i] = true
			rel.addAll(objects[i])
			changed = true
		}
	}

	reached = reachAccesses(access, reached, kept, adj)

	out := result
	out.Uncorrelated, out.Unrelated = nil, nil
	for i, id := range ids {
		switch {
		case reached[i] && !slices.Contains(result.Uncorrelated, id):
			// たどれたステップは関連付けかまとまりに入っている。
		case reached[i] || kept[i] || lost[i]:
			out.Uncorrelated = append(out.Uncorrelated, id)
		default:
			out.Unrelated = append(out.Unrelated, id)
		}
	}
	return out
}

// reachAccesses は、関係するステップ（reached か kept）に adj でつながるアクセスを、たどれたものにした reached を返す
// （narrow の 5）。reached は変えない。
func reachAccesses(access, reached, kept []bool, adj map[int][]int) []bool {
	out := slices.Clone(reached)
	for i, isAccess := range access {
		if !isAccess || out[i] {
			continue
		}
		out[i] = slices.ContainsFunc(adj[i], func(j int) bool { return !access[j] && (reached[j] || kept[j]) })
	}
	return out
}

// startObject は、絞る起点にするオブジェクトを返す。送信したオブジェクト object の名前が分かればそれを、
// 分からなければ（kubectl で送る前に始めた記録）、記録の中で最初に作られたオブジェクトを返す（0016）。
// 最初は Time のいちばん早いイベントで、同じ時刻なら events の前のほう。作られたオブジェクトがなければ object を
// そのまま返す（narrow は絞らない）。created は port.ObjectIdentifier.Created。
func startObject(object domain.SubmittedObject, events []domain.Event, created func(domain.Event) (domain.ObjectRef, bool)) domain.SubmittedObject {
	if object.Name != "" {
		return object
	}
	first := -1
	var ref domain.ObjectRef
	for i := range events {
		if first >= 0 && !events[i].Time.Before(events[first].Time) {
			continue
		}
		if o, ok := created(events[i]); ok && o.Name != "" {
			first, ref = i, o
		}
	}
	if first < 0 {
		return object
	}
	return domain.SubmittedObject{Namespace: ref.Namespace, Name: ref.Name}
}

// adjacency は、関連付けとまとまりで結ばれたステップの添字を、向きを問わずに返す。
func adjacency(index map[domain.StepID]int, result domain.TraceResult) map[int][]int {
	adj := map[int][]int{}
	join := func(a, b domain.StepID) {
		i, ok1 := index[a]
		j, ok2 := index[b]
		if ok1 && ok2 && i != j {
			adj[i] = append(adj[i], j)
			adj[j] = append(adj[j], i)
		}
	}
	for _, l := range result.Links {
		join(l.From, l.To)
	}
	for _, m := range result.Merges {
		for _, s := range m.Steps[1:] {
			join(m.Steps[0], s)
		}
	}
	return adj
}

// reach は、送信したオブジェクトを指すステップから adj でたどれるステップにマークを付けて返す。
func reach(object domain.SubmittedObject, lost []bool, objects [][]domain.ObjectRef, adj map[int][]int) []bool {
	reached := make([]bool, len(lost))
	var queue []int
	for i := range lost {
		if lost[i] {
			continue
		}
		if slices.ContainsFunc(objects[i], func(o domain.ObjectRef) bool {
			return o.Name == object.Name && o.Namespace == object.Namespace
		}) {
			reached[i] = true
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		for _, j := range adj[i] {
			if !reached[j] {
				reached[j] = true
				queue = append(queue, j)
			}
		}
	}
	return reached
}

// relatedObjects は関係するオブジェクトの集まり。
type relatedObjects struct {
	names map[namespacedName]bool
	uids  map[string]bool
}

type namespacedName struct{ namespace, name string }

func newRelatedObjects(object domain.SubmittedObject) *relatedObjects {
	return &relatedObjects{
		names: map[namespacedName]bool{{object.Namespace, object.Name}: true},
		uids:  map[string]bool{},
	}
}

func (r *relatedObjects) addAll(objects []domain.ObjectRef) {
	for _, o := range objects {
		if o.Name != "" {
			r.names[namespacedName{o.Namespace, o.Name}] = true
		}
		if o.UID != "" {
			r.uids[o.UID] = true
		}
	}
}

func (r *relatedObjects) anyRelated(objects []domain.ObjectRef) bool {
	return slices.ContainsFunc(objects, r.related)
}

// related は、o が関係するオブジェクトか（同じ名前、同じ UID、持ち主の UID が関係する、名前が関係するものの子）を返す。
func (r *relatedObjects) related(o domain.ObjectRef) bool {
	if (o.UID != "" && r.uids[o.UID]) || (o.OwnerUID != "" && r.uids[o.OwnerUID]) {
		return true
	}
	if o.Name == "" {
		return false
	}
	if r.names[namespacedName{o.Namespace, o.Name}] {
		return true
	}
	for n := range r.names {
		if n.namespace == o.Namespace && n.name != "" && strings.HasPrefix(o.Name, n.name+"-") {
			return true
		}
	}
	return false
}
