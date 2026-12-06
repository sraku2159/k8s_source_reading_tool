// Package correlate は、kube-scheduler の tracepoint の記録（案A、案B、案C）とログ（案D）を、
// 送信した Deployment から作られた Pod ごとのトレースにまとめる。
//
// 案A、案B、案C は同じ規則で結ぶ。どの tracepoint でも引数から Pod の UID を読み、同じ UID のステップを
// 記録の順に並べる。前後のステップで UID のほかにも一致する値（resourceVersion、QueuedPodInfo のポインタ、
// goroutine の ID）があれば、それを根拠として添える。案ごとに違うのは、置いた tracepoint（ステップの種類）だけである。
package correlate

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"kaidoku-dev/experiments/scheduler-queue/internal/audit"
	"kaidoku-dev/experiments/scheduler-queue/internal/event"
	"kaidoku-dev/experiments/scheduler-queue/internal/schedlog"
)

// 関連付けの根拠の種類。
const (
	KindUIDRV        = "UID と resourceVersion"
	KindUID          = "UID"
	KindUIDPointer   = "UID と QueuedPodInfo のポインタ"
	KindUIDGoroutine = "UID と goroutine"
	KindBindingUID   = "UID（Binding の metadata.uid）"
	KindName         = "namespace/name"
)

// 監査ログから作るステップの名前。
const (
	LabelPodPOST     = "Pod の POST"
	LabelBindingPOST = "binding の POST"
)

// tracepoint の名前（tracepoints/*.json の name）。
const (
	PointRecv          = "recvPod"
	PointBind          = "binderBind"
	PointPop           = "qPop"
	PointUpdate        = "qUpdate"
	PointMoveToActive  = "qMoveToActive"
	PointUnschedulable = "qUnschedulable"
	PointDone          = "qDone"
	PointScheduleOne   = "scheduleOnePod"
)

// kube-scheduler のログのメッセージ（案D）。
const (
	MsgAddUnscheduled = "Add event for unscheduled pod"
	MsgAttemptBind    = "Attempting to bind pod to node"
)

// bindingCycleStart は binding cycle の goroutine の最初の関数。v1.36.0 では schedule_one.go#L147 の go 文で起き、
// v1.37.0 では同じ go 文が141行目に移るので、行ではなく最初の関数で見分ける。
const bindingCycleStart = "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).runBindingCycle"

// Pod は送信した Deployment から作られた Pod 1つ。監査ログの Pod の POST のレスポンスから作る。
type Pod struct {
	Deployment string
	Namespace  string
	Name       string
	UID        string
	RV         string
	Created    audit.Entry
}

// Step はトレースの1つのステップ。Event、Line、Audit のどれか1つを持つ。
type Step struct {
	Label string
	Event *event.Event
	Line  *schedlog.Line
	Audit *audit.Entry
}

// Link はステップどうしの関連付けと、その根拠。
type Link struct {
	From, To int
	Kind     string
	Value    string
}

// Trace は Pod 1つのトレース。
type Trace struct {
	Pod   Pod
	Steps []Step
	Links []Link
	// Complete は、Pod の POST から受信、binding の POST を送ったステップ、binding の POST までがそろってつながったこと。
	Complete bool
	// Misattributed は、名前（採点にだけ使う）が Pod と違うステップの数。
	Misattributed int
	// UpdatesMerged は取り出し（qPop か scheduleOnePod）ごとに、キューにいる間に中身が置き換わった（qUpdate）回数。
	UpdatesMerged []int
	// SameStopLinks は、前後のステップが Delve の同じ回の停止で観測された関連付けの数（その2つの前後は分からない）。
	SameStopLinks int
}

// Result は案A、案B、案C の関連付けの結果。
type Result struct {
	Traces []Trace
	// Unrelated は、送信した Pod の UID を持たないイベント（ほかの Pod、UID を読めなかったもの）。
	Unrelated []event.Event
	// UnlinkedBindings は、どのトレースにもつながらなかった binding の POST。
	UnlinkedBindings []audit.Entry
}

// F はイベントの式の値から読んだ Pod の値。
type F struct {
	UID, Namespace, Name, RV, OldRV, Pointer, Attempts string
}

func readable(v string) string {
	if strings.HasPrefix(v, "unreadable") {
		return ""
	}
	return v
}

