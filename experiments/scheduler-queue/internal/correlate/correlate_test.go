package correlate

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"kaidoku-dev/experiments/scheduler-queue/internal/audit"
	"kaidoku-dev/experiments/scheduler-queue/internal/event"
	"kaidoku-dev/experiments/scheduler-queue/internal/schedlog"
)

// 受入条件の行を、偽の記録で確かめる。記録の形は実機の tracer の出力（results/*/events-*.jsonl.gz）に合わせた。

const (
	informerGo = "/k8s/staging/src/k8s.io/apimachinery/pkg/util/wait/wait.go:70"
	scheduleGo = "/k8s/pkg/scheduler/scheduler.go:560"
	bindingGo  = "/k8s/pkg/scheduler/schedule_one.go:147"
)

type rec struct {
	evs  []event.Event
	stop int
}

func (r *rec) add(point string, gid int64, goStmt string, vars map[string]string) {
	r.stop++
	ev := event.Event{Seq: len(r.evs) + 1, Stop: r.stop, Point: point, GID: gid, GoStatement: goStmt, Vars: vars}
	if goStmt == bindingGo {
		ev.StartFunc = bindingCycleStart
	}
	r.evs = append(r.evs, ev)
}

func podVars(prefix, uid, name, rv string) map[string]string {
	return map[string]string{
		prefix + "ObjectMeta.UID":             uid,
		prefix + "ObjectMeta.Namespace":       "sq",
		prefix + "ObjectMeta.Name":            name,
		prefix + "ObjectMeta.ResourceVersion": rv,
	}
}

func with(m map[string]string, kv ...string) map[string]string {
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

func testPod(dep string, i int) Pod {
	return Pod{
		Deployment: dep,
		Namespace:  "sq",
		Name:       fmt.Sprintf("%s-rs-%d", dep, i),
		UID:        fmt.Sprintf("%s-uid-%d", dep, i),
		RV:         fmt.Sprintf("%d", 100+i),
	}
}

func binding(p Pod) audit.Entry {
	return audit.Entry{Verb: "create", Resource: "pods", Subresource: "binding", Namespace: p.Namespace, Name: p.Name, ReqUID: p.UID, Code: 201}
}

// 案A の観測（キューに出し入れする関数）で、Pod 1つが受信から binding の POST まで進んだ記録を足す。
// 3つの Pod の受信をまとめて先に足し、scheduling と binding をあとで足すので、Pod どうしのイベントが入り混じる。
func queuePlanRecords(r *rec, pods []Pod, gidBase int64) {
	for i, p := range pods {
		r.add("recvPod", 10, informerGo, podVars("pod.", p.UID, p.Name, p.RV))
		r.add("qMoveToActive", 10, informerGo, with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, p.RV), "pInfo.Attempts", "0", "uintptr(pInfo)", fmt.Sprint(1000+i)))
	}
	for i, p := range pods {
		r.add("qPop", 20, scheduleGo, with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, p.RV), "pInfo.Attempts", "0", "uintptr(pInfo)", fmt.Sprint(1000+i)))
		g := gidBase + int64(i)
		r.add("qDone", g, bindingGo, map[string]string{"pod": p.UID, "runtime.curg.parentGoid": "20"})
		r.add("binderBind", g, bindingGo, with(podVars("p.", p.UID, p.Name, p.RV), "nodeName", "n0", "runtime.curg.parentGoid", "20"))
	}
}

// 案B の観測（スケジューリングの各段階の関数）で、Pod 1つが受信から binding の POST まで進んだ記録を足す。
func stagePlanRecords(r *rec, pods []Pod, gidBase int64) {
	for _, p := range pods {
		r.add("recvPod", 10, informerGo, podVars("pod.", p.UID, p.Name, p.RV))
	}
	for i, p := range pods {
		r.add("scheduleOnePod", 20, scheduleGo, with(podVars("podInfo.PodInfo.Pod.", p.UID, p.Name, p.RV), "podInfo.Attempts", "0"))
		r.add("assume", 20, scheduleGo, podVars("assumedPodInfo.PodInfo.Pod.", p.UID, p.Name, p.RV))
		g := gidBase + int64(i)
		r.add("runBindingCycle", g, bindingGo, podVars("assumedPodInfo.PodInfo.Pod.", p.UID, p.Name, p.RV))
		r.add("schedBind", g, bindingGo, map[string]string{"assumed.ObjectMeta.UID": p.UID, "assumed.ObjectMeta.Name": p.Name})
		r.add("binderBind", g, bindingGo, with(podVars("p.", p.UID, p.Name, p.RV), "nodeName", "n0"))
	}
}

func deployment(dep string) []Pod {
	return []Pod{testPod(dep, 0), testPod(dep, 1), testPod(dep, 2)}
}

