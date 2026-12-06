package correlate

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"kaidoku-dev/experiments/goroutine-corr/internal/audit"
	"kaidoku-dev/experiments/goroutine-corr/internal/event"
)

// stream は、tracer の記録の形のイベント列を組み立てる。
type stream struct {
	evs []event.Event
}

func (s *stream) add(point string, gid int64, vars map[string]string) {
	s.evs = append(s.evs, event.Event{Seq: len(s.evs) + 1, Stop: len(s.evs) + 1, Point: point, GID: gid, Vars: vars})
}

func objVars(v, ns, name, uid, rv string) map[string]string {
	return map[string]string{
		v + ".ObjectMeta.Namespace":       ns,
		v + ".ObjectMeta.Name":            name,
		v + ".ObjectMeta.UID":             uid,
		v + ".ObjectMeta.ResourceVersion": rv,
	}
}

func with(m map[string]string, kv ...string) map[string]string {
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

// deployC は、案C の tracepoint で replicas: 3 の Deployment を1つ送ったときの記録を足す。
// base で UID、resourceVersion、goroutine の ID をずらし、送信ごとに別の値にする。
// 実機の記録（runs/explore/smoke-c.jsonl）の並びを簡単にしたもの。
func (s *stream) deployC(name string, base int) Sent {
	dUID := fmt.Sprintf("d-%s", name)
	rsUID := fmt.Sprintf("rs-%s", name)
	rsName := name + "-abc"
	rv := func(n int) string { return strconv.Itoa(base + n) }
	g := func(n int) int64 { return int64(base + n) }
	dKey, rsKey := "corr/"+name, "corr/"+rsName
	const listenerD, listenerRS, listenerDRS, listenerPod = 1, 2, 3, 4

	s.add("dcAddDeployment", listenerD, objVars("d", "corr", name, dUID, rv(1)))
	s.add("qAdd", listenerD, map[string]string{"item": dKey})
	s.add("dcSync", g(10), map[string]string{"key": dKey})
	s.add("dcSyncGot", g(10), objVars("deployment", "corr", name, dUID, rv(1)))
	s.add("dcRSCreated", g(10), map[string]string{
		"newRS.ObjectMeta.Namespace": "corr", "newRS.ObjectMeta.Name": rsName,
		"newRS.ObjectMeta.OwnerReferences[0].UID": dUID,
		"createdRS.ObjectMeta.UID":                rsUID, "createdRS.ObjectMeta.ResourceVersion": rv(2),
	})
	s.add("dcAddReplicaSet", listenerDRS, with(objVars("rs", "corr", rsName, rsUID, rv(2)), "rs.ObjectMeta.OwnerReferences[0].UID", dUID))
	s.add("qAdd", listenerDRS, map[string]string{"item": dKey})
	s.add("rscAddRS", listenerRS, with(objVars("rs", "corr", rsName, rsUID, rv(2)), "rsc.GroupVersionKind.Kind", "ReplicaSet"))
	s.add("qAdd", listenerRS, map[string]string{"item": rsKey})
	s.add("rscSync", g(20), map[string]string{"key": rsKey})
	s.add("rscSyncGot", g(20), objVars("rs", "corr", rsName, rsUID, rv(2)))
	for i := 0; i < 3; i++ {
		child := g(30 + i)
		podRV := rv(3 + i)
		s.add("podCreate", child, map[string]string{"namespace": "corr", "pod.ObjectMeta.GenerateName": rsName + "-", "pod.ObjectMeta.OwnerReferences[0].UID": rsUID})
		s.add("wroteAt", child, map[string]string{"owner.Namespace": "corr", "owner.Name": rsName, "ownerUID": rsUID, "resource.Resource": "pods", "rv": podRV})
		s.add("rscAddPod", listenerPod, with(objVars("pod", "corr", fmt.Sprintf("%s-p%d", rsName, i), "pod-"+podRV, podRV),
			"pod.ObjectMeta.OwnerReferences[0].UID", rsUID, "rsc.GroupVersionKind.Kind", "ReplicaSet"))
		s.add("qAdd", listenerPod, map[string]string{"item": rsKey})
	}
	s.add("dcSync", g(10), map[string]string{"key": dKey})
	s.add("dcSyncGot", g(10), objVars("deployment", "corr", name, dUID, rv(1)))
	return Sent{Name: name, UID: dUID, RV: rv(1)}
}

// 受入条件「replicas: 3 の Deployment を送信する」: kube-controller-manager での受信と処理、
// ReplicaSet の POST、Pod の POST（3回）が1つのトレースにつながる。
func TestC_ReplicasThreeDeploymentConnectsAllSteps(t *testing.T) {
	var s stream
	sent := s.deployC("s1", 100)
	traces, _, _ := CorrelateC(s.evs, []Sent{sent}, COptions{})
	tr := traces[0]
	if tr.Covered != RequiredTotal {
		t.Fatalf("covered = %d, want %d (shape %s)", tr.Covered, RequiredTotal, tr.Shape)
	}
	if tr.Foreign != 0 {
		t.Errorf("foreign = %d, want 0", tr.Foreign)
	}
}

// 受入条件「トレースのステップどうしの関連付けを開く」: 各関連付けに、根拠になった値の種類と値が表示される。
func TestC_EveryLinkHasEvidenceKindAndValue(t *testing.T) {
	var s stream
	sent := s.deployC("s1", 100)
	traces, _, _ := CorrelateC(s.evs, []Sent{sent}, COptions{})
	kinds := map[string]bool{}
	for _, l := range traces[0].Links {
		if l.Kind == "" || l.Value == "" {
			t.Errorf("link %d->%d has no evidence: %+v", l.From, l.To, l)
		}
		kinds[l.Kind] = true
	}
	for _, k := range []string{ByUIDRV, ByKey, ByOwnerUID, ByRV} {
		if !kinds[k] {
			t.Errorf("no link by %s", k)
		}
	}
}

// 関係のない処理（ほかの名前空間のキー、ほかの送信）がトレースに混ざらない。
func TestC_UnrelatedStepsAreExcluded(t *testing.T) {
	var s stream
	s.add("qAdd", 9, map[string]string{"item": "kube-system/lease"})
	a := s.deployC("s1", 100)
	s.add("qAdd", 9, map[string]string{"item": "kube-node-lease/node-0"})
	b := s.deployC("s2", 200)
	traces, _, _ := CorrelateC(s.evs, []Sent{a, b}, COptions{})
	for _, tr := range traces {
		if tr.Foreign != 0 || tr.Covered != RequiredTotal {
			t.Errorf("%s: covered=%d foreign=%d", tr.Sent.Name, tr.Covered, tr.Foreign)
		}
	}
}

// 名前だけを変えた Deployment を5回送ると、5回とも同じ形のトレースになる。
func TestC_FiveRenamedSendsHaveSameShape(t *testing.T) {
	var s stream
	var sent []Sent
	for i := 1; i <= 5; i++ {
		sent = append(sent, s.deployC(fmt.Sprintf("s%d", i), i*100))
	}
	traces, _, _ := CorrelateC(s.evs, sent, COptions{})
	for _, tr := range traces[1:] {
		if tr.Shape != traces[0].Shape {
			t.Errorf("%s shape %q != %q", tr.Sent.Name, tr.Shape, traces[0].Shape)
		}
	}
}

// workqueue で複数のイベントが1回の処理にまとまったことを表示できる。
func TestC_CoalescedEnqueuesAreDetected(t *testing.T) {
	var s stream
	sent := s.deployC("s1", 100)
	// 2回目の sync の前に、同じキーの Add をもう1つ足し、Add の中の「すでに積まれている」分岐を通す。
	n := len(s.evs)
	last := append([]event.Event(nil), s.evs[n-2:]...)
	s.evs = s.evs[:n-2]
	s.add("qAdd", 1, map[string]string{"item": "corr/s1"})
	s.add("qMerged", 1, map[string]string{"item": "corr/s1"})
	for _, ev := range last {
		s.add(ev.Point, ev.GID, ev.Vars)
	}
	_, coal, _ := CorrelateC(s.evs, []Sent{sent}, COptions{})
	if coal[0].Inferred != 1 || coal[0].Observed != 1 {
		t.Fatalf("coalesce = %+v, want inferred 1 observed 1", coal[0])
	}
}

func TestC_HandlerLinkMismatchIsCounted(t *testing.T) {
	var s stream
	s.add("dcAddDeployment", 1, objVars("d", "corr", "s1", "u", "1"))
	s.add("qAdd", 2, map[string]string{"item": "corr/s1"}) // 別の goroutine の Add が先に来る
	_, _, st := CorrelateC(s.evs, []Sent{{Name: "s1", UID: "u", RV: "1"}}, COptions{})
	if st.HandlerLinks != 1 || st.HandlerMismatch != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

// 案A: goroutine の ID だけでは workqueue で切れ、要るステップが複数のまとまりに分かれる。
// 子 goroutine の Pod の作成は parentGoid で ReplicaSet controller の worker に結び付く。
func TestA_SplitsAtWorkqueueAndLinksChildren(t *testing.T) {
	var s stream
	p := func(n int64) map[string]string {
		return map[string]string{"runtime.curg.parentGoid": strconv.FormatInt(n, 10)}
	}
	s.add("dcAddDeployment", 1, p(0))
	s.add("dcEnqueue", 1, with(p(0), "deployment.ObjectMeta.Namespace", "corr", "deployment.ObjectMeta.Name", "s1"))
	s.add("dcSync", 10, with(p(5), "key", "corr/s1"))
	s.add("restDo", 10, with(p(5), "r.verb", "GET", "r.namespace", "kube-system", "r.resource", "serviceaccounts"))
	s.add("restDo", 10, with(p(5), "r.verb", "POST", "r.namespace", "corr", "r.resource", "replicasets"))
	s.add("dcSyncEnd", 10, p(5))
	s.add("rscSync", 20, with(p(5), "key", "corr/s1-abc"))
	for i := int64(0); i < 3; i++ {
		s.add("podCreate", 30+i, p(20))
		s.add("restDo", 30+i, with(p(20), "r.verb", "POST", "r.namespace", "corr", "r.resource", "pods"))
	}
	s.add("rscSyncEnd", 20, p(5))
	traces, st := CorrelateA(s.evs, []Sent{{Name: "s1"}})
	tr := traces[0]
	if tr.Groups != 3 {
		t.Errorf("groups = %d, want 3", tr.Groups)
	}
	if tr.Covered != 3 { // ReplicaSet の sync と3つの Pod の POST... のうち要るものは Pod の POST の3つ
		t.Errorf("covered = %d, want 3", tr.Covered)
	}
	if tr.Foreign != 1 { // ServiceAccount のトークンの GET が sync の中に入る
		t.Errorf("foreign = %d, want 1", tr.Foreign)
	}
	if st.ChildPOSTs != 3 || st.ParentMatched != 3 {
		t.Errorf("stats = %+v", st)
	}
}

// 案B: ctx がどの sync でも同じ値なら、ctx で関連付けるとほかの送信が混ざる。
func TestB_SharedCtxMixesSends(t *testing.T) {
	var s stream
	bg := "context.Context(context.backgroundCtx) {emptyCtx: context.emptyCtx {}}"
	s.add("dcSync", 10, map[string]string{"key": "corr/s1", "ctx": bg})
	s.add("dcSync", 11, map[string]string{"key": "corr/s2", "ctx": bg})
	s.add("transformResponse", 10, map[string]string{
		"req.Method": "POST", "req.URL.Path": "/apis/apps/v1/namespaces/corr/replicasets",
		"resp.Header[\"Audit-Id\"]":   "[]string len: 1, cap: 1, [\"id-1\"]",
		"req.Header[\"Traceparent\"]": "unreadable: eval error: key not found",
	})
	entries := []audit.Entry{{AuditID: "id-1", Verb: "create", URI: "/apis/apps/v1/namespaces/corr/replicasets?timeout=10s"}}
	traces, st := CorrelateB(s.evs, entries, []Sent{{Name: "s1"}, {Name: "s2"}})
	if len(st.CtxValues) != 1 {
		t.Errorf("ctx values = %v", st.CtxValues)
	}
	if traces[0].Foreign != 1 {
		t.Errorf("foreign = %d, want 1", traces[0].Foreign)
	}
	if st.AuditIDMatched != 1 || st.Traceparent != 0 {
		t.Errorf("stats = %+v", st)
	}
}

// 案D: 監査ログだけで、Deployment の POST から ReplicaSet と Pod の POST を OwnerReferences の UID でたどれる。
// kube-controller-manager での受信と処理は見えない。
func TestD_AuditLogFollowsOwnerReferences(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	entries := []audit.Entry{
		{AuditID: "a", Verb: "create", Resource: "deployments", RespUID: "d", Received: t0, Code: 201},
		{AuditID: "b", Verb: "create", Resource: "replicasets", OwnerUID: "d", RespUID: "rs", Code: 201},
	}
	for i := 1; i <= 3; i++ {
		entries = append(entries, audit.Entry{Verb: "create", Resource: "pods", OwnerUID: "rs", Code: 201, Completed: t0.Add(time.Duration(i) * time.Millisecond)})
	}
	got := CorrelateD(entries, []Sent{{Name: "s1", UID: "d"}})[0]
	if got.Covered != 4 || got.Latency != 3*time.Millisecond {
		t.Fatalf("got %+v", got)
	}
}

func TestOwner(t *testing.T) {
	cases := []struct {
		vars map[string]string
		want string
	}{
		{map[string]string{"key": "corr/s1-abc"}, "s1"},
		{map[string]string{"item": "kube-system/x"}, ""},
		{map[string]string{"owner.Namespace": "corr", "owner.Name": "s2-abc"}, "s2"},
		{map[string]string{"r.namespace": "kube-system", "r.resourceName": "deployment-controller"}, ""},
		{map[string]string{"r.namespace": "corr", "r.resourceName": ""}, "?"},
	}
	for _, c := range cases {
		if got := Owner(event.Event{Vars: c.vars}); got != c.want {
			t.Errorf("Owner(%v) = %q, want %q", c.vars, got, c.want)
		}
	}
}

// Delve の同じ回の停止で enqueue と sync を観測すると、前後関係だけの規則では誤った sync に結び付く。
// Add の中の分岐（ここでは分岐の観測がないので処理中だった）と Done の積み直しを使うと、正しい sync に結び付く。
func TestC_SameStopOrderIsResolvedByAddBranch(t *testing.T) {
	mk := func() []event.Event {
		return []event.Event{
			{Seq: 1, Stop: 1, Point: "dcAddDeployment", GID: 5, Vars: objVars("d", "corr", "s1", "u", "1")},
			{Seq: 2, Stop: 2, Point: "qAdd", GID: 5, Vars: map[string]string{"item": "corr/s1"}},
			{Seq: 3, Stop: 2, Point: "dcSync", GID: 10, Vars: map[string]string{"key": "corr/s1"}},
			// ロックを取ったときには処理中だったので、dirty に入れるだけで積まない（qPushed がない）。
			{Seq: 4, Stop: 3, Point: "qInsert", GID: 5, Vars: map[string]string{"item": "corr/s1"}},
			{Seq: 5, Stop: 4, Point: "qRequeue", GID: 10, Vars: map[string]string{"item": "corr/s1"}},
			{Seq: 6, Stop: 5, Point: "dcSync", GID: 10, Vars: map[string]string{"key": "corr/s1"}},
		}
	}
	target := func(opts COptions) int {
		traces, _, st := CorrelateC(mk(), []Sent{{Name: "s1", UID: "u", RV: "1"}}, opts)
		if st.SameStop != 1 {
			t.Errorf("same stop = %d, want 1", st.SameStop)
		}
		for _, l := range traces[0].Links {
			if l.From == 2 {
				return l.To
			}
		}
		return 0
	}
	if got := target(COptions{}); got != 3 {
		t.Errorf("order only: qAdd -> %d, want 3 (the wrong sync, as observed on the machine)", got)
	}
	if got := target(COptions{AddBranch: true}); got != 6 {
		t.Errorf("with Add branch: qAdd -> %d, want 6", got)
	}
}

// ハンドラの enqueue を goroutine の ID で選ぶと、ほかの goroutine の同じキーの Add と取り違えない。
func TestC_GoroutineInCallPicksHandlersOwnEnqueue(t *testing.T) {
	evs := []event.Event{
		{Seq: 1, Stop: 1, Point: "dcAddDeployment", GID: 1, Vars: objVars("d", "corr", "s1", "u", "1")},
		{Seq: 2, Stop: 2, Point: "qAdd", GID: 2, Vars: map[string]string{"item": "corr/s1"}},
		{Seq: 3, Stop: 2, Point: "qAdd", GID: 1, Vars: map[string]string{"item": "corr/s1"}},
	}
	traces, _, st := CorrelateC(evs, []Sent{{Name: "s1", UID: "u", RV: "1"}}, COptions{GoroutineInCall: true})
	if st.HandlerMismatch != 1 {
		t.Errorf("mismatch = %d, want 1", st.HandlerMismatch)
	}
	found := false
	for _, l := range traces[0].Links {
		if l.From == 1 {
			found = true
			if l.To != 3 {
				t.Errorf("handler linked to %d, want 3", l.To)
			}
		}
	}
	if !found {
		t.Error("handler has no link")
	}
}