// Fields は、式の名前が「<前置き>ObjectMeta.UID」の値を UID とし、同じ前置きの Name、Namespace、
// ResourceVersion を読む。PriorityQueue.Done の引数 pod は UID そのものである。
func Fields(ev event.Event) F {
	var f F
	for k, v := range ev.Vars {
		v = readable(v)
		switch {
		case strings.HasSuffix(k, "ObjectMeta.UID"):
			p := strings.TrimSuffix(k, "UID")
			f.UID = v
			f.Namespace = readable(ev.Vars[p+"Namespace"])
			f.Name = readable(ev.Vars[p+"Name"])
			f.RV = readable(ev.Vars[p+"ResourceVersion"])
		case k == "pod":
			f.UID = v
		case k == "oldPod.ObjectMeta.ResourceVersion":
			f.OldRV = v
		case strings.HasPrefix(k, "uintptr("):
			f.Pointer = v
		case strings.HasSuffix(k, ".Attempts"):
			f.Attempts = v
		}
	}
	return f
}

// Pods は送信した Deployment（UID から名前）から、ReplicaSet と Pod の POST を ownerReferences でたどる。
func Pods(entries []audit.Entry, sent map[string]string) []Pod {
	created := func(e audit.Entry, res string) bool {
		return e.Verb == "create" && e.Resource == res && e.Subresource == "" && e.Code == 201
	}
	rsToDep := map[string]string{}
	for _, e := range entries {
		if created(e, "replicasets") {
			if name, ok := sent[e.OwnerUID]; ok {
				rsToDep[e.RespUID] = name
			}
		}
	}
	var pods []Pod
	for _, e := range entries {
		if !created(e, "pods") {
			continue
		}
		if dep, ok := rsToDep[e.OwnerUID]; ok {
			pods = append(pods, Pod{Deployment: dep, Namespace: e.Namespace, Name: e.RespName, UID: e.RespUID, RV: e.RespRV, Created: e})
		}
	}
	return pods
}

// Bindings は成功した binding の POST（応答 201）を返す。
func Bindings(entries []audit.Entry) []audit.Entry {
	var out []audit.Entry
	for _, e := range entries {
		if e.Verb == "create" && e.Resource == "pods" && e.Subresource == "binding" && e.Code == 201 {
			out = append(out, e)
		}
	}
	return out
}

// SendToLastBinding は、Deployment の POST を受けた時刻から、その Pod の binding の POST の応答を返した時刻の
// 最も遅いものまでの時間を返す。Pod のどれかに binding の POST がなければ false を返す。
func SendToLastBinding(entries []audit.Entry, depUID string, pods []Pod) (time.Duration, bool) {
	var sent time.Time
	for _, e := range entries {
		if e.Verb == "create" && e.Resource == "deployments" && e.Code == 201 && e.RespUID == depUID {
			sent = e.Received
		}
	}
	if sent.IsZero() || len(pods) == 0 {
		return 0, false
	}
	byUID := map[string]time.Time{}
	for _, b := range Bindings(entries) {
		byUID[b.ReqUID] = b.Completed
	}
	var last time.Time
	for _, p := range pods {
		t, ok := byUID[p.UID]
		if !ok {
			return 0, false
		}
		if t.After(last) {
			last = t
		}
	}
	return last.Sub(sent), true
}

// PodToBinding は、Pod の POST の応答を返した時刻から、その Pod の binding の POST を受けた時刻までの時間を返す。
// kube-apiserver が binding の POST の処理にかけた時間を含まないので、kube-scheduler の中の時間（watch の配送を含む）に近い。
func PodToBinding(p Pod, bindings []audit.Entry) (time.Duration, bool) {
	for _, b := range bindings {
		if b.ReqUID == p.UID {
			return b.Received.Sub(p.Created.Completed), true
		}
	}
	return 0, false
}

func inBindingCycle(ev *event.Event) bool {
	return ev != nil && ev.StartFunc == bindingCycleStart
}