func bindings(pods []Pod) []audit.Entry {
	var out []audit.Entry
	for _, p := range pods {
		out = append(out, binding(p))
	}
	return out
}

// 受入条件「replicas: 3 の Deployment を送信する」の「kube-scheduler での受信と binding の POST（3回）」:
// 3つの Pod それぞれで、受信から binding の POST までが1本につながり、根拠の値を示せる。
func TestReplicas3_EachPodLinkedFromReceiveToBindingPOST(t *testing.T) {
	for name, fill := range map[string]func(*rec, []Pod, int64){"queue": queuePlanRecords, "stage": stagePlanRecords} {
		t.Run(name, func(t *testing.T) {
			pods := deployment("as1")
			var r rec
			fill(&r, pods, 100)
			res := ByUID(pods, r.evs, bindings(pods))
			if len(res.Traces) != 3 {
				t.Fatalf("traces = %d, want 3", len(res.Traces))
			}
			for _, tr := range res.Traces {
				if !tr.Complete {
					t.Errorf("%s: not complete: %s", tr.Pod.Name, Shape(tr))
				}
				if tr.Misattributed != 0 {
					t.Errorf("%s: misattributed = %d", tr.Pod.Name, tr.Misattributed)
				}
				first := tr.Links[0]
				if first.Kind != KindUIDRV || first.Value != tr.Pod.UID+" "+tr.Pod.RV {
					t.Errorf("%s: first link = %+v, want UID と resourceVersion", tr.Pod.Name, first)
				}
				last := tr.Links[len(tr.Links)-1]
				if last.Kind != KindBindingUID || last.Value != tr.Pod.UID || tr.Steps[last.To].Label != LabelBindingPOST {
					t.Errorf("%s: last link = %+v, want binding の POST by UID", tr.Pod.Name, last)
				}
				for _, l := range tr.Links {
					if !strings.Contains(l.Value, tr.Pod.UID) {
						t.Errorf("%s: link %+v does not show the UID", tr.Pod.Name, l)
					}
				}
				if len(tr.Links) != len(tr.Steps)-1 {
					t.Errorf("%s: links = %d, steps = %d", tr.Pod.Name, len(tr.Links), len(tr.Steps))
				}
			}
		})
	}
}

// 受入条件「送信中に起きるリースの更新などの処理を確認する」: 送信したデータに関係する処理だけが並ぶ。
func TestUnrelatedEventsStayOutOfTraces(t *testing.T) {
	pods := deployment("as1")
	var r rec
	queuePlanRecords(&r, pods, 100)
	other := Pod{Namespace: "kube-system", Name: "other", UID: "other-uid", RV: "7"}
	queuePlanRecords(&r, []Pod{other}, 200)
	r.add("qDone", 300, bindingGo, map[string]string{"pod": "unreadable: error loading module data"})
	res := ByUID(pods, r.evs, append(bindings(pods), binding(other)))
	if len(res.Unrelated) != 6 {
		t.Errorf("unrelated = %d, want 6 (5 for the other pod and 1 unreadable)", len(res.Unrelated))
	}
	if len(res.UnlinkedBindings) != 1 || res.UnlinkedBindings[0].ReqUID != "other-uid" {
		t.Errorf("unlinked bindings = %+v, want the other pod's binding only", res.UnlinkedBindings)
	}
	for _, tr := range res.Traces {
		for _, s := range tr.Steps {
			if s.Event != nil && Fields(*s.Event).UID != tr.Pod.UID {
				t.Errorf("%s: step %s belongs to another pod", tr.Pod.Name, s.Label)
			}
		}
	}
}

// 受入条件「名前だけを変えた Deployment を5回送信する」: 5回とも同じ形のトレースになる。
func TestSameShapeWhenOnlyNameChanges(t *testing.T) {
	var shapes []string
	for i := 1; i <= 5; i++ {
		pods := deployment(fmt.Sprintf("bs%d", i))
		var r rec
		stagePlanRecords(&r, pods, int64(100*i))
		res := ByUID(pods, r.evs, bindings(pods))
		shapes = append(shapes, DeploymentShape(res.Traces))
	}
	for i, s := range shapes {
		if s != shapes[0] {
			t.Errorf("send %d shape = %q, want %q", i+1, s, shapes[0])
		}
	}
}

