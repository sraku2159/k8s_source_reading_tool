package correlate

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"kaidoku-dev/experiments/scheduler-queue/internal/audit"
	"kaidoku-dev/experiments/scheduler-queue/internal/event"
	"kaidoku-dev/experiments/scheduler-queue/internal/schedlog"
)

// 受入条件の行を、偽の記録で確かめる。記録の形（tracepoint ごとの式の名前、goroutine を起こした go 文）は
// 実機の tracer の出力（results/*/events-*.jsonl.gz）に合わせた。

const (
	informerGo = "/k8s/staging/src/k8s.io/apimachinery/pkg/util/wait/wait.go:70"
	scheduleGo = "/k8s/pkg/scheduler/scheduler.go:560"
	bindingGo  = "/k8s/pkg/scheduler/schedule_one.go:147"
	// scheduleGID は ScheduleOne の goroutine（scheduler.go:560 の go 文で起きる1つ）の ID。
	scheduleGID = 20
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
		if _, ok := vars["runtime.curg.parentGoid"]; !ok {
			vars["runtime.curg.parentGoid"] = strconv.Itoa(scheduleGID)
		}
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
		r.add("qPop", scheduleGID, scheduleGo, with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, p.RV), "pInfo.Attempts", "0", "uintptr(pInfo)", fmt.Sprint(1000+i)))
		g := gidBase + int64(i)
		r.add("qDone", g, bindingGo, map[string]string{"pod": p.UID})
		r.add("binderBind", g, bindingGo, with(podVars("p.", p.UID, p.Name, p.RV), "nodeName", "n0"))
	}
}

// 案B の観測（スケジューリングの各段階の関数）で、Pod を1つずつ受信から binding の POST まで進めた記録を足す
// （受信は3つまとめて先に足す）。binding cycle どうしは入り混じらない。
func stagePlanRecords(r *rec, pods []Pod, gidBase int64) {
	for _, p := range pods {
		r.add("recvPod", 10, informerGo, podVars("pod.", p.UID, p.Name, p.RV))
	}
	for i, p := range pods {
		r.add("scheduleOnePod", scheduleGID, scheduleGo, with(podVars("podInfo.PodInfo.Pod.", p.UID, p.Name, p.RV), "podInfo.Attempts", "0"))
		r.add("assume", scheduleGID, scheduleGo, podVars("assumedPodInfo.PodInfo.Pod.", p.UID, p.Name, p.RV))
		g := gidBase + int64(i)
		r.add("runBindingCycle", g, bindingGo, podVars("assumedPodInfo.PodInfo.Pod.", p.UID, p.Name, p.RV))
		r.add("schedBind", g, bindingGo, map[string]string{"assumed.ObjectMeta.UID": p.UID, "assumed.ObjectMeta.Name": p.Name})
		r.add("binderBind", g, bindingGo, with(podVars("p.", p.UID, p.Name, p.RV), "nodeName", "n0"))
	}
}

// interleavedRecords は、実機の run1 の案B の最初の送信（results/run1/events-b.jsonl.gz の seq 1〜24）と同じ順で、
// 3つの Pod の scheduling cycle と binding cycle が入り混じった記録を足す。ScheduleOne の goroutine が次の Pod の
// scheduling cycle を進める間に、前の Pod の binding cycle が別の goroutine で進む。
func interleavedRecords(r *rec, pods []Pod, gidBase int64) {
	p := func(i int) Pod { return pods[i] }
	g := func(i int) int64 { return gidBase + int64(i) }
	recv := func(i int) { r.add("recvPod", 10, informerGo, podVars("pod.", p(i).UID, p(i).Name, p(i).RV)) }
	one := func(i int) {
		r.add("scheduleOnePod", scheduleGID, scheduleGo, with(podVars("podInfo.PodInfo.Pod.", p(i).UID, p(i).Name, p(i).RV), "podInfo.Attempts", "0"))
	}
	cycle := func(i int) {
		r.add("schedulingCycle", scheduleGID, scheduleGo, map[string]string{"podInfo.PodInfo.Pod.ObjectMeta.UID": p(i).UID, "podInfo.PodInfo.Pod.ObjectMeta.Name": p(i).Name})
	}
	assume := func(i int) {
		r.add("assume", scheduleGID, scheduleGo, map[string]string{"assumedPodInfo.PodInfo.Pod.ObjectMeta.UID": p(i).UID, "assumedPodInfo.PodInfo.Pod.ObjectMeta.Name": p(i).Name})
	}
	run := func(i int) {
		r.add("runBindingCycle", g(i), bindingGo, map[string]string{"assumedPodInfo.PodInfo.Pod.ObjectMeta.UID": p(i).UID, "assumedPodInfo.PodInfo.Pod.ObjectMeta.Name": p(i).Name})
	}
	bcycle := func(i int) {
		r.add("bindingCycle", g(i), bindingGo, map[string]string{"assumedPodInfo.PodInfo.Pod.ObjectMeta.UID": p(i).UID, "assumedPodInfo.PodInfo.Pod.ObjectMeta.Name": p(i).Name})
	}
	sbind := func(i int) {
		r.add("schedBind", g(i), bindingGo, map[string]string{"assumed.ObjectMeta.UID": p(i).UID, "assumed.ObjectMeta.Name": p(i).Name})
	}
	bind := func(i int) {
		r.add("binderBind", g(i), bindingGo, with(podVars("p.", p(i).UID, p(i).Name, p(i).RV), "nodeName", "n0"))
	}
	recv(0)
	recv(1)
	one(0)
	cycle(0)
	recv(2)
	assume(0)
	one(1)
	run(0)
	cycle(1)
	bcycle(0)
	sbind(0)
	bind(0)
	assume(1)
	one(2)
	run(1)
	cycle(2)
	bcycle(1)
	assume(2)
	sbind(1)
	run(2)
	bind(1)
	bcycle(2)
	sbind(2)
	bind(2)
}