// ByUID は案A、案B、案C の記録を Pod の UID でまとめる。
func ByUID(pods []Pod, evs []event.Event, bindings []audit.Entry) Result {
	sorted := append([]event.Event(nil), evs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Seq < sorted[j].Seq })

	idx := map[string]int{}
	traces := make([]Trace, len(pods))
	for i, p := range pods {
		idx[p.UID] = i
		created := p.Created
		traces[i] = Trace{Pod: p, Steps: []Step{{Label: LabelPodPOST, Audit: &created}}}
	}
	var res Result
	for i := range sorted {
		ev := &sorted[i]
		f := Fields(*ev)
		ti, ok := idx[f.UID]
		if f.UID == "" || !ok {
			res.Unrelated = append(res.Unrelated, *ev)
			continue
		}
		traces[ti].Steps = append(traces[ti].Steps, Step{Label: ev.Point, Event: ev})
	}

	bindingByUID := map[string]audit.Entry{}
	for _, b := range bindings {
		if _, ok := idx[b.ReqUID]; !ok {
			res.UnlinkedBindings = append(res.UnlinkedBindings, b)
			continue
		}
		bindingByUID[b.ReqUID] = b
	}

	for ti := range traces {
		tr := &traces[ti]
		linkEvents(tr)
		b, hasBinding := bindingByUID[tr.Pod.UID]
		sender := -1
		for i, s := range tr.Steps {
			if s.Label == PointBind {
				sender = i
			}
		}
		if hasBinding && sender >= 0 {
			bb := b
			tr.Steps = append(tr.Steps, Step{Label: LabelBindingPOST, Audit: &bb})
			tr.Links = append(tr.Links, Link{From: sender, To: len(tr.Steps) - 1, Kind: KindBindingUID, Value: tr.Pod.UID})
		} else if hasBinding {
			res.UnlinkedBindings = append(res.UnlinkedBindings, b)
		}
		received := false
		for _, l := range tr.Links {
			if l.From == 0 && tr.Steps[l.To].Label == PointRecv && l.Kind == KindUIDRV {
				received = true
			}
		}
		tr.Complete = received && hasBinding && sender >= 0
	}
	res.Traces = traces
	return res
}

// linkEvents は、Pod の POST に続くイベントのステップを記録の順に前のステップとつなぐ。
func linkEvents(tr *Trace) {
	lastRV := tr.Pod.RV
	lastPtr := ""
	inFlight := false
	updates := 0
	for i := 1; i < len(tr.Steps); i++ {
		ev := tr.Steps[i].Event
		f := Fields(*ev)
		prev := tr.Steps[i-1].Event
		l := Link{From: i - 1, To: i, Kind: KindUID, Value: tr.Pod.UID}
		switch {
		case i == 1 && ev.Point == PointRecv && f.RV == tr.Pod.RV:
			l.Kind, l.Value = KindUIDRV, tr.Pod.UID+" "+f.RV
		case ev.Point == PointUpdate && f.OldRV != "" && f.OldRV == lastRV:
			l.Kind, l.Value = KindUIDRV, tr.Pod.UID+" "+f.OldRV
		case ev.Point == PointPop && f.Pointer != "" && f.Pointer == lastPtr:
			l.Kind, l.Value = KindUIDPointer, tr.Pod.UID+" "+f.Pointer
		case prev != nil && inBindingCycle(ev) && inBindingCycle(prev) && prev.GID == ev.GID:
			l.Kind, l.Value = KindUIDGoroutine, tr.Pod.UID+" "+strconv.FormatInt(ev.GID, 10)
		}
		if prev != nil && prev.Stop == ev.Stop {
			tr.SameStopLinks++
		}
		tr.Links = append(tr.Links, l)

		if f.Name != "" && f.Name != tr.Pod.Name {
			tr.Misattributed++
		}
		if f.RV != "" {
			lastRV = f.RV
		}
		switch ev.Point {
		case PointMoveToActive, PointUnschedulable:
			lastPtr = f.Pointer
		}
		switch ev.Point {
		case PointUpdate:
			if !inFlight {
				updates++
			}
		case PointPop, PointScheduleOne:
			if !inFlight {
				tr.UpdatesMerged = append(tr.UpdatesMerged, updates)
				updates = 0
				inFlight = true
			}
		case PointUnschedulable, PointDone, "schedulingFailure":
			inFlight = false
		}
	}
}

