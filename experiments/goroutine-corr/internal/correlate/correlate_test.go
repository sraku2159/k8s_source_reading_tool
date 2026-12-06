package correlate

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"kaidoku-dev/experiments/goroutine-corr/internal/audit"
	"kaidoku-dev/experiments/goroutine-corr/internal/event"
)

// chosen は記録で選んだ規則（関数の呼び出しの中の goroutine の ID と、Add の中の分岐を使う）。
var chosen = COptions{GoroutineInCall: true, AddBranch: true}

// op は tracer の記録の1行（seq と stop は並べたときに振る）。
type op struct {
	point string
	gid   int64
	vars  map[string]string
}

// chunk は1つの goroutine が続けて行う処理の記録。goroutine の中の順序を保つため、交互に並べるときも分けない。
type chunk []op

// stream は、tracer の記録の形のイベント列を組み立てる。
type stream struct {
	evs []event.Event
}

// add はイベントを1つ足す。止まった回の番号は seq と同じにする（1回の停止で1つ）。
func (s *stream) add(point string, gid int64, vars map[string]string) {
	s.evs = append(s.evs, event.Event{Seq: len(s.evs) + 1, Stop: len(s.evs) + 1, Point: point, GID: gid, Vars: vars})
}

func (s *stream) addChunk(c chunk) {
	for _, o := range c {
		s.add(o.point, o.gid, o.vars)
	}
}

