package correlate

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// トレースの形。受入条件の言葉「同じ形のトレース」は「コンポーネントとステップの種類の並びが一致するトレース」で、
// トレースは送信1つ（Deployment 1つ）につき1つである（docs/requirements.md）。この実験は Pod ごとにトレースを
// 組み立てるので、形は Deployment 1つの Pod のトレースの組から作る。

// Shape は Pod 1つのトレースのステップの名前の並び（表示用）。
func Shape(tr Trace) string {
	var parts []string
	for _, s := range tr.Steps {
		parts = append(parts, s.Label)
	}
	return strings.Join(parts, " > ")
}

// Kind はステップの種類（コンポーネントとステップの名前）。監査ログのステップは kube-apiserver、
// tracepoint とログの行は kube-scheduler のものである。
func Kind(s Step) string {
	if s.Audit != nil {
		return "kube-apiserver/" + s.Label
	}
	return "kube-scheduler/" + s.Label
}

// position は、並べる位置を返す。tracepoint のステップは、byStop が false なら記録の順（Seq）、true なら
// Delve の停止の番号を返す。ログのステップは行の順を返す。
func position(s Step, byStop bool) (int, bool) {
	switch {
	case s.Event != nil && byStop:
		return s.Event.Stop, true
	case s.Event != nil:
		return s.Event.Seq, true
	case s.Line != nil:
		return s.Line.No, true
	}
	return 0, false
}

// Sequence は、Deployment 1つの Pod のトレースのステップを観測した順に並べ、ステップの種類と、
// 各ステップの Pod の番号（並びに初めて現れた順、0から）を返す。
//
// tracepoint のステップは記録の順（Seq）、ログのステップは行の順に並べる。Delve の同じ回の停止で観測した
// ステップどうしの前後は分からないが、ここでは tracer が記録した順をそのまま使う（その揺れを除いた並びは
// SequenceByStop）。監査ログのステップ（Pod の POST と binding の POST）は、Delve とログの時刻と比べられない
// （tracer の時刻は停止を受け取った時刻で、監査ログの時刻と前後が逆になった Pod があった）ので、Pod の POST は
// その Pod の最初のステップの直前に、binding の POST はそれを送ったステップ（関連付けの元）の直後に置く。
// このため、Pod の POST どうしの順序の揺れは並びに入らない。
func Sequence(ts []Trace) (kinds []string, pods []int) {
	return sequence(ts, false)
}

// SequenceByStop は Sequence と同じ並びを、tracepoint のステップは Delve の停止の番号の順に並べ、同じ回の停止の
// 中は種類の名前の順に並べ直して作る。同じ回の停止の中の前後（tracer の記録の順）の揺れを並びから除く。
// 監査ログのステップは、置く先のステップと同じ停止の前（Pod の POST）か後（binding の POST）に置く。
func SequenceByStop(ts []Trace) []string {
	kinds, _ := sequence(ts, true)
	return kinds
}

func sequence(ts []Trace, byStop bool) (kinds []string, pods []int) {
	type item struct {
		pos, sub, pod int
		kind, name    string
	}
	var items []item
	for pi, t := range ts {
		first := math.MaxInt
		for _, s := range t.Steps {
			if p, ok := position(s, byStop); ok && p < first {
				first = p
			}
		}
		for si, s := range t.Steps {
			it := item{pod: pi, kind: Kind(s)}
			if byStop {
				it.name = it.kind
			}
			if p, ok := position(s, byStop); ok {
				it.pos = p
			} else if si == 0 {
				it.pos, it.sub = first, -1
			} else {
				it.pos, it.sub = math.MaxInt, 1
				for _, l := range t.Links {
					if l.To != si {
						continue
					}
					if p, ok := position(t.Steps[l.From], byStop); ok {
						it.pos = p
					}
				}
			}
			items = append(items, it)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.pos != b.pos {
			return a.pos < b.pos
		}
		if a.sub != b.sub {
			return a.sub < b.sub
		}
		if a.name != b.name {
			return a.name < b.name
		}
		return a.pod < b.pod
	})
	number := map[int]int{}
	for _, it := range items {
		n, ok := number[it.pod]
		if !ok {
			n = len(number)
			number[it.pod] = n
		}
		kinds = append(kinds, it.kind)
		pods = append(pods, n)
	}
	return kinds, pods
}

// StopsWithSeveralPods は、Delve の1回の停止で、2つ以上の Pod のステップを観測した停止の数を返す。
// その停止の中の Pod どうしの前後は、tracer の記録の順でしか決まらない。
func StopsWithSeveralPods(ts []Trace) int {
	podsByStop := map[int]map[int]bool{}
	for pi, t := range ts {
		for _, s := range t.Steps {
			if s.Event == nil {
				continue
			}
			if podsByStop[s.Event.Stop] == nil {
				podsByStop[s.Event.Stop] = map[int]bool{}
			}
			podsByStop[s.Event.Stop][pi] = true
		}
	}
	n := 0
	for _, pods := range podsByStop {
		if len(pods) >= 2 {
			n++
		}
	}
	return n
}