// 再試行: スケジューリングできずにキューへ戻り、informer の更新で resourceVersion が変わっても1本につながる。
// キューにいる間に中身が置き換わったことを、取り出しのステップに残す（workqueue のまとまりに当たる表示）。
func TestRetryKeepsOnePathAcrossResourceVersionChange(t *testing.T) {
	p := testPod("ar1", 0)
	var r rec
	r.add("recvPod", 10, informerGo, podVars("pod.", p.UID, p.Name, p.RV))
	r.add("qMoveToActive", 10, informerGo, with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, p.RV), "uintptr(pInfo)", "1000"))
	r.add("qPop", 20, scheduleGo, with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, p.RV), "uintptr(pInfo)", "1000"))
	r.add("qUnschedulable", 20, scheduleGo, with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, p.RV), "uintptr(pInfo)", "1000"))
	r.add("qUpdate", 10, informerGo, with(podVars("newPod.", p.UID, p.Name, "150"), "oldPod.ObjectMeta.ResourceVersion", p.RV))
	r.add("qUpdate", 10, informerGo, with(podVars("newPod.", p.UID, p.Name, "151"), "oldPod.ObjectMeta.ResourceVersion", "150"))
	r.add("qMoveToActive", 30, "", with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, "151"), "uintptr(pInfo)", "1000"))
	r.add("qPop", 20, scheduleGo, with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, "151"), "uintptr(pInfo)", "1000"))
	r.add("qDone", 100, bindingGo, map[string]string{"pod": p.UID})
	r.add("binderBind", 100, bindingGo, with(podVars("p.", p.UID, p.Name, "151"), "nodeName", "n0"))
	res := ByUID([]Pod{p}, r.evs, []audit.Entry{binding(p)})
	tr := res.Traces[0]
	if !tr.Complete {
		t.Fatalf("not complete: %s", Shape(tr))
	}
	if got, want := fmt.Sprint(tr.UpdatesMerged), "[0 2]"; got != want {
		t.Errorf("updates merged per pop = %s, want %s", got, want)
	}
	kinds := map[string]int{}
	for _, l := range tr.Links {
		kinds[l.Kind]++
	}
	if kinds[KindUIDPointer] != 2 {
		t.Errorf("links by QueuedPodInfo pointer = %d, want 2 (%v)", kinds[KindUIDPointer], tr.Links)
	}
	if kinds[KindUIDRV] != 3 {
		t.Errorf("links by UID and resourceVersion = %d, want 3 (receive and two updates) (%v)", kinds[KindUIDRV], tr.Links)
	}
}

// binding cycle の goroutine の中では、同じ goroutine の前のステップと goroutine の ID でも結べる。
func TestBindingCycleStepsShareGoroutine(t *testing.T) {
	pods := deployment("bb1")
	var r rec
	stagePlanRecords(&r, pods, 100)
	res := ByUID(pods, r.evs, bindings(pods))
	for _, tr := range res.Traces {
		n := 0
		for _, l := range tr.Links {
			if l.Kind == KindUIDGoroutine {
				n++
			}
		}
		// runBindingCycle → schedBind → binderBind の2つ。
		if n != 2 {
			t.Errorf("%s: links by goroutine = %d, want 2 (%v)", tr.Pod.Name, n, tr.Links)
		}
	}
	gs := BindingGoroutines(res.Traces)
	if len(gs.PodsWithOneGoroutine) != 3 || gs.Distinct != 3 {
		t.Errorf("binding goroutines = %+v, want 3 pods with one goroutine each, 3 distinct", gs)
	}
}

// 受入条件「観測する箇所を1つ外して、Deployment を送信する」: 外した箇所で関連付けられなかった処理が残る。
// binding の POST を送る DefaultBinder.Bind を外すと、binding の POST が関連付けられずに残る。
func TestMissingBindTracepointLeavesBindingPOSTUnlinked(t *testing.T) {
	pods := deployment("as2")
	var r rec
	queuePlanRecords(&r, pods, 100)
	var kept []event.Event
	for _, ev := range r.evs {
		if ev.Point != "binderBind" {
			kept = append(kept, ev)
		}
	}
	res := ByUID(pods, kept, bindings(pods))
	if len(res.UnlinkedBindings) != 3 {
		t.Errorf("unlinked bindings = %d, want 3", len(res.UnlinkedBindings))
	}
	for _, tr := range res.Traces {
		if tr.Complete {
			t.Errorf("%s: complete without binderBind", tr.Pod.Name)
		}
	}
}

// 名前（採点用）が Pod と違うステップは、誤って関連付けたものとして数える。
func TestMisattributionCountedByName(t *testing.T) {
	p := testPod("as3", 0)
	var r rec
	r.add("recvPod", 10, informerGo, podVars("pod.", p.UID, p.Name, p.RV))
	r.add("binderBind", 100, bindingGo, podVars("p.", p.UID, "someone-else", p.RV))
	res := ByUID([]Pod{p}, r.evs, []audit.Entry{binding(p)})
	if res.Traces[0].Misattributed != 1 {
		t.Errorf("misattributed = %d, want 1", res.Traces[0].Misattributed)
	}
}