// interleave は、送信ごとの chunk の列を、1つずつ交互に並べる。
func (s *stream) interleave(sends ...[]chunk) {
	for i := 0; ; i++ {
		done := true
		for _, cs := range sends {
			if i < len(cs) {
				s.addChunk(cs[i])
				done = false
			}
		}
		if done {
			return
		}
	}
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

func item(k string) map[string]string { return map[string]string{"item": k} }

// listener の goroutine。実機と同じく、送信のあいだで同じ goroutine を使い回す。
const listenerD, listenerDRS, listenerRS, listenerPod = 1, 2, 3, 4

// deploySpec は deployC で作る送信1つの記録の作り方。
type deploySpec struct {
	name string
	// base で UID、resourceVersion、worker の goroutine の ID をずらし、送信ごとに別の値にする。
	base int
	// syncs は Deployment controller の sync の回数（4〜9）。実機と同じく、Deployment の status の更新の
	// 数（statusUpdates）は送信によらず同じにし、そのうちいくつが積まれたものにまとまる（qMerged の
	// あと qTouch）かで sync の回数を変える。
	syncs int
}

// statusUpdates は deployC の Deployment の status の更新の数。sync は、最初の2回と、まとまらなかった
// 更新ごとに1回走るので、まとまる更新の数は statusUpdates+2-syncs になる。
const statusUpdates = 7

// deployC は、案C の tracepoint で replicas: 3 の Deployment を1つ送ったときの記録を、chunk の列で返す。
// workqueue の Add の中の4つの分岐をすべて通す。
//
//   - 新しく積んだ（qInsert のあと qPushed）: 最初の enqueue と、status の更新の enqueue
//   - 処理中だった（qInsert だけ）: ReplicaSet の ADDED の enqueue と、1つ目の Pod の ADDED の enqueue
//   - 処理中で、すでにまとめられていた（qMerged だけ）: 2つ目と3つ目の Pod の ADDED の enqueue
//   - 積まれたものにまとめた（qMerged のあと qTouch）: 奇数番目の繰り返しの2つ目の enqueue
//
// 実機の記録（results/run4/events-c.jsonl.gz）の並びを簡単にしたもの。
func deployC(sp deploySpec) ([]chunk, Sent) {
	name, base := sp.name, sp.base
	dUID, rsUID := "d-"+name, "rs-"+name
	rsName := name + "-abc"
	rv := func(n int) string { return strconv.Itoa(base + n) }
	g := func(n int) int64 { return int64(base + n) }
	dKey, rsKey := "corr/"+name, "corr/"+rsName
	workerD, workerRS := g(10), g(20)
	var cs []chunk

	// Deployment の ADDED: 新しく積む。
	cs = append(cs, chunk{
		{"dcAddDeployment", listenerD, objVars("d", "corr", name, dUID, rv(1))},
		{"qAdd", listenerD, item(dKey)}, {"qInsert", listenerD, item(dKey)}, {"qPushed", listenerD, item(dKey)},
	})
	cs = append(cs, chunk{
		{"dcSync", workerD, map[string]string{"key": dKey}},
		{"dcSyncGot", workerD, objVars("deployment", "corr", name, dUID, rv(1))},
		{"dcRSCreated", workerD, map[string]string{
			"newRS.ObjectMeta.Namespace": "corr", "newRS.ObjectMeta.Name": rsName,
			"newRS.ObjectMeta.OwnerReferences[0].UID": dUID,
			"createdRS.ObjectMeta.UID":                rsUID, "createdRS.ObjectMeta.ResourceVersion": rv(2),
		}},
	})
	// ReplicaSet の ADDED: Deployment controller は1回目の sync の処理中なので、積まずに dirty に入れる。
	cs = append(cs, chunk{
		{"dcAddReplicaSet", listenerDRS, with(objVars("rs", "corr", rsName, rsUID, rv(2)), "rs.ObjectMeta.OwnerReferences[0].UID", dUID)},
		{"qAdd", listenerDRS, item(dKey)}, {"qInsert", listenerDRS, item(dKey)},
	})
	cs = append(cs, chunk{
		{"rscAddRS", listenerRS, with(objVars("rs", "corr", rsName, rsUID, rv(2)), "rsc.GroupVersionKind.Kind", "ReplicaSet")},
		{"qAdd", listenerRS, item(rsKey)}, {"qInsert", listenerRS, item(rsKey)}, {"qPushed", listenerRS, item(rsKey)},
	})
	cs = append(cs, chunk{{"qRequeue", workerD, item(dKey)}}) // 1回目の sync の Done が積み直す
	cs = append(cs, chunk{
		{"rscSync", workerRS, map[string]string{"key": rsKey}},
		{"rscSyncGot", workerRS, objVars("rs", "corr", rsName, rsUID, rv(2))},
	})
	for i := 0; i < 3; i++ {
		child := g(30 + i)
		podRV := rv(3 + i)
		cs = append(cs, chunk{
			{"podCreate", child, map[string]string{"namespace": "corr", "pod.ObjectMeta.GenerateName": rsName + "-", "pod.ObjectMeta.OwnerReferences[0].UID": rsUID}},
			{"wroteAt", child, map[string]string{"owner.Namespace": "corr", "owner.Name": rsName, "ownerUID": rsUID, "resource.Resource": "pods", "rv": podRV}},
		})
		branch := []op{{"qInsert", listenerPod, item(rsKey)}} // ReplicaSet controller は sync の処理中
		if i > 0 {
			branch = []op{{"qMerged", listenerPod, item(rsKey)}} // 処理中で、すでに dirty にある
		}
		cs = append(cs, append(chunk{
			{"rscAddPod", listenerPod, with(objVars("pod", "corr", fmt.Sprintf("%s-p%d", rsName, i), "pod-"+podRV, podRV),
				"pod.ObjectMeta.OwnerReferences[0].UID", rsUID, "rsc.GroupVersionKind.Kind", "ReplicaSet")},
			{"qAdd", listenerPod, item(rsKey)},
		}, branch...))
	}
	cs = append(cs, chunk{
		{"qRequeue", workerRS, item(rsKey)},
		{"rscSync", workerRS, map[string]string{"key": rsKey}},
		{"rscSyncGot", workerRS, objVars("rs", "corr", rsName, rsUID, rv(6))},
	})
	cs = append(cs, chunk{
		{"dcSync", workerD, map[string]string{"key": dKey}},
		{"dcSyncGot", workerD, objVars("deployment", "corr", name, dUID, rv(1))},
	})
	// status の更新による enqueue と sync の繰り返し。
	cur := 1
	update := func(branch ...string) chunk {
		old := cur
		cur = 10 + cur
		c := chunk{
			{"dcUpdateDeployment", listenerD, with(objVars("curD", "corr", name, dUID, rv(cur)), "oldD.ObjectMeta.ResourceVersion", rv(old))},
			{"qAdd", listenerD, item(dKey)},
		}
		for _, b := range branch {
			c = append(c, op{b, listenerD, item(dKey)})
		}
		return c
	}
	sync := func() chunk {
		return chunk{
			{"dcSync", workerD, map[string]string{"key": dKey}},
			{"dcSyncGot", workerD, objVars("deployment", "corr", name, dUID, rv(cur))},
		}
	}
	merges := sp.mergedUpdates()
	for r := 0; r < statusUpdates; r++ {
		if r > 0 && merges > 0 {
			cs = append(cs, update("qMerged", "qTouch")) // 前の更新の要素がまだ積まれている
			merges--
			continue
		}
		if r > 0 {
			cs = append(cs, sync())
		}
		cs = append(cs, update("qInsert", "qPushed"))
	}
	cs = append(cs, sync())
	return cs, Sent{Name: name, UID: dUID, RV: rv(1)}
}

// mergedUpdates は、status の更新のうち、積まれたものにまとまる数。
func (sp deploySpec) mergedUpdates() int { return statusUpdates + 2 - sp.syncs }

// mergedCount は deployC の記録で、まとめられた enqueue（qMerged）の数。Pod の ADDED の2つと、
// status の更新のうちまとまったもの。
func (sp deploySpec) mergedCount() int { return 2 + sp.mergedUpdates() }

// 受入条件「replicas: 3 の Deployment を送信する」: kube-controller-manager での受信と処理、
// ReplicaSet の POST、Pod の POST（3回）が1つのトレースにつながる。
func TestC_ReplicasThreeDeploymentConnectsAllSteps(t *testing.T) {
	var s stream
	cs, sent := deployC(deploySpec{name: "s1", base: 100, syncs: 5})
	s.interleave(cs)
	traces, _, _ := CorrelateC(s.evs, []Sent{sent}, chosen)
	tr := traces[0]
	if tr.Covered != RequiredTotal {
		t.Fatalf("covered = %d, want %d (counts %s)", tr.Covered, RequiredTotal, tr.Counts)
	}
	if tr.Foreign != 0 {
		t.Errorf("foreign = %d, want 0", tr.Foreign)
	}
	// Deployment controller の sync は spec の syncs 回で、すべてトレースに入る。
	syncs := 0
	for _, st := range tr.Steps {
		if s.evs[st-1].Point == "dcSync" {
			syncs++
		}
	}
	if syncs != 5 {
		t.Errorf("Deployment syncs in trace = %d, want 5", syncs)
	}
}

// 受入条件「トレースのステップどうしの関連付けを開く」: 各関連付けに、根拠になった値の種類と値が表示される。
func TestC_EveryLinkHasEvidenceKindAndValue(t *testing.T) {
	var s stream
	cs, sent := deployC(deploySpec{name: "s1", base: 100, syncs: 4})
	s.interleave(cs)
	traces, _, _ := CorrelateC(s.evs, []Sent{sent}, chosen)
	kinds := map[string]bool{}
	for _, l := range traces[0].Links {
		if l.Kind == "" || l.Value == "" {
			t.Errorf("link %d->%d has no evidence: %+v", l.From, l.To, l)
		}
		kinds[l.Kind] = true
	}
	for _, k := range []string{ByUIDRV, ByKey, ByOwnerUID, ByRV, ByGoroutine + " と " + ByKey} {
		if !kinds[k] {
			t.Errorf("no link by %s", k)
		}
	}
}

// 受入条件「リースの更新などの関係のない処理が混ざらない」: 2つの送信の記録を交互に並べ、リースの更新と
// ほかの名前空間のキーの Add を挟んでも、トレースにはその送信のステップだけが入る。
func TestC_UnrelatedStepsAreExcluded(t *testing.T) {
	var s stream
	lease := []chunk{
		{{"qAdd", 9, item("kube-node-lease/node-0")}, {"qInsert", 9, item("kube-node-lease/node-0")}, {"qPushed", 9, item("kube-node-lease/node-0")}},
		{{"qAdd", 9, item("*garbagecollector.event {eventType: updateEvent, obj: *v1.Lease}")}, {"qInsert", 9, item("*garbagecollector.event")}},
	}
	a, sa := deployC(deploySpec{name: "s1", base: 100, syncs: 5})
	b, sb := deployC(deploySpec{name: "s2", base: 200, syncs: 4})
	s.interleave(a, lease, b)
	traces, _, _ := CorrelateC(s.evs, []Sent{sa, sb}, chosen)
	for _, tr := range traces {
		if tr.Foreign != 0 || tr.Covered != RequiredTotal {
			t.Errorf("%s: covered=%d foreign=%d", tr.Sent.Name, tr.Covered, tr.Foreign)
		}
		for _, st := range tr.Steps {
			if o := Owner(s.evs[st-1]); o != tr.Sent.Name && o != "?" {
				t.Errorf("%s: step %d (%s) belongs to %q", tr.Sent.Name, st, s.evs[st-1].Point, o)
			}
		}
	}
}

// 受入条件「名前だけを変えた Deployment を5回送信する」: 実機と同じく、Deployment controller の sync の回数を
// 送信ごとに 4〜9 回で変えると、受入条件の定義（ステップの種類の並び）では同じ形にならない。
// 提案する定義（NormShape。sync の繰り返しと workqueue の中の処理だけを1回以上にまとめる）では同じ形になる。
func TestC_FiveRenamedSendsWithVaryingSyncs(t *testing.T) {
	var s stream
	var sends [][]chunk
	var sent []Sent
	for i, syncs := range []int{4, 9, 5, 7, 6} {
		cs, st := deployC(deploySpec{name: fmt.Sprintf("s%d", i+1), base: (i + 1) * 100, syncs: syncs})
		sends = append(sends, cs)
		sent = append(sent, st)
	}
	s.interleave(sends...)
	traces, _, _ := CorrelateC(s.evs, sent, chosen)
	shapes, norms := map[string]bool{}, map[string]bool{}
	for _, tr := range traces {
		if tr.Covered != RequiredTotal || tr.Foreign != 0 || !tr.RequiredExact {
			t.Errorf("%s: covered=%d foreign=%d exact=%v", tr.Sent.Name, tr.Covered, tr.Foreign, tr.RequiredExact)
		}
		shapes[tr.Shape] = true
		norms[tr.NormShape] = true
	}
	if len(shapes) != 5 {
		t.Errorf("requirement shapes = %d kinds, want 5 (the number of syncs differs)", len(shapes))
	}
	if len(norms) != 1 {
		t.Errorf("norm shapes = %d kinds, want 1: %v", len(norms), norms)
	}
}

// without は、chunk の列から drop に当たる記録を除く。
func without(cs []chunk, drop func(op) bool) []chunk {
	var out []chunk
	for _, c := range cs {
		var nc chunk
		for _, o := range c {
			if !drop(o) {
				nc = append(nc, o)
			}
		}
		if len(nc) > 0 {
			out = append(out, nc)
		}
	}
	return out
}

// 提案する定義は、欠けたトレースを見分ける。Pod の POST が1つ足りないトレースと、ReplicaSet の POST が
// ないトレースは、欠けていないトレースと形が変わる。
func TestC_NormShapeDetectsBrokenTraces(t *testing.T) {
	spec := deploySpec{name: "s1", base: 100, syncs: 5}
	full, sent := deployC(spec)
	normOf := func(cs []chunk) Trace {
		var s stream
		s.interleave(cs)
		traces, _, _ := CorrelateC(s.evs, []Sent{sent}, chosen)
		return traces[0]
	}
	want := normOf(full)
	if !want.RequiredExact {
		t.Fatalf("full trace: required exact = false (%s)", want.NormShape)
	}
	thirdPod := int64(spec.base + 32) // deployC の3つ目の Pod の子 goroutine
	cases := map[string][]chunk{
		"Pod の POST が1つ足りない":    without(full, func(o op) bool { return o.gid == thirdPod }),
		"ReplicaSet の POST がない": without(full, func(o op) bool { return o.point == "dcRSCreated" }),
	}
	for name, cs := range cases {
		got := normOf(cs)
		if got.NormShape == want.NormShape {
			t.Errorf("%s: norm shape unchanged: %s", name, got.NormShape)
		}
		if got.RequiredExact {
			t.Errorf("%s: required exact = true", name)
		}
	}
}

// miniTrace は、受信、処理、ReplicaSet の POST と、pods に並べた送信の Pod の POST からなるトレースを、
// finish で数える。
func miniTrace(pods ...string) Trace {
	kind := func(ev event.Event) string {
		switch ev.Point {
		case "recv":
			return StepReceive
		case "sync":
			return StepSync
		case "rs":
			return StepRSPost
		case "pod":
			return StepPodPost
		}
		return ""
	}
	evs := map[int]event.Event{
		1: {Seq: 1, Point: "recv", Vars: map[string]string{"key": "corr/s1"}},
		2: {Seq: 2, Point: "sync", Vars: map[string]string{"key": "corr/s1"}},
		3: {Seq: 3, Point: "rs", Vars: map[string]string{"key": "corr/s1"}},
	}
	tr := Trace{Sent: Sent{Name: "s1"}, Steps: []int{1, 2, 3}}
	for i, owner := range pods {
		evs[10+i] = event.Event{Seq: 10 + i, Point: "pod", Vars: map[string]string{"key": "corr/" + owner}}
		tr.Steps = append(tr.Steps, 10+i)
	}
	finish(&tr, evs, kind)
	return tr
}

// RequiredExact は、ほかの送信のステップが混ざって要るステップが多すぎるトレースも見分ける。
func TestRequiredExactCountsAllSteps(t *testing.T) {
	if tr := miniTrace("s1", "s1", "s1"); !tr.RequiredExact || tr.Covered != RequiredTotal {
		t.Errorf("own steps only: exact=%v covered=%d", tr.RequiredExact, tr.Covered)
	}
	if tr := miniTrace("s1", "s1", "s1", "s2"); tr.RequiredExact || tr.Covered != RequiredTotal || tr.Foreign != 1 {
		t.Errorf("with a foreign Pod POST: exact=%v covered=%d foreign=%d", tr.RequiredExact, tr.Covered, tr.Foreign)
	}
}

// 提案する定義は、送信で数が決まるステップ（Pod の作成と POST、Deployment の更新のハンドラ、enqueue）の
// 数を比べ、sync の繰り返しの数は比べない。
func TestNormShapeCountsOnlyNonRepeatedKinds(t *testing.T) {
	norm := func(points map[string]int) string {
		evs := map[int]event.Event{}
		tr := Trace{Sent: Sent{Name: "s1"}}
		seq := 0
		for p, n := range points {
			for range n {
				seq++
				ev := event.Event{Seq: seq, Point: p, Vars: map[string]string{"key": "corr/s1"}}
				if p == "wroteAt" {
					ev.Vars["resource.Resource"] = "pods"
				}
				evs[seq] = ev
				tr.Steps = append(tr.Steps, seq)
			}
		}
		finish(&tr, evs, func(event.Event) string { return "" })
		return tr.NormShape
	}
	base := map[string]int{"podCreate": 3, "wroteAt": 3, "rscAddPod": 3, "dcUpdateDeployment": 3, "qAdd": 9, "dcSync": 4}
	changed := func(k string, n int) map[string]int {
		m := map[string]int{}
		for p, c := range base {
			m[p] = c
		}
		m[k] = n
		return m
	}
	want := norm(base)
	for _, k := range []string{"podCreate", "wroteAt", "rscAddPod", "dcUpdateDeployment", "qAdd"} {
		if got := norm(changed(k, base[k]+1)); got == want {
			t.Errorf("%s: count change not reflected in norm shape %s", k, got)
		}
	}
	if got := norm(changed("dcSync", 9)); got != want {
		t.Errorf("dcSync: repeat count changed the norm shape: %s != %s", got, want)
	}
}

// 形は画面に出るトレースの形なので、ほかの送信のステップも数える。ほかの送信のステップが混ざった
// トレースは、混ざっていないトレースと形が変わる。
func TestShapeIncludesForeignSteps(t *testing.T) {
	clean := miniTrace("s1", "s1", "s1")
	mixed := miniTrace("s1", "s1", "s1", "s2")
	if mixed.NormShape == clean.NormShape {
		t.Errorf("norm shape unchanged by a foreign step: %s", mixed.NormShape)
	}
	if mixed.Counts == clean.Counts || mixed.Shape == clean.Shape {
		t.Errorf("requirement shape unchanged by a foreign step: %s", mixed.Counts)
	}
}

// coalesce の Counted は、Add と sync の入口の数だけから数え、関連付けの規則に依らない。前後関係だけの
// 規則が誤った sync に結んだ場面では、推定（Inferred）と食い違う。
func TestC_CountedCoalesceIsIndependentOfRule(t *testing.T) {
	const k = "corr/s1"
	mk := func() []event.Event {
		evs := []event.Event{
			{Point: "dcAddDeployment", GID: 1, Vars: objVars("d", "corr", "s1", "u", "1")},
			{Point: "qAdd", GID: 2, Vars: item(k)}, // 先に積まれる、ほかのハンドラの Add
			{Point: "qInsert", GID: 2, Vars: item(k)},
			{Point: "qPushed", GID: 2, Vars: item(k)},
			{Point: "qAdd", GID: 1, Vars: item(k)},                        // 対象の Add の入口
			{Point: "dcSync", GID: 10, Vars: map[string]string{"key": k}}, // ロックを取る前に、先に積まれた分の sync が始まる
			{Point: "qInsert", GID: 1, Vars: item(k)},                     // 処理中なので積まない
			{Point: "qRequeue", GID: 10, Vars: item(k)},
			{Point: "dcSync", GID: 10, Vars: map[string]string{"key": k}},
		}
		for i := range evs {
			evs[i].Seq, evs[i].Stop = i+1, i+1
		}
		return evs
	}
	sent := []Sent{{Name: "s1", UID: "u", RV: "1"}}
	_, coal, _ := CorrelateC(mk(), sent, COptions{})
	if c := coal[0]; c.Counted != 0 || c.Observed != 0 || c.Inferred != 1 {
		t.Errorf("order only: %+v, want counted 0 observed 0 inferred 1", c)
	}
	_, coal, _ = CorrelateC(mk(), sent, chosen)
	if c := coal[0]; c.Counted != 0 || c.Inferred != 0 {
		t.Errorf("chosen rule: %+v, want counted 0 inferred 0", c)
	}
}

// 受入条件「workqueue で複数のイベントが1回の処理にまとまったことを表示する」: 2つの送信を交互に並べても、
// 1回の sync に結び付いた enqueue の数から数えたまとまりが、Add の中の分岐の観測（qMerged）と一致する。
func TestC_CoalescedEnqueuesAreDetected(t *testing.T) {
	var s stream
	sa := deploySpec{name: "s1", base: 100, syncs: 6}
	sb := deploySpec{name: "s2", base: 200, syncs: 5}
	a, senta := deployC(sa)
	b, sentb := deployC(sb)
	s.interleave(a, b)
	_, coal, _ := CorrelateC(s.evs, []Sent{senta, sentb}, chosen)
	for i, sp := range []deploySpec{sa, sb} {
		want := sp.mergedCount()
		if coal[i].Inferred != want || coal[i].Observed != want || coal[i].Counted != want {
			t.Errorf("%s: coalesce = %+v, want inferred, observed and counted %d", sp.name, coal[i], want)
		}
	}
}

// Add の中の4つの分岐のそれぞれで、Add の入口に止まってからロックを取るまでに worker が進んだ場面を作る。
// 前後関係だけの規則は入口の直後の sync（誤り）に結び、選んだ規則は分岐で決まる sync に結ぶ。
func TestC_AddBranchPicksSync(t *testing.T) {
	const k = "corr/s1"
	const sameStop = -1 // 前のイベントと同じ回の停止に入れる印
	handler := event.Event{Point: "dcAddDeployment", GID: 1, Vars: objVars("d", "corr", "s1", "u", "1")}
	cases := []struct {
		name string
		// evs は handler（seq 1）のあとに続く記録。seq 2 が対象の Add の入口。
		evs        []event.Event
		wrong, hit int
	}{
		{
			name: "新しく積んだ",
			evs: []event.Event{
				{Point: "qAdd", GID: 1, Vars: item(k)},
				{Point: "dcSync", GID: 10, Vars: map[string]string{"key": k}}, // 前に積まれた分の sync（Done まで終わる）
				{Point: "qInsert", GID: 1, Vars: item(k)},
				{Point: "qPushed", GID: 1, Vars: item(k)},
				{Point: "dcSync", GID: 10, Vars: map[string]string{"key": k}},
			},
			wrong: 3, hit: 6,
		},
		{
			name: "積まれたものにまとめた",
			evs: []event.Event{
				{Point: "qAdd", GID: 1, Vars: item(k)},
				{Point: "dcSync", GID: 10, Vars: map[string]string{"key": k}},
				{Point: "qAdd", GID: 2, Vars: item(k)}, // ほかの goroutine が先にロックを取って積む
				{Point: "qInsert", GID: 2, Vars: item(k)},
				{Point: "qPushed", GID: 2, Vars: item(k)},
				{Point: "qMerged", GID: 1, Vars: item(k)},
				{Point: "qTouch", GID: 1, Vars: item(k)},
				{Point: "dcSync", GID: 10, Vars: map[string]string{"key": k}},
			},
			wrong: 3, hit: 9,
		},
		{
			// sync の入口はロックの外なので、Push の行と同じ回に止まることがある。その sync は Push より前に
			// Get した処理なので、結ばない。
			name: "新しく積んだ回と同じ回に、前の sync が止まった",
			evs: []event.Event{
				{Point: "qAdd", GID: 1, Vars: item(k)},
				{Point: "qInsert", GID: 1, Vars: item(k)},
				{Point: "qPushed", GID: 1, Vars: item(k)},
				{Point: "dcSync", GID: 10, Vars: map[string]string{"key": k}, Stop: sameStop},
				{Point: "dcSync", GID: 11, Vars: map[string]string{"key": k}},
			},
			wrong: 5, hit: 6,
		},
		{
			name: "処理中だった",
			evs: []event.Event{
				{Point: "qAdd", GID: 1, Vars: item(k)},
				{Point: "dcSync", GID: 10, Vars: map[string]string{"key": k}}, // ロックを取る前に始まった sync
				{Point: "qInsert", GID: 1, Vars: item(k)},
				{Point: "qRequeue", GID: 10, Vars: item(k)},
				{Point: "dcSync", GID: 10, Vars: map[string]string{"key": k}},
			},
			wrong: 3, hit: 6,
		},
		{
			name: "処理中で、すでにまとめられていた",
			evs: []event.Event{
				{Point: "qAdd", GID: 1, Vars: item(k)},
				{Point: "dcSync", GID: 10, Vars: map[string]string{"key": k}},
				{Point: "qAdd", GID: 2, Vars: item(k)},
				{Point: "qInsert", GID: 2, Vars: item(k)},
				{Point: "qMerged", GID: 1, Vars: item(k)},
				{Point: "qRequeue", GID: 10, Vars: item(k)},
				{Point: "dcSync", GID: 10, Vars: map[string]string{"key": k}},
			},
			wrong: 3, hit: 8,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			target := func(opts COptions) int {
				evs := []event.Event{handler}
				evs[0].Seq, evs[0].Stop = 1, 1
				for i, e := range c.evs {
					same := e.Stop == sameStop
					e.Seq, e.Stop = i+2, i+2
					if same {
						e.Stop = evs[len(evs)-1].Stop
					}
					evs = append(evs, e)
				}
				traces, _, _ := CorrelateC(evs, []Sent{{Name: "s1", UID: "u", RV: "1"}}, opts)
				for _, l := range traces[0].Links {
					if l.From == 2 {
						return l.To
					}
				}
				return 0
			}
			if got := target(COptions{}); got != c.wrong {
				t.Errorf("order only: qAdd -> %d, want %d", got, c.wrong)
			}
			if got := target(chosen); got != c.hit {
				t.Errorf("chosen rule: qAdd -> %d, want %d", got, c.hit)
			}
		})
	}
}