// sequentialStageRecords は interleavedRecords と同じ tracepoint を、Pod を1つずつ最後まで進める順で足す。
func sequentialStageRecords(r *rec, pods []Pod, gidBase int64) {
	for i, p := range pods {
		g := gidBase + int64(i)
		r.add("recvPod", 10, informerGo, podVars("pod.", p.UID, p.Name, p.RV))
		r.add("scheduleOnePod", scheduleGID, scheduleGo, with(podVars("podInfo.PodInfo.Pod.", p.UID, p.Name, p.RV), "podInfo.Attempts", "0"))
		r.add("schedulingCycle", scheduleGID, scheduleGo, map[string]string{"podInfo.PodInfo.Pod.ObjectMeta.UID": p.UID})
		r.add("assume", scheduleGID, scheduleGo, map[string]string{"assumedPodInfo.PodInfo.Pod.ObjectMeta.UID": p.UID})
		r.add("runBindingCycle", g, bindingGo, map[string]string{"assumedPodInfo.PodInfo.Pod.ObjectMeta.UID": p.UID})
		r.add("bindingCycle", g, bindingGo, map[string]string{"assumedPodInfo.PodInfo.Pod.ObjectMeta.UID": p.UID})
		r.add("schedBind", g, bindingGo, map[string]string{"assumed.ObjectMeta.UID": p.UID})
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

// trace は pods の記録を fill で作り、ByUID でまとめる。
func trace(pods []Pod, fill func(*rec, []Pod, int64), gidBase int64) Result {
	var r rec
	fill(&r, pods, gidBase)
	return ByUID(pods, r.evs, bindings(pods))
}

// checkLinkValues は、関連付けの根拠の値が、関連付けの先のステップから読んだ値であることを確かめる。
func checkLinkValues(t *testing.T, tr Trace) {
	t.Helper()
	for _, l := range tr.Links {
		to := tr.Steps[l.To]
		var want string
		switch {
		case to.Audit != nil:
			want = to.Audit.ReqUID
		case to.Event != nil:
			f := Fields(*to.Event)
			switch l.Kind {
			case KindUID:
				want = f.UID
			case KindUIDRV:
				want = f.UID + " " + f.RV
				if to.Event.Point == PointUpdate {
					want = f.UID + " " + f.OldRV
				}
			case KindUIDPointer:
				want = f.UID + " " + f.Pointer
			case KindUIDGoroutine:
				want = f.UID + " " + strconv.FormatInt(to.Event.GID, 10)
			}
		}
		if l.Value != want || want == "" {
			t.Errorf("%s: link %+v value = %q, want %q (read from step %s)", tr.Pod.Name, l, l.Value, want, to.Label)
		}
	}
}

func goroutineLinks(tr Trace) int {
	n := 0
	for _, l := range tr.Links {
		if l.Kind == KindUIDGoroutine {
			n++
		}
	}
	return n
}

// 受入条件「replicas: 3 の Deployment を送信する」の「kube-scheduler での受信と binding の POST（3回）」:
// 3つの Pod それぞれで、受信から binding の POST までが1本につながり、根拠の値を示せる。
func TestReplicas3_EachPodLinkedFromReceiveToBindingPOST(t *testing.T) {
	for name, fill := range map[string]func(*rec, []Pod, int64){"queue": queuePlanRecords, "stage": stagePlanRecords, "interleaved": interleavedRecords} {
		t.Run(name, func(t *testing.T) {
			pods := deployment("as1")
			res := trace(pods, fill, 100)
			if len(res.Traces) != 3 {
				t.Fatalf("traces = %d, want 3", len(res.Traces))
			}
			for _, tr := range res.Traces {
				if !tr.Complete {
					t.Errorf("%s: not complete: %s", tr.Pod.Name, Shape(tr))
				}
				first := tr.Links[0]
				if first.Kind != KindUIDRV || tr.Steps[first.To].Label != PointRecv {
					t.Errorf("%s: first link = %+v, want UID と resourceVersion to recvPod", tr.Pod.Name, first)
				}
				last := tr.Links[len(tr.Links)-1]
				if last.Kind != KindBindingUID || tr.Steps[last.To].Label != LabelBindingPOST || tr.Steps[last.From].Label != PointBind {
					t.Errorf("%s: last link = %+v, want binderBind -> binding の POST", tr.Pod.Name, last)
				}
				checkLinkValues(t, tr)
				if len(tr.Links) != len(tr.Steps)-1 {
					t.Errorf("%s: links = %d, steps = %d", tr.Pod.Name, len(tr.Links), len(tr.Steps))
				}
			}
		})
	}
}

// 受信は、Pod の POST のレスポンスと同じ resourceVersion を読んだときだけ「UID と resourceVersion」で結び、
// つながったとみなす。違う resourceVersion（同じ UID の後の版）の受信からは、トレースを始めない。
func TestReceiveNeedsMatchingResourceVersion(t *testing.T) {
	p := testPod("as4", 0)
	var r rec
	r.add("recvPod", 10, informerGo, podVars("pod.", p.UID, p.Name, "999"))
	r.add("qPop", scheduleGID, scheduleGo, podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, "999"))
	r.add("binderBind", 100, bindingGo, podVars("p.", p.UID, p.Name, "999"))
	res := ByUID([]Pod{p}, r.evs, []audit.Entry{binding(p)})
	tr := res.Traces[0]
	if got := tr.Links[0]; got.Kind != KindUID || got.Value != p.UID {
		t.Errorf("first link = %+v, want UID only (resourceVersion 999 != %s)", got, p.RV)
	}
	if tr.Complete {
		t.Error("complete although the receive has another resourceVersion")
	}
}

// binding cycle のステップは、同じ goroutine のときだけ「UID と goroutine」で結ぶ。
func TestBindingCycleGoroutineMustMatch(t *testing.T) {
	pods := deployment("bb2")
	var r rec
	stagePlanRecords(&r, pods, 100)
	for i := range r.evs {
		ev := &r.evs[i]
		if ev.Point == "schedBind" && Fields(*ev).UID == pods[1].UID {
			ev.GID = 999
		}
	}
	res := ByUID(pods, r.evs, bindings(pods))
	for i, tr := range res.Traces {
		want := 2
		if i == 1 {
			want = 0
		}
		if got := goroutineLinks(tr); got != want {
			t.Errorf("%s: links by goroutine = %d, want %d (%v)", tr.Pod.Name, got, want, tr.Links)
		}
	}
	if gs := BindingGoroutines(res.Traces); len(gs.PodsWithOneGoroutine) != 2 || gs.Distinct != 4 {
		t.Errorf("binding goroutines = %+v, want 2 pods with one goroutine, 4 distinct", gs)
	}
}

// binding cycle の goroutine は、最初の関数が runBindingCycle のものだけを数える。
func TestBindingCycleIsRecognizedByStartFunc(t *testing.T) {
	pods := deployment("bb3")
	var r rec
	stagePlanRecords(&r, pods, 100)
	r.add("recvPod", 10, informerGo, podVars("pod.", "other", "other", "1"))
	res := ByUID(pods, r.evs, bindings(pods))
	for _, tr := range res.Traces {
		// scheduleOnePod → assume は ScheduleOne の goroutine（最初の関数が runBindingCycle ではない）なので、
		// 同じ goroutine でも「UID と goroutine」にしない。
		if got := goroutineLinks(tr); got != 2 {
			t.Errorf("%s: links by goroutine = %d, want 2", tr.Pod.Name, got)
		}
	}
	if got := BindingCycleGoroutines(r.evs); got != 3 {
		t.Errorf("binding cycle goroutines = %d, want 3", got)
	}
}

// tracer の記録の順（Seq）に並べてから結ぶ。記録が Seq の順に並んでいなくても、同じトレースになる。
func TestEventsAreOrderedBySeq(t *testing.T) {
	pods := deployment("bs9")
	var r rec
	interleavedRecords(&r, pods, 100)
	want := ByUID(pods, r.evs, bindings(pods))
	shuffled := slices.Clone(r.evs)
	slices.Reverse(shuffled)
	got := ByUID(pods, shuffled, bindings(pods))
	for i, tr := range got.Traces {
		if !tr.Complete {
			t.Errorf("%s: not complete from records out of order: %s", tr.Pod.Name, Shape(tr))
		}
		last := 0
		for _, s := range tr.Steps {
			if s.Event == nil {
				continue
			}
			if s.Event.Seq < last {
				t.Errorf("%s: steps not in seq order: %s", tr.Pod.Name, Shape(tr))
			}
			last = s.Event.Seq
		}
		if Shape(tr) != Shape(want.Traces[i]) {
			t.Errorf("%s: shape = %s, want %s", tr.Pod.Name, Shape(tr), Shape(want.Traces[i]))
		}
	}
	if a, b := ShapeOf(got.Traces, 3), ShapeOf(want.Traces, 3); a != b {
		t.Errorf("deployment shape from records out of order = %+v, want %+v", a, b)
	}
}

// 実機の run1 の案B の seq 8〜21 のように binding cycle が入り混じっても、各 Pod のステップは UID でその Pod に入り、
// binding cycle のステップはその Pod の goroutine 1つにそろう。
func TestInterleavedBindingCyclesStayWithTheirPod(t *testing.T) {
	pods := deployment("bs1")
	var r rec
	interleavedRecords(&r, pods, 1000)
	res := ByUID(pods, r.evs, bindings(pods))
	for i, tr := range res.Traces {
		for _, s := range tr.Steps {
			if s.Event != nil && Fields(*s.Event).UID != tr.Pod.UID {
				t.Errorf("%s: step %d %s belongs to another pod", tr.Pod.Name, s.Event.Seq, s.Label)
			}
			if inBindingCycle(s.Event) && s.Event.GID != 1000+int64(i) {
				t.Errorf("%s: binding cycle step %d %s on goroutine %d", tr.Pod.Name, s.Event.Seq, s.Label, s.Event.GID)
			}
		}
		// runBindingCycle → bindingCycle → schedBind → binderBind の3つ。
		if got := goroutineLinks(tr); got != 3 {
			t.Errorf("%s: links by goroutine = %d, want 3 (%v)", tr.Pod.Name, got, tr.Links)
		}
		if n := len(tr.Steps); n != 10 {
			t.Errorf("%s: steps = %d, want 10: %s", tr.Pod.Name, n, Shape(tr))
		}
	}
	if gs := BindingGoroutines(res.Traces); len(gs.PodsWithOneGoroutine) != 3 || gs.Distinct != 3 {
		t.Errorf("binding goroutines = %+v, want 3 pods with one goroutine each, 3 distinct", gs)
	}
	if m, n := ParentCheck(res.Traces); m != 12 || n != 12 {
		t.Errorf("parentGoid matched %d/%d, want 12/12", m, n)
	}
}

// 受入条件「名前だけを変えた Deployment を5回送信する」: 5回とも同じ形のトレースになる。
// 同じ順で進んだ5回は、どの定義でも同じ形になる。
func TestSameShapeWhenOnlyNameChanges(t *testing.T) {
	var shapes []DeploymentShape
	for i := 1; i <= 5; i++ {
		pods := deployment(fmt.Sprintf("bs%d", i))
		res := trace(pods, stagePlanRecords, int64(100*i))
		shapes = append(shapes, ShapeOf(res.Traces, 3))
	}
	for i, s := range shapes {
		if s != shapes[0] {
			t.Errorf("send %d shape = %+v, want %+v", i+1, s, shapes[0])
		}
		if !s.Complete || !s.RequiredExact {
			t.Errorf("send %d: complete=%v requiredExact=%v", i+1, s.Complete, s.RequiredExact)
		}
		if strings.HasPrefix(s.Seq, incompletePrefix) {
			t.Errorf("send %d: complete shape marked incomplete", i+1)
		}
	}
}

// 5回のうち1回だけ Pod どうしのステップの順序が違うと、受入条件の定義（種類の並び）では別の形になる。
// 提案の定義（Pod ごとの種類ごとの数）と Pod ごとの並びの組は、順序を比べないので同じ形になる。
func TestFiveSendsWithOneDifferentOrder(t *testing.T) {
	seq, podSeqs, counts := map[string]int{}, map[string]int{}, map[string]int{}
	for i := 1; i <= 5; i++ {
		fill := sequentialStageRecords
		if i == 3 {
			fill = interleavedRecords
		}
		res := trace(deployment(fmt.Sprintf("bb%d", i)), fill, int64(100*i))
		sh := ShapeOf(res.Traces, 3)
		seq[sh.Seq]++
		podSeqs[sh.PodSeqs]++
		counts[sh.Counts]++
		if sh.Seq == "" || sh.SeqByPod == "" {
			t.Errorf("send %d: empty sequence", i)
		}
	}
	if len(seq) != 2 {
		t.Errorf("shapes by the requirement definition = %d, want 2", len(seq))
	}
	if len(podSeqs) != 1 || len(counts) != 1 {
		t.Errorf("shapes by per-pod sequences = %d, by counts = %d, want 1 and 1", len(podSeqs), len(counts))
	}
}

// 並びの中で、Pod の POST はその Pod の最初のステップの直前に、binding の POST はそれを送った binderBind の
// 直後に入る。種類にはコンポーネントが付く。
func TestSequencePlacesAuditStepsByLinks(t *testing.T) {
	res := trace(deployment("bs7"), interleavedRecords, 100)
	kinds, pods := Sequence(res.Traces)
	if len(kinds) != 30 {
		t.Fatalf("sequence = %d steps, want 30: %v", len(kinds), kinds)
	}
	for i, k := range kinds {
		switch k {
		case "kube-apiserver/" + LabelPodPOST:
			if kinds[i+1] != "kube-scheduler/"+PointRecv || pods[i+1] != pods[i] {
				t.Errorf("step %d: Pod の POST is followed by %s of pod %d", i, kinds[i+1], pods[i+1])
			}
		case "kube-apiserver/" + LabelBindingPOST:
			if kinds[i-1] != "kube-scheduler/"+PointBind || pods[i-1] != pods[i] {
				t.Errorf("step %d: binding の POST follows %s of pod %d", i, kinds[i-1], pods[i-1])
			}
		}
	}
	if got := strings.Join(kinds[:6], ","); got != "kube-apiserver/Pod の POST,kube-scheduler/recvPod,kube-apiserver/Pod の POST,kube-scheduler/recvPod,kube-scheduler/scheduleOnePod,kube-scheduler/schedulingCycle" {
		t.Errorf("first steps = %s", got)
	}
}

// 提案の定義: 順序は比べず、Pod ごとにどの種類も数まで比べる。名前だけを変えた送信で数が変わる種類はなかった
// ので「1回以上」にまとめる種類はなく、再試行の回数が違う送信と、binderBind の数が違う送信は別の形になる。
func TestCountsCompareEveryKind(t *testing.T) {
	shapeOf := func(retries int, extraBind bool) DeploymentShape {
		pods := deployment("cr1")
		var r rec
		for i, p := range pods {
			g := 100 + int64(i)
			r.add("recvPod", 10, informerGo, podVars("pod.", p.UID, p.Name, p.RV))
			for range retries * btoi(i == 0) {
				r.add("scheduleOnePod", scheduleGID, scheduleGo, podVars("podInfo.PodInfo.Pod.", p.UID, p.Name, p.RV))
				r.add("schedulingFailure", scheduleGID, scheduleGo, podVars("podInfo.PodInfo.Pod.", p.UID, p.Name, p.RV))
			}
			r.add("scheduleOnePod", scheduleGID, scheduleGo, podVars("podInfo.PodInfo.Pod.", p.UID, p.Name, p.RV))
			r.add("assume", scheduleGID, scheduleGo, podVars("assumedPodInfo.PodInfo.Pod.", p.UID, p.Name, p.RV))
			r.add("binderBind", g, bindingGo, podVars("p.", p.UID, p.Name, p.RV))
			if i == 0 && extraBind {
				r.add("binderBind", g, bindingGo, podVars("p.", p.UID, p.Name, p.RV))
			}
		}
		return ShapeOf(ByUID(pods, r.evs, bindings(pods)).Traces, 3)
	}
	base := shapeOf(1, false)
	if again := shapeOf(1, false); again.Counts != base.Counts {
		t.Errorf("counts of the same records = %q, want %q", again.Counts, base.Counts)
	}
	if !strings.Contains(base.Counts, "kube-scheduler/scheduleOnePod=2") || !strings.Contains(base.Counts, "kube-scheduler/assume=1") {
		t.Errorf("counts = %q, want scheduleOnePod=2 and assume=1 for the pod with a retry", base.Counts)
	}
	for name, sh := range map[string]DeploymentShape{"no retry": shapeOf(0, false), "two retries": shapeOf(2, false), "second binderBind": shapeOf(1, true)} {
		if sh.Counts == base.Counts {
			t.Errorf("%s: counts are the same as one retry: %q", name, sh.Counts)
		}
	}
	if twice := shapeOf(1, true); twice.RequiredExact {
		t.Error("required steps exact with 4 binderBind for 3 pods")
	}
	if base.RequiredExact != true {
		t.Error("required steps not exact with one retry")
	}
}

// 同じ停止の中は、Pod のトレースの並び（Pod の POST の順で決まる ts の順）ではなく、種類の名前の順に並べる。
// ts の順だけを入れ替えても、停止の番号で並べ直した並びは同じになる。
func TestSequenceByStopOrdersInsideOneStopByKind(t *testing.T) {
	pods := deployment("bs6")
	var r rec
	stagePlanRecords(&r, pods, 100)
	// pods[0] の runBindingCycle と pods[1] の scheduleOnePod を同じ回の停止にする。
	var stop int
	for i, ev := range r.evs {
		if ev.Point == "runBindingCycle" && Fields(ev).UID == pods[0].UID {
			stop = r.evs[i].Stop
		}
	}
	for i, ev := range r.evs {
		if ev.Point == "scheduleOnePod" && Fields(ev).UID == pods[1].UID {
			r.evs[i].Stop = stop
		}
	}
	ts := ByUID(pods, r.evs, bindings(pods)).Traces
	reversed := slices.Clone(ts)
	slices.Reverse(reversed)
	a, b := SequenceByStop(ts), SequenceByStop(reversed)
	if !slices.Equal(a, b) {
		t.Errorf("sequence by stop depends on the order of the traces:\n%v\n%v", a, b)
	}
	// 同じ停止の2つは、種類の名前の順（runBindingCycle、scheduleOnePod）に並ぶ。
	i := slices.Index(a, "kube-scheduler/runBindingCycle")
	if i < 0 || i+1 >= len(a) || a[i+1] != "kube-scheduler/scheduleOnePod" {
		t.Errorf("steps in one stop are not ordered by kind: %v", a)
	}
}

// 同じ回の Delve の停止で観測した2つの Pod のステップは、tracer の記録の順でしか前後が決まらない。
// 停止の番号で並べ、同じ停止の中を種類の名前で並べ直した並びでは、その揺れだけが違う送信は同じ形になる。
// 停止をまたいだ順序が違えば、並べ直しても別の形になる。
func TestSequenceByStopIgnoresOrderInsideOneStop(t *testing.T) {
	build := func(dep string, swapInStop, swapAcrossStops bool) DeploymentShape {
		pods := deployment(dep)
		var r rec
		stagePlanRecords(&r, pods, 100)
		// pods[0] の runBindingCycle と pods[1] の scheduleOnePod を同じ回の停止にする。
		var i0, i1 int
		for i, ev := range r.evs {
			switch {
			case ev.Point == "runBindingCycle" && Fields(ev).UID == pods[0].UID:
				i0 = i
			case ev.Point == "scheduleOnePod" && Fields(ev).UID == pods[1].UID:
				i1 = i
			}
		}
		if swapAcrossStops {
			r.evs[i0].Stop, r.evs[i1].Stop = r.evs[i1].Stop, r.evs[i0].Stop
			r.evs[i0].Seq, r.evs[i1].Seq = r.evs[i1].Seq, r.evs[i0].Seq
		} else {
			r.evs[i1].Stop = r.evs[i0].Stop
			if swapInStop {
				r.evs[i0].Seq, r.evs[i1].Seq = r.evs[i1].Seq, r.evs[i0].Seq
			}
		}
		return ShapeOf(ByUID(pods, r.evs, bindings(pods)).Traces, 3)
	}
	a, b := build("bs1", false, false), build("bs2", true, false)
	if a.Seq == b.Seq {
		t.Error("sequences by record order are the same although the order inside a stop differs")
	}
	if a.SeqByStop != b.SeqByStop {
		t.Errorf("sequences by stop differ:\n%s\n%s", a.SeqByStop, b.SeqByStop)
	}
	if c := build("bs3", false, true); c.SeqByStop == a.SeqByStop {
		t.Error("sequences by stop are the same although the order across stops differs")
	}
	res := trace(deployment("bs4"), stagePlanRecords, 100)
	if n := StopsWithSeveralPods(res.Traces); n != 0 {
		t.Errorf("stops with several pods = %d, want 0", n)
	}
	var r rec
	stagePlanRecords(&r, deployment("bs5"), 100)
	r.evs[1].Stop = r.evs[0].Stop // 2つの Pod の recvPod を同じ停止にする
	if n := StopsWithSeveralPods(ByUID(deployment("bs5"), r.evs, nil).Traces); n != 1 {
		t.Errorf("stops with several pods = %d, want 1", n)
	}
}

// トレースがそろわない送信（Pod のトレースが足りない、受信の tracepoint がない）は、どの定義でもそろった送信と
// 別の形にし、要るステップの数も一致しない。
func TestMissingTraceMakesAnotherShape(t *testing.T) {
	pods := deployment("bs8")
	full := ShapeOf(trace(pods, stagePlanRecords, 100).Traces, 3)

	two := ShapeOf(trace(pods[:2], stagePlanRecords, 100).Traces, 3)
	var r rec
	stagePlanRecords(&r, pods, 100)
	var noRecv []event.Event
	for _, ev := range r.evs {
		if !(ev.Point == PointRecv && Fields(ev).UID == pods[2].UID) {
			noRecv = append(noRecv, ev)
		}
	}
	missingRecv := ShapeOf(ByUID(pods, noRecv, bindings(pods)).Traces, 3)
	noEvents := ShapeOf(ByUID(pods, nil, bindings(pods)).Traces, 3)

	for name, sh := range map[string]DeploymentShape{"two pods": two, "no receive": missingRecv, "no events": noEvents} {
		if sh.Complete || sh.RequiredExact {
			t.Errorf("%s: complete=%v requiredExact=%v, want false", name, sh.Complete, sh.RequiredExact)
		}
		for def, pair := range map[string][2]string{"seq": {sh.Seq, full.Seq}, "byPod": {sh.SeqByPod, full.SeqByPod}, "byStop": {sh.SeqByStop, full.SeqByStop}, "podSeqs": {sh.PodSeqs, full.PodSeqs}, "counts": {sh.Counts, full.Counts}} {
			if !strings.HasPrefix(pair[0], incompletePrefix) || pair[0] == pair[1] {
				t.Errorf("%s: %s shape = %q, want an incomplete shape", name, def, pair[0])
			}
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
	r.add("qPop", scheduleGID, scheduleGo, with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, p.RV), "uintptr(pInfo)", "1000"))
	r.add("qUnschedulable", scheduleGID, scheduleGo, with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, p.RV), "uintptr(pInfo)", "1000"))
	r.add("qUpdate", 10, informerGo, with(podVars("newPod.", p.UID, p.Name, "150"), "oldPod.ObjectMeta.ResourceVersion", p.RV))
	r.add("qUpdate", 10, informerGo, with(podVars("newPod.", p.UID, p.Name, "151"), "oldPod.ObjectMeta.ResourceVersion", "150"))
	r.add("qMoveToActive", 30, "", with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, "151"), "uintptr(pInfo)", "1000"))
	r.add("qPop", scheduleGID, scheduleGo, with(podVars("pInfo.PodInfo.Pod.", p.UID, p.Name, "151"), "uintptr(pInfo)", "1000"))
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
	var values []string
	for _, l := range tr.Links {
		if l.Kind == KindUIDRV || l.Kind == KindUIDPointer {
			values = append(values, l.Value)
		}
	}
	want := []string{p.UID + " 100", p.UID + " 1000", p.UID + " 100", p.UID + " 150", p.UID + " 1000"}
	if !slices.Equal(values, want) {
		t.Errorf("values of links by resourceVersion and pointer = %q, want %q", values, want)
	}
	checkLinkValues(t, tr)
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

