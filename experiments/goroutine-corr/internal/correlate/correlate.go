// Package correlate は、tracer の記録から送信ごとのトレースを組み立て、案ごとの関連付けの結果を数える。
//
// 受入条件の「replicas: 3 の Deployment を送信する」のうち、kube-controller-manager の部分の
// 次の6つのステップを「要るステップ」として数える。
//
//   - 受信: Deployment の ADDED をハンドラが受け取る（1つ）
//   - 処理: Deployment controller の sync（1つ以上。1つと数える）
//   - ReplicaSet の POST（1つ）
//   - Pod の POST（3つ）
package correlate

import (
	"sort"
	"strconv"
	"strings"

	"kaidoku-dev/experiments/goroutine-corr/internal/event"
)

// 要るステップの種類。
const (
	StepReceive = "受信"
	StepSync    = "処理"
	StepRSPost  = "ReplicaSet の POST"
	StepPodPost = "Pod の POST"
)

// RequiredSteps は要るステップの種類ごとの数。
var RequiredSteps = map[string]int{StepReceive: 1, StepSync: 1, StepRSPost: 1, StepPodPost: 3}

// RequiredTotal は要るステップの合計。
const RequiredTotal = 6

// Namespace は送信に使う名前空間。ほかの名前空間のステップは関係のない処理として数える。
const Namespace = "corr"

// Sent は kubectl で送信した Deployment と、POST のレスポンスの UID と resourceVersion。
type Sent struct {
	Name string
	UID  string
	RV   string
}

// Link はステップどうしの関連付け1つ。From が 0 のときは送信（kubectl の POST のレスポンス）から。
type Link struct {
	From, To int
	// Kind は根拠になった値の種類。Value はその値。
	Kind  string
	Value string
}

// Trace は送信1つに対して組み立てたトレース。
type Trace struct {
	Sent  Sent
	Steps []int // トレースに入ったイベントの seq（昇順）
	Links []Link
	// Covered は要るステップのうちトレースに入った数（RequiredSteps で上限を切る）。
	Covered int
	// Foreign はトレースに入ったステップのうち、ほかの送信のものか関係のない処理のものの数。
	Foreign int
	// Groups は、要るステップの種類（受信、処理、ReplicaSet の POST、Pod の POST）を1つでも含むまとまりの数
	// （案A で使う。案B と案C は1）。繰り返しの sync のまとまりも数えるので、要るステップ6つを集めるのに
	// 要るまとまりの数より大きくなる。
	Groups int
	// NeededGroups は、要るステップ6つを集めるのに要るまとまりの数（案A で使う。1 なら1つにつながった）。
	// まとまりを最初のステップの順に見て、要るステップの数を増やしたものだけを数える。
	NeededGroups int
	// RequiredExact は、トレースに入った要るステップの数が、送信で決まる数（受信 1、処理 1以上、
	// ReplicaSet の POST 1、Pod の POST 3）とちょうど一致したか。ほかの送信のステップも数える。
	RequiredExact bool
	// Shape は受入条件の言葉「同じ形のトレース」の定義（コンポーネントとステップの種類の並び）に従った形。
	// トレースに入ったステップの種類を、観測した順に並べる。この実験のステップはすべて
	// kube-controller-manager のものなので、コンポーネントは並びに入れない。数と順序の両方を比べる。
	Shape string
	// Counts はステップの種類ごとの数（順序を除いた形）。数が違えば Shape も違う。
	Counts string
	// NormShape は提案する形の定義で、要件の定義ではない。ステップの種類（StepLabel）ごとの数を比べ、
	// sync の繰り返しと workqueue の中の処理（repeatKinds）だけは数を比べずに「1回以上」にまとめる。
	NormShape string
	// NormSeq は NormShape の種類を観測した順に並べたもの（repeatKinds は最初の1回だけ）。並びで比べるか
	// 集合で比べるかを決めるために数える。
	NormSeq string
}

// Owner は、イベントがどの送信のものかを、変数に入った名前とキーから決める（採点用の正解）。
// 名前は「送信の名前-ハッシュ-乱数」の形なので、最初の "-" の前を送信の名前とする。
// 送信用の名前空間の外のものは ""、分からないものは "?" を返す。
func Owner(ev event.Event) string {
	for k, v := range ev.Vars {
		if strings.HasSuffix(k, "Namespace") || k == "namespace" || k == "r.namespace" {
			if v != "" && v != Namespace {
				return ""
			}
		}
	}
	for _, k := range []string{"key", "item"} {
		if v, ok := ev.Vars[k]; ok {
			ns, name, ok := strings.Cut(v, "/")
			if !ok || ns != Namespace {
				return ""
			}
			return prefix(name)
		}
	}
	keys := make([]string, 0, len(ev.Vars))
	for k := range ev.Vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.HasSuffix(k, ".Name") || strings.HasSuffix(k, ".GenerateName") || k == "r.resourceName" {
			if v := ev.Vars[k]; v != "" && !strings.HasPrefix(v, "unreadable") {
				return prefix(v)
			}
		}
	}
	return "?"
}

