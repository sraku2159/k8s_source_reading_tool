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
	// Groups は要るステップがいくつのまとまりに分かれたか（案A で使う。1 なら1つにつながった）。
	Groups int
	// Shape はトレースの形。ステップの種類と数を並べた文字列。
	Shape string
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

// finish は、トレースに入ったステップから Covered、Foreign、Shape を数える。
// kind はイベントを要るステップの種類に写す（要るステップでなければ ""）。
func finish(t *Trace, evs map[int]event.Event, kind func(event.Event) string) {
	sort.Ints(t.Steps)
	got := map[string]int{}
	shape := map[string]int{}
	for _, s := range t.Steps {
		ev := evs[s]
		if o := Owner(ev); o != "?" && o != t.Sent.Name {
			t.Foreign++
			continue
		}
		if k := kind(ev); k != "" {
			got[k]++
		}
		shape[ev.Point]++
	}
	for k, n := range RequiredSteps {
		t.Covered += min(got[k], n)
	}
	names := make([]string, 0, len(shape))
	for p := range shape {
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
		b.WriteString(strconv.Itoa(shape[p]))
	}
	t.Shape = b.String()
}

func index(evs []event.Event) map[int]event.Event {
	m := make(map[int]event.Event, len(evs))
	for _, ev := range evs {
		m[ev.Seq] = ev
	}
	return m
}