// 送信した Pod の UID を持たないイベントは、どのトレースにも入らない。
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

// 名前の検査は、UID と同じ式の前置きで読んだ名前が Pod と違うステップを数える（Delve の読み取りの整合）。
func TestNameMismatchCounted(t *testing.T) {
	p := testPod("as3", 0)
	var r rec
	r.add("recvPod", 10, informerGo, podVars("pod.", p.UID, p.Name, p.RV))
	r.add("binderBind", 100, bindingGo, podVars("p.", p.UID, "someone-else", p.RV))
	res := ByUID([]Pod{p}, r.evs, []audit.Entry{binding(p)})
	if res.Traces[0].NameMismatch != 1 {
		t.Errorf("name mismatch = %d, want 1", res.Traces[0].NameMismatch)
	}
}

func logLines(pods []Pod, attempts map[int]int) []schedlog.Line {
	var lines []schedlog.Line
	for i, p := range pods {
		key := p.Namespace + "/" + p.Name
		lines = append(lines, schedlog.Line{Message: MsgAddUnscheduled, Pod: key})
		n := attempts[i]
		if n == 0 {
			n = 1
		}
		for range n {
			lines = append(lines, schedlog.Line{Message: MsgAttemptSchedule, Pod: key})
		}
		lines = append(lines, schedlog.Line{Message: MsgAttemptBind, Pod: key})
	}
	for i := range lines {
		lines[i].No = i + 1
	}
	return lines
}