func prefix(name string) string {
	p, _, _ := strings.Cut(name, "-")
	return p
}

// v は、名前の末尾が suffix の変数の値を返す（例: ".ObjectMeta.UID"）。
func v(ev event.Event, suffix string) string {
	for k, val := range ev.Vars {
		// updateDeployment の変更の前の版（oldD）は、変更の後の版（curD）と取り違えないよう除く。
		if strings.HasSuffix(k, suffix) && !strings.HasPrefix(k, "oldD.") {
			return val
		}
	}
	return ""
}

// repeatKinds は、提案する形の定義（NormShape）で、数を比べずに「1回以上」にまとめるステップの種類。
// Deployment controller と ReplicaSet controller の sync の繰り返し（sync の入口と戻り、sync が読んだ
// オブジェクト、sync の中の status の更新と、その更新を受けた Deployment のハンドラ）と、workqueue の
// 中の処理（enqueue と Add の分岐）である。これ以外の種類（受信、ReplicaSet と Pod のハンドラ、
// ReplicaSet と Pod の POST など、送信で数が決まるもの）は数を比べる。
var repeatKinds = map[string]bool{
	"dcSync": true, "dcSyncGot": true, "dcSyncEnd": true,
	"rscSync": true, "rscSyncGot": true, "rscSyncEnd": true,
	"wroteAt[replicasets]":           true, // syncReplicaSet の status の更新のあとの WroteAt
	"restDo[PUT deployments/status]": true,
	"restDo[PUT replicasets/status]": true,
	// sync が書いた Deployment の status の更新を受けたハンドラ。利用者の spec の変更（scale など）も
	// 同じ種類になるので、まとめるとその回数も比べなくなる。
	"dcUpdateDeployment": true,
	"dcEnqueue":          true,
	"qAdd":               true, "qMerged": true, "qTouch": true, "qInsert": true, "qPushed": true, "qRequeue": true,
}

// StepLabel は、形を比べるときのステップの種類の名前。WroteAt と REST のリクエストは、資源と動詞で分ける。
func StepLabel(ev event.Event) string {
	switch ev.Point {
	case "wroteAt":
		return "wroteAt[" + ev.Vars["resource.Resource"] + "]"
	case "restDo":
		r := ev.Vars["r.resource"]
		if sub := ev.Vars["r.subresource"]; sub != "" {
			r += "/" + sub
		}
		return "restDo[" + ev.Vars["r.verb"] + " " + r + "]"
	}
	return ev.Point
}

// finish は、トレースに入ったステップと関連付けから Covered、Foreign、RequiredExact と形を数える。
// kind はイベントを要るステップの種類に写す（要るステップでなければ ""）。
// Covered はその送信のステップだけを数え、形と RequiredExact はトレースに入ったすべてのステップ
// （ほかの送信のステップを含む）で数える。形は、画面に出るトレースの形だからである。
func finish(t *Trace, evs map[int]event.Event, kind func(event.Event) string) {
	sort.Ints(t.Steps)
	own := map[string]int{}
	all := map[string]int{}
	counts := map[string]int{}
	norm := map[string]int{}
	var seq, normSeq []string
	for _, s := range t.Steps {
		ev := evs[s]
		k := kind(ev)
		if k != "" {
			all[k]++
		}
		if o := Owner(ev); o != "?" && o != t.Sent.Name {
			t.Foreign++
		} else if k != "" {
			own[k]++
		}
		counts[ev.Point]++
		seq = append(seq, ev.Point)
		l := StepLabel(ev)
		norm[l]++
		if !repeatKinds[l] || norm[l] == 1 {
			normSeq = append(normSeq, l)
		}
	}
	for k, n := range RequiredSteps {
		t.Covered += min(own[k], n)
	}
	t.RequiredExact = all[StepReceive] == 1 && all[StepSync] >= 1 && all[StepRSPost] == 1 && all[StepPodPost] == 3
	t.Shape = strings.Join(seq, " ")
	t.Counts = countString(counts, nil)
	t.NormShape = countString(norm, repeatKinds)
	t.NormSeq = strings.Join(normSeq, " ")
}

// countString は「種類=数」を種類の名前の順に並べる。collapse に入る種類は数の代わりに "+"（1回以上）にする。
func countString(m map[string]int, collapse map[string]bool) string {
	names := make([]string, 0, len(m))
	for p := range m {
		names = append(names, p)
	}
	sort.Strings(names)
	var b strings.Builder
	for i, p := range names {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString(p)
		b.WriteString("=")
		if collapse[p] {
			b.WriteString("+")
		} else {
			b.WriteString(strconv.Itoa(m[p]))
		}
	}
	return b.String()
}

func index(evs []event.Event) map[int]event.Event {
	m := make(map[int]event.Event, len(evs))
	for _, ev := range evs {
		m[ev.Seq] = ev
	}
	return m
}