func TestPodsFollowOwnerReferences(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	entries := []audit.Entry{
		{Verb: "create", Resource: "deployments", Namespace: "sq", Code: 201, RespName: "as1", RespUID: "d1", Received: t0},
		{Verb: "create", Resource: "replicasets", Namespace: "sq", Code: 201, RespName: "as1-rs", RespUID: "rs1", OwnerUID: "d1"},
		{Verb: "create", Resource: "pods", Namespace: "sq", Code: 201, RespName: "as1-rs-a", RespUID: "p1", RespRV: "11", OwnerUID: "rs1"},
		{Verb: "create", Resource: "pods", Namespace: "sq", Code: 201, RespName: "x-a", RespUID: "p9", RespRV: "12", OwnerUID: "rs9"},
		{Verb: "create", Resource: "pods", Subresource: "binding", Namespace: "sq", Name: "as1-rs-a", ReqUID: "p1", Code: 201, Completed: t0.Add(1500 * time.Microsecond)},
	}
	pods := Pods(entries, map[string]string{"d1": "as1"})
	if len(pods) != 1 || pods[0].UID != "p1" || pods[0].RV != "11" || pods[0].Deployment != "as1" {
		t.Fatalf("pods = %+v", pods)
	}
	if got := Bindings(entries); len(got) != 1 || got[0].ReqUID != "p1" {
		t.Errorf("bindings = %+v", got)
	}
	d, ok := SendToLastBinding(entries, "d1", pods)
	if !ok || d != 1500*time.Microsecond {
		t.Errorf("send to last binding = %v %v, want 1.5ms", d, ok)
	}
	pods[0].Created.Completed = t0.Add(200 * time.Microsecond)
	b := Bindings(entries)
	b[0].Received = t0.Add(1200 * time.Microsecond)
	if d, ok := PodToBinding(pods[0], b); !ok || d != time.Millisecond {
		t.Errorf("pod to binding = %v %v, want 1ms", d, ok)
	}
}

// 案D: kube-scheduler のログの pod="namespace/name" で結ぶ。
func TestByNameLinksLogLines(t *testing.T) {
	pods := deployment("ns1")
	var lines []schedlog.Line
	for i, p := range pods {
		key := p.Namespace + "/" + p.Name
		lines = append(lines,
			schedlog.Line{No: 10 + i*10, Message: MsgAddUnscheduled, Pod: key},
			schedlog.Line{No: 11 + i*10, Message: "Attempting to schedule pod", Pod: key},
			schedlog.Line{No: 12 + i*10, Message: MsgAttemptBind, Pod: key},
			schedlog.Line{No: 13 + i*10, Message: "Successfully bound pod to node", Pod: key},
		)
	}
	lines = append(lines, schedlog.Line{No: 99, Message: MsgAddUnscheduled, Pod: "kube-system/other"})
	res := ByName(pods, lines, bindings(pods))
	if res.Unrelated != 1 {
		t.Errorf("unrelated lines = %d, want 1", res.Unrelated)
	}
	for _, tr := range res.Traces {
		if !tr.Complete {
			t.Errorf("%s: not complete: %s", tr.Pod.Name, Shape(tr))
		}
		for _, l := range tr.Links {
			if l.Kind != KindName || l.Value != tr.Pod.Namespace+"/"+tr.Pod.Name {
				t.Errorf("%s: link %+v, want namespace/name", tr.Pod.Name, l)
			}
		}
		// binding の POST は、DefaultBinder.Bind のログ（Attempting to bind pod to node）の直後に置く。
		if got := tr.Steps[4].Label; got != LabelBindingPOST {
			t.Errorf("%s: step 4 = %s, want binding の POST", tr.Pod.Name, got)
		}
	}
}

func TestFieldsReadsUIDKeyAndPrefix(t *testing.T) {
	f := Fields(event.Event{Vars: with(podVars("newPod.", "u", "n", "5"), "oldPod.ObjectMeta.ResourceVersion", "4", "uintptr(pInfo)", "77", "pInfo.Attempts", "2")})
	if f.UID != "u" || f.Name != "n" || f.RV != "5" || f.OldRV != "4" || f.Pointer != "77" || f.Attempts != "2" {
		t.Errorf("fields = %+v", f)
	}
	if f := Fields(event.Event{Vars: map[string]string{"pod": "u2"}}); f.UID != "u2" {
		t.Errorf("Done's UID = %q", f.UID)
	}
	if f := Fields(event.Event{Vars: map[string]string{"pod.ObjectMeta.UID": "unreadable: x"}}); f.UID != "" {
		t.Errorf("unreadable UID = %q, want empty", f.UID)
	}
}