// 関連付けに使わなかった観測（名前でまとめたログ）と、Pod ごとの試行と binding の POST を送った数を比べる。
// ステップが UID でほかの Pod に入ると、両方の Pod で数が食い違う。
func TestCompareWithLogFindsStepsOnAnotherPod(t *testing.T) {
	pods := deployment("bs6")
	for name, fill := range map[string]func(*rec, []Pod, int64){"queue": queuePlanRecords, "stage": stagePlanRecords} {
		res := trace(pods, fill, 100)
		if c := CompareWithLog(res.Traces, logLines(pods, nil)); c.Checked != 3 || len(c.Mismatched) != 0 {
			t.Errorf("%s: check = %+v, want 3 pods without mismatch", name, c)
		}
	}
	var r rec
	stagePlanRecords(&r, pods, 100)
	for i := range r.evs {
		if r.evs[i].Point == PointBind && Fields(r.evs[i]).UID == pods[1].UID {
			r.evs[i].Vars["p.ObjectMeta.UID"] = pods[2].UID
		}
	}
	res := ByUID(pods, r.evs, bindings(pods))
	if c := CompareWithLog(res.Traces, logLines(pods, nil)); !slices.Equal(c.Mismatched, []string{pods[1].Name, pods[2].Name}) {
		t.Errorf("mismatched = %v, want %s and %s", c.Mismatched, pods[1].Name, pods[2].Name)
	}
	res = trace(pods, stagePlanRecords, 100)
	if c := CompareWithLog(res.Traces, logLines(pods, map[int]int{0: 2})); !slices.Equal(c.Mismatched, []string{pods[0].Name}) {
		t.Errorf("mismatched = %v, want %s (2 attempts in the log)", c.Mismatched, pods[0].Name)
	}
}