// requiredKinds は、送信で数が決まる要るステップ（Pod ごとに1つ）の種類。受信と、binding の POST を送ったステップは、
// tracepoint（案A、案B、案C）とログ（案D）の両方の名前を挙げる。
var requiredKinds = [][]string{
	{LabelPodPOST},
	{PointRecv, MsgAddUnscheduled},
	{PointBind, MsgAttemptBind},
	{LabelBindingPOST},
}

// DeploymentShape は Deployment 1つ（送信1つ）のトレースの形。
type DeploymentShape struct {
	// Seq は受入条件の定義による形: コンポーネントとステップの種類を観測した順に並べたもの。どの Pod の
	// ステップかは比べない。
	Seq string
	// SeqByPod は Seq の種類に Pod の番号（並びに初めて現れた順）を付けたもの。Pod どうしのステップの
	// 入れ替わりも比べる。
	SeqByPod string
	// SeqByStop は、Seq の並びを、同じ回の停止の中は種類の名前の順に並べ直したもの（SequenceByStop）。
	SeqByStop string
	// PodSeqs は Pod ごとの並び（Shape）を名前の順に並べた組。Pod どうしの間の順序は比べない（参考。前の版の集計）。
	PodSeqs string
	// Counts は Issue #3 で提案した定義を kube-scheduler に合わせた形: Pod ごとに種類ごとの数を数え、
	// Pod の数え方の組を並べたもの。順序は比べない。名前だけを変えた送信で数が変わった種類はなかったので、
	// どの種類も数まで比べる（「1回以上」にまとめる種類はない）。
	Counts string
	// Complete は、送信で決まる数の Pod のトレースがあり、どれも受信から binding の POST までつながったこと。
	Complete bool
	// RequiredExact は、要るステップ（Pod の POST、受信、binding の POST を送ったステップ、binding の POST）の数が
	// どれも送信で決まる数（replicas）とちょうど一致したこと。
	RequiredExact bool
}

// incompletePrefix は、そろっていないトレースの形の頭に付ける。そろったトレースと必ず別の形になる。
const incompletePrefix = "未完了: "

// ShapeOf は Deployment 1つの Pod のトレースから形を作る。replicas は送信で決まる Pod の数。
// トレースがそろっていない（Pod が足りないか、つながっていない Pod がある）ときは、形の頭に「未完了: 」を付ける。
func ShapeOf(ts []Trace, replicas int) DeploymentShape {
	var sh DeploymentShape
	sh.Complete = len(ts) == replicas
	for _, t := range ts {
		if !t.Complete {
			sh.Complete = false
		}
	}

	kinds, pods := Sequence(ts)
	byPod := make([]string, len(kinds))
	for i, k := range kinds {
		byPod[i] = k + "#" + strconv.Itoa(pods[i])
	}
	sh.Seq = strings.Join(kinds, " > ")
	sh.SeqByPod = strings.Join(byPod, " > ")
	sh.SeqByStop = strings.Join(SequenceByStop(ts), " > ")
	var podSeqs []string
	for _, t := range ts {
		podSeqs = append(podSeqs, Shape(t))
	}
	sort.Strings(podSeqs)
	sh.PodSeqs = strings.Join(podSeqs, " | ")

	all := map[string]int{}
	var perPod []string
	for _, t := range ts {
		m := map[string]int{}
		for _, s := range t.Steps {
			m[Kind(s)]++
			all[s.Label]++
		}
		perPod = append(perPod, countString(m))
	}
	sort.Strings(perPod)
	sh.Counts = strings.Join(perPod, " | ")

	sh.RequiredExact = true
	for _, names := range requiredKinds {
		n := 0
		for _, name := range names {
			n += all[name]
		}
		if n != replicas {
			sh.RequiredExact = false
		}
	}

	if !sh.Complete {
		sh.Seq = incompletePrefix + sh.Seq
		sh.SeqByPod = incompletePrefix + sh.SeqByPod
		sh.SeqByStop = incompletePrefix + sh.SeqByStop
		sh.PodSeqs = incompletePrefix + sh.PodSeqs
		sh.Counts = incompletePrefix + sh.Counts
	}
	return sh
}

// countString は「種類=数」を種類の名前の順に並べる。
func countString(m map[string]int) string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for i, k := range names {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(strconv.Itoa(m[k]))
	}
	return b.String()
}