// Delve の同じ回の停止で enqueue と sync を観測すると、前後関係だけの規則では誤った sync に結び付く。
// Add の中の分岐（ここでは処理中だった）と Done の積み直しを使うと、正しい sync に結び付く。
func TestC_SameStopOrderIsResolvedByAddBranch(t *testing.T) {
	mk := func() []event.Event {
		return []event.Event{
			{Seq: 1, Stop: 1, Point: "dcAddDeployment", GID: 5, Vars: objVars("d", "corr", "s1", "u", "1")},
			{Seq: 2, Stop: 2, Point: "qAdd", GID: 5, Vars: item("corr/s1")},
			{Seq: 3, Stop: 2, Point: "dcSync", GID: 10, Vars: map[string]string{"key": "corr/s1"}},
			// ロックを取ったときには処理中だったので、dirty に入れるだけで積まない（qPushed がない）。
			{Seq: 4, Stop: 3, Point: "qInsert", GID: 5, Vars: item("corr/s1")},
			{Seq: 5, Stop: 4, Point: "qRequeue", GID: 10, Vars: item("corr/s1")},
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
	if got := target(chosen); got != 6 {
		t.Errorf("chosen rule: qAdd -> %d, want 6", got)
	}
}

// ハンドラの enqueue を goroutine の ID で選ぶと、ほかの goroutine の同じキーの Add と取り違えない。
func TestC_GoroutineInCallPicksHandlersOwnEnqueue(t *testing.T) {
	evs := []event.Event{
		{Seq: 1, Stop: 1, Point: "dcAddDeployment", GID: 1, Vars: objVars("d", "corr", "s1", "u", "1")},
		{Seq: 2, Stop: 2, Point: "qAdd", GID: 2, Vars: item("corr/s1")},
		{Seq: 3, Stop: 2, Point: "qAdd", GID: 1, Vars: item("corr/s1")},
	}
	traces, _, st := CorrelateC(evs, []Sent{{Name: "s1", UID: "u", RV: "1"}}, chosen)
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

// ハンドラ -> enqueue -> sync とたどった先で、sync が読んだ版がハンドラの版より古ければ数える。
func TestC_RVCheckCountsBackwardSync(t *testing.T) {
	evs := []event.Event{
		{Seq: 1, Stop: 1, Point: "dcAddDeployment", GID: 1, Vars: objVars("d", "corr", "s1", "u", "5")},
		{Seq: 2, Stop: 2, Point: "qAdd", GID: 1, Vars: item("corr/s1")},
		{Seq: 3, Stop: 3, Point: "dcSync", GID: 10, Vars: map[string]string{"key": "corr/s1"}},
		{Seq: 4, Stop: 4, Point: "dcSyncGot", GID: 10, Vars: objVars("deployment", "corr", "s1", "u", "4")},
	}
	_, _, st := CorrelateC(evs, []Sent{{Name: "s1", UID: "u", RV: "5"}}, COptions{})
	if st.RVChecked != 1 || st.RVBackward != 1 {
		t.Errorf("stats = %+v, want 1 checked and 1 backward", st)
	}
	var s stream
	cs, sent := deployC(deploySpec{name: "s1", base: 100, syncs: 5})
	s.interleave(cs)
	_, _, st = CorrelateC(s.evs, []Sent{sent}, chosen)
	if st.RVChecked == 0 || st.RVBackward != 0 {
		t.Errorf("deployC stats = %+v, want some checked and 0 backward", st)
	}
}

func TestC_HandlerLinkMismatchIsCounted(t *testing.T) {
	var s stream
	s.add("dcAddDeployment", 1, objVars("d", "corr", "s1", "u", "1"))
	s.add("qAdd", 2, item("corr/s1")) // 別の goroutine の Add が先に来る
	_, _, st := CorrelateC(s.evs, []Sent{{Name: "s1", UID: "u", RV: "1"}}, COptions{})
	if st.HandlerLinks != 1 || st.HandlerMismatch != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

// 案A: goroutine の ID だけでは workqueue で切れ、要るステップが複数のまとまりに分かれる。
// 子 goroutine の Pod の作成は parentGoid で ReplicaSet controller の worker に結び付く。
// 繰り返しの sync のまとまりは要るステップの種類（処理）を含むので Groups に数えるが、要るステップ6つを
// 集めるのに要るのは、ハンドラ、最初の Deployment controller の sync、ReplicaSet controller の sync の3つ。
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
	s.add("dcSync", 11, with(p(5), "key", "corr/s1")) // status の更新による繰り返しの sync
	s.add("dcSyncEnd", 11, p(5))
	traces, st := CorrelateA(s.evs, []Sent{{Name: "s1"}})
	tr := traces[0]
	if tr.Groups != 4 {
		t.Errorf("groups = %d, want 4", tr.Groups)
	}
	if tr.NeededGroups != 3 {
		t.Errorf("needed groups = %d, want 3", tr.NeededGroups)
	}
	if tr.Covered != 3 { // 1つのまとまりに入った要るステップの最大は、ReplicaSet controller の sync の Pod の POST 3つ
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