// parentGoid が、その Pod をスケジューリングした goroutine と違えば数えない。
func TestParentCheckCountsOnlyMatchingParent(t *testing.T) {
	pods := deployment("bs5")
	var r rec
	stagePlanRecords(&r, pods, 100)
	r.evs[len(r.evs)-1].Vars["runtime.curg.parentGoid"] = "77"
	res := ByUID(pods, r.evs, bindings(pods))
	if m, n := ParentCheck(res.Traces); m != 8 || n != 9 {
		t.Errorf("parentGoid matched %d/%d, want 8/9", m, n)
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

// 案D: kube-scheduler のログの pod="namespace/name" で結ぶ。形は案A〜C と同じ定義で数える。
func TestByNameLinksLogLines(t *testing.T) {
	pods := deployment("ns1")
	var lines []schedlog.Line
	for i, p := range pods {
		key := p.Namespace + "/" + p.Name
		lines = append(lines,
			schedlog.Line{No: 10 + i*10, Message: MsgAddUnscheduled, Pod: key},
			schedlog.Line{No: 11 + i*10, Message: MsgAttemptSchedule, Pod: key},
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
	sh := ShapeOf(res.Traces, 3)
	if !sh.Complete || !sh.RequiredExact {
		t.Errorf("shape = %+v, want complete and required steps exact", sh)
	}
	kinds, _ := Sequence(res.Traces)
	if got := strings.Join(kinds[:6], ","); got != "kube-apiserver/Pod の POST,kube-scheduler/Add event for unscheduled pod,kube-scheduler/Attempting to schedule pod,kube-scheduler/Attempting to bind pod to node,kube-apiserver/binding の POST,kube-scheduler/Successfully bound pod to node" {
		t.Errorf("first steps = %s", got)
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

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