// Shape はトレースのステップの名前の並び。
func Shape(tr Trace) string {
	var parts []string
	for _, s := range tr.Steps {
		parts = append(parts, s.Label)
	}
	return strings.Join(parts, " > ")
}

// DeploymentShape は、Deployment 1つの Pod のトレースの形を、順序によらない形にまとめる。
func DeploymentShape(ts []Trace) string {
	var shapes []string
	for _, t := range ts {
		shapes = append(shapes, Shape(t))
	}
	sort.Strings(shapes)
	return strings.Join(shapes, "\n")
}

// GoroutineSummary は binding cycle の goroutine の使われ方。
type GoroutineSummary struct {
	// PodsWithOneGoroutine は、binding cycle のステップがすべて1つの goroutine にそろった Pod。
	PodsWithOneGoroutine []string
	// PodsWithBindingSteps は、binding cycle のステップを持つ Pod の数。
	PodsWithBindingSteps int
	// Distinct は binding cycle の goroutine の ID の種類の数。
	Distinct int
}

// BindingGoroutines は、binding cycle の goroutine（最初の関数が runBindingCycle のもの）のステップを Pod ごとに調べる。
func BindingGoroutines(ts []Trace) GoroutineSummary {
	var s GoroutineSummary
	all := map[int64]bool{}
	for _, t := range ts {
		gids := map[int64]bool{}
		for _, st := range t.Steps {
			if inBindingCycle(st.Event) {
				gids[st.Event.GID] = true
				all[st.Event.GID] = true
			}
		}
		if len(gids) > 0 {
			s.PodsWithBindingSteps++
		}
		if len(gids) == 1 {
			s.PodsWithOneGoroutine = append(s.PodsWithOneGoroutine, t.Pod.Name)
		}
	}
	s.Distinct = len(all)
	return s
}

// LogResult は案D の関連付けの結果。
type LogResult struct {
	Traces []Trace
	// Unrelated は、送信した Pod の名前を持たないログの行の数。
	Unrelated        int
	UnlinkedBindings []audit.Entry
}

// ByName は案D: kube-scheduler のログの pod="namespace/name" で、ログの行を Pod ごとにまとめる。
// binding の POST は、DefaultBinder.Bind が出すログ（Attempting to bind pod to node）の最後の行の直後に置く。
func ByName(pods []Pod, lines []schedlog.Line, bindings []audit.Entry) LogResult {
	idx := map[string]int{}
	traces := make([]Trace, len(pods))
	for i, p := range pods {
		idx[p.Namespace+"/"+p.Name] = i
		created := p.Created
		traces[i] = Trace{Pod: p, Steps: []Step{{Label: LabelPodPOST, Audit: &created}}}
	}
	var res LogResult
	for i := range lines {
		ln := &lines[i]
		ti, ok := idx[ln.Pod]
		if !ok {
			res.Unrelated++
			continue
		}
		traces[ti].Steps = append(traces[ti].Steps, Step{Label: ln.Message, Line: ln})
	}
	bindingByKey := map[string]audit.Entry{}
	for _, b := range bindings {
		k := b.Namespace + "/" + b.Name
		if _, ok := idx[k]; !ok {
			res.UnlinkedBindings = append(res.UnlinkedBindings, b)
			continue
		}
		bindingByKey[k] = b
	}
	for ti := range traces {
		tr := &traces[ti]
		key := tr.Pod.Namespace + "/" + tr.Pod.Name
		sender := -1
		for i, s := range tr.Steps {
			if s.Label == MsgAttemptBind {
				sender = i
			}
		}
		b, hasBinding := bindingByKey[key]
		if hasBinding && sender >= 0 {
			bb := b
			rest := append([]Step(nil), tr.Steps[sender+1:]...)
			tr.Steps = append(append(tr.Steps[:sender+1], Step{Label: LabelBindingPOST, Audit: &bb}), rest...)
		} else if hasBinding {
			res.UnlinkedBindings = append(res.UnlinkedBindings, b)
		}
		for i := 1; i < len(tr.Steps); i++ {
			tr.Links = append(tr.Links, Link{From: i - 1, To: i, Kind: KindName, Value: key})
		}
		tr.Complete = len(tr.Steps) > 1 && tr.Steps[1].Label == MsgAddUnscheduled && hasBinding && sender >= 0
	}
	res.Traces = traces
	return res
}
