package builtin_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 作ったデータの決まり（docs/experiments/README.md）: 実機で起きる揺れ（処理の入り混じり、関係のないイベント、
// やり直し）を入れる。正解は、データを作る側が各イベントに付けた「どの処理のイベントか」の印（truth）で、
// ルールの入力（取り出した値）とは別に持つ。規則の要の部分に変異を入れたら落ちることは mutate.sh で確かめる。

const (
	apiserver = domain.ComponentName("kube-apiserver")
	etcd      = domain.ComponentName("etcd")
	kcm       = domain.ComponentName("kube-controller-manager")
	scheduler = domain.ComponentName("kube-scheduler")
)

// rec は、観測した順に並んだイベントと、イベントごとの正解の印。
type rec struct {
	events []domain.Event
	truth  []string
}

// add はイベントを1つ足す。kv は取り出した値の名前と値を交互に並べる。
func (r *rec) add(truth string, c domain.ComponentName, p domain.ProbeID, gid domain.GoroutineID, kv ...string) int {
	x := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		x[kv[i]] = kv[i+1]
	}
	r.events = append(r.events, domain.Event{
		Probe: p, Component: c, Goroutine: gid, Extracted: x,
		Time: time.Unix(1_700_000_000, 0).Add(time.Duration(len(r.events)) * time.Millisecond),
	})
	r.truth = append(r.truth, truth)
	return len(r.events) - 1
}

type link struct {
	from, to int
	rule     string
}

// apply は、トレースのユースケースと同じように、ルールごとにすべての順序付きの組を Link で判定して候補を作り、
// Select で絞る。
func apply(t *testing.T, rules []port.CorrelationRule, events []domain.Event) []link {
	t.Helper()
	var out []link
	for _, r := range rules {
		var candidates []domain.EventLink
		for i := range events {
			for j := range events {
				if i == j {
					continue
				}
				if basis, ok := r.Link(events[i], events[j]); ok {
					if len(basis) == 0 {
						t.Errorf("%s linked %d -> %d without basis", r.Name(), i, j)
					}
					candidates = append(candidates, domain.EventLink{From: i, To: j, Basis: basis})
				}
			}
		}
		for _, l := range r.Select(events, candidates) {
			out = append(out, link{l.From, l.To, r.Name()})
		}
	}
	return out
}

func rules(t *testing.T) []port.CorrelationRule {
	t.Helper()
	rs, err := builtin.Rules()
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// checkLinks は、すべての関連付けが同じ処理のイベントどうしで、want の (from の観測する箇所, to の観測する箇所) の組が
// 処理ごとにちょうど1つずつあることを確かめる。
func checkLinks(t *testing.T, r *rec, links []link, want map[string][][2]domain.ProbeID) {
	t.Helper()
	got := map[string]map[[2]domain.ProbeID]int{}
	for _, l := range links {
		a, b := r.truth[l.from], r.truth[l.to]
		if a == "" || a != b {
			t.Errorf("%s linked %q (%s) -> %q (%s)", l.rule, a, r.events[l.from].Probe, b, r.events[l.to].Probe)
			continue
		}
		if got[a] == nil {
			got[a] = map[[2]domain.ProbeID]int{}
		}
		got[a][[2]domain.ProbeID{r.events[l.from].Probe, r.events[l.to].Probe}]++
	}
	for op, pairs := range want {
		for _, p := range pairs {
			if n := got[op][p]; n != 1 {
				t.Errorf("%s: %s -> %s linked %d times, want 1", op, p[0], p[1], n)
			}
		}
	}
}

func TestDefinitionsAreValid(t *testing.T) {
	names := map[string]bool{}
	for _, r := range rules(t) {
		if names[r.Name()] {
			t.Errorf("rule %q is defined twice", r.Name())
		}
		names[r.Name()] = true
	}
	for _, bad := range []builtin.Definition{
		{Kind: domain.KeyGoroutine, Edges: []builtin.Edge{{}}},
		{Name: "x", Kind: domain.KeyGoroutine},
		{Name: "x", Kind: domain.KeyGoroutine, Edges: []builtin.Edge{{From: builtin.Endpoint{Probe: "a", Fields: []string{"k"}}, To: builtin.Endpoint{Probe: "b"}}}},
		{Name: "x", Kind: domain.KeyGoroutine, Merge: &builtin.Merge{Add: []builtin.Endpoint{{Probe: "a", Fields: []string{"k"}}}}},
		{Name: "x", Kind: domain.KeyGoroutine, Edges: []builtin.Edge{{From: builtin.Endpoint{Probe: "a", Fields: []string{"k"}}, To: builtin.Endpoint{Probe: "b", Fields: []string{"k"}}, Latest: true}}},
		{Name: "x", Kind: domain.KeyGoroutine, Ordered: true, Edges: []builtin.Edge{{From: builtin.Endpoint{Probe: "a", Fields: []string{"k"}}, To: builtin.Endpoint{Probe: "b", Fields: []string{"k"}}, Latest: true, Next: true}}},
		{Name: "x", Kind: domain.KeyGoroutine, Edges: []builtin.Edge{{From: builtin.Endpoint{Probe: "a", Fields: []string{"k"}}, To: builtin.Endpoint{Probe: "b", Fields: []string{"k"}}, Via: &builtin.Via{Field: "o", Match: "u"}}}},
		{Name: "x", Kind: domain.KeyGoroutine, Edges: []builtin.Edge{{From: builtin.Endpoint{Probe: "a", Fields: []string{"k"}}, To: builtin.Endpoint{Probe: "b", Fields: []string{"k"}}, Via: &builtin.Via{Field: "o", Match: "u", Lookup: []builtin.Endpoint{{Probe: "c", Fields: []string{"k"}}}}}}},
	} {
		if _, err := builtin.New(bad); err == nil {
			t.Errorf("New(%+v) accepted an invalid definition", bad)
		}
	}
}

// ---- 0009: kube-apiserver と etcd ----

// write は、kube-apiserver から etcd への書き込み1つを、0009 の観測する箇所で記録する。ok が false なら、競合で
// 失敗した Txn（応答の revision は、その時点の etcd の revision）として記録し、保存と watch の通知を出さない。
// 観測の順は、実機と同じく、etcd の受信、保存、受信の戻り、kube-apiserver の書き込みの戻りの順。
func write(r *rec, op string, key, rev string, ok bool, txnGID, asGID domain.GoroutineID) {
	s := fmt.Sprint(ok)
	r.add(op, etcd, builtin.ProbeEtcdTxnRecv, txnGID, "key", key)
	if ok {
		r.add(op, etcd, builtin.ProbeEtcdMVCCPut, 148, "key", key, "revision", rev)
	}
	r.add(op, etcd, builtin.ProbeEtcdTxnDone, txnGID, "key", key, "revision", rev, "succeeded", s)
	r.add(op, apiserver, builtin.ProbeAPIServerEtcdWrite, asGID, "key", key, "revision", rev, "succeeded", s)
}

// notify は、etcd の watch の通知（sendLoop のイベントごとの行）と、kube-apiserver の受信を記録する。
func notify(r *rec, op string, key, rev string, index int, streamGID, recvGID domain.GoroutineID) {
	r.add(op, etcd, builtin.ProbeEtcdWatchNotify, streamGID, "key", key, "revision", rev, "watchID", "0", "index", fmt.Sprint(index))
	r.add(op, apiserver, builtin.ProbeAPIServerEtcdWatchRecv, recvGID, "key", key, "revision", rev)
}

var etcdChain = [][2]domain.ProbeID{
	{builtin.ProbeAPIServerEtcdWrite, builtin.ProbeEtcdTxnDone},
	{builtin.ProbeAPIServerEtcdWrite, builtin.ProbeEtcdMVCCPut},
	{builtin.ProbeEtcdMVCCPut, builtin.ProbeEtcdWatchNotify},
	{builtin.ProbeEtcdWatchNotify, builtin.ProbeAPIServerEtcdWatchRecv},
	{builtin.ProbeEtcdTxnRecv, builtin.ProbeEtcdTxnDone},
}

// apiserverEtcd は 0009 の揺れを入れた記録を作る: 2つの書き込みの入り混じり、関係のないリースの更新、
// 1つの応答に入った2つのイベント（別の kube-apiserver の goroutine に届く）、同じキーへの続けての書き込み、
// 競合で失敗した Txn（応答の revision が別の書き手の保存と同じ値）とそのやり直し。
func apiserverEtcd() *rec {
	const (
		dep   = "/registry/deployments/default/web"
		rs    = "/registry/replicasets/default/web-1"
		pod   = "/registry/pods/default/web-1-a"
		lease = "/registry/leases/kube-system/apiserver-x"
	)
	r := &rec{}
	// Deployment とリースの更新が入り混じる。受信の入口と保存が、受信の戻りより先に並ぶ。
	r.add("deployment", etcd, builtin.ProbeEtcdTxnRecv, 2001, "key", dep)
	r.add("lease", etcd, builtin.ProbeEtcdTxnRecv, 2002, "key", lease)
	r.add("deployment", etcd, builtin.ProbeEtcdMVCCPut, 148, "key", dep, "revision", "10")
	r.add("lease", etcd, builtin.ProbeEtcdMVCCPut, 148, "key", lease, "revision", "11")
	r.add("lease", etcd, builtin.ProbeEtcdTxnDone, 2002, "key", lease, "revision", "11", "succeeded", "true")
	r.add("deployment", etcd, builtin.ProbeEtcdTxnDone, 2001, "key", dep, "revision", "10", "succeeded", "true")
	r.add("lease", apiserver, builtin.ProbeAPIServerEtcdWrite, 501, "key", lease, "revision", "11", "succeeded", "true")
	r.add("deployment", apiserver, builtin.ProbeAPIServerEtcdWrite, 500, "key", dep, "revision", "10", "succeeded", "true")
	notify(r, "deployment", dep, "10", 0, 781, 1876)
	notify(r, "lease", lease, "11", 0, 790, 1900)
	// ReplicaSet と Pod。2つの通知は1つの応答に入り、sendLoop の行でイベントごとに止まる。
	write(r, "replicaset", rs, "12", true, 2003, 502)
	write(r, "pod", pod, "13", true, 2004, 503)
	r.add("replicaset", etcd, builtin.ProbeEtcdWatchNotify, 383, "key", rs, "revision", "12", "watchID", "0", "index", "0")
	r.add("pod", etcd, builtin.ProbeEtcdWatchNotify, 383, "key", pod, "revision", "13", "watchID", "0", "index", "1")
	r.add("replicaset", apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 1987, "key", rs, "revision", "12")
	r.add("pod", apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 872, "key", pod, "revision", "13")
	// 別の書き手が Pod を rev 14 で書いた直後に、binding の Txn が競合で失敗する（応答の revision は 14）。
	write(r, "pod-status", pod, "14", true, 2005, 504)
	notify(r, "pod-status", pod, "14", 0, 383, 872)
	// 失敗した Txn は、etcd の受信の入口と戻りのほかはどこにもつながらない。やり直しの受信は別の goroutine にする
	// （gRPC のサーバーは既定では unary の呼び出しごとに goroutine を起こす見込み。builtin.go の etcd-txn-goroutine）。
	write(r, "failed", pod, "14", false, 2006, 505)
	write(r, "binding", pod, "15", true, 2007, 505)
	notify(r, "binding", pod, "15", 0, 383, 872)
	return r
}

func TestEtcdKeyRevision(t *testing.T) {
	r := apiserverEtcd()
	want := map[string][][2]domain.ProbeID{}
	for _, op := range []string{"deployment", "lease", "replicaset", "pod", "pod-status", "binding"} {
		want[op] = etcdChain
	}
	want["failed"] = [][2]domain.ProbeID{{builtin.ProbeEtcdTxnRecv, builtin.ProbeEtcdTxnDone}}
	checkLinks(t, r, apply(t, rules(t), r.events), want)
}

// 同じキーを2つの kube-apiserver の watcher が見ると、キーと revision では相手が決まらない（0009 の限界）。
// ルールは両方に結ぶ。どちらか1つを選ぶには、gRPC のストリームの対応を別に観測する必要がある。
func TestEtcdKeyRevisionLimitTwoWatchers(t *testing.T) {
	r := &rec{}
	r.add("a", etcd, builtin.ProbeEtcdWatchNotify, 383, "key", "/registry/pods/default/p", "revision", "20")
	r.add("a", apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 872, "key", "/registry/pods/default/p", "revision", "20")
	r.add("a", apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 990, "key", "/registry/pods/default/p", "revision", "20")
	if n := len(apply(t, rules(t), r.events)); n != 2 {
		t.Errorf("got %d links, want 2 (the known limit)", n)
	}
}

// ---- 0002: kube-controller-manager の workqueue ----

func TestWorkqueue(t *testing.T) {
	r := &rec{}
	const web, db = "default/web", "default/db"
	// 処理されていない web の追加が2回、db の追加が1回あり、そのあとで web を1回取り出す（受入条件の行）。
	a1 := r.add("web-1", kcm, builtin.ProbeKCMWorkqueueAdd, 120, "key", web)
	r.add("db-1", kcm, builtin.ProbeKCMWorkqueueAdd, 121, "key", db)
	a2 := r.add("web-1", kcm, builtin.ProbeKCMWorkqueueAdd, 122, "key", web)
	r.add("web-1", kcm, builtin.ProbeKCMDeploymentSync, 300, "key", web)
	// sync の最中の追加は、次の取り出しの処理になる。関係のないコンポーネントの同じキー、同じ goroutine の ID は結ばない。
	r.add("web-2", kcm, builtin.ProbeKCMWorkqueueAdd, 120, "key", web)
	r.add("", scheduler, builtin.ProbeKCMDeploymentSync, 300, "key", web)
	r.add("db-1", kcm, builtin.ProbeKCMDeploymentSync, 301, "key", db)
	r.add("web-2", kcm, builtin.ProbeKCMDeploymentSync, 300, "key", web)

	var wq port.CorrelationRule
	for _, x := range rules(t) {
		if x.Name() == "workqueue-key" {
			wq = x
		}
	}
	groups := wq.Merges(r.events)
	if len(groups) != 1 || !slices.Equal(groups[0].Indices, []int{a1, a2}) || groups[0].Key != (domain.CorrelationKey{Kind: domain.KeyWorkqueueKey, Value: "kube-controller-manager/" + web}) {
		t.Errorf("Merges = %+v, want one group of %d and %d", groups, a1, a2)
	}
	// 結び先を前後だけで選ぶと、web-1 の追加は web-2 の sync にも結ばれうる。ペアの判定では「次の sync」を決められない
	// ので、追加から後のすべての同じキーの sync を候補として返す。どれに結ぶかはまとまり（Merges）と合わせて使う側が決める。
	for _, l := range apply(t, []port.CorrelationRule{wq}, r.events) {
		f, to := r.events[l.from], r.events[l.to]
		if f.Component != to.Component || to.Time.Before(f.Time) || f.Extracted["key"] != to.Extracted["key"] {
			t.Errorf("workqueue linked %d -> %d", l.from, l.to)
		}
	}
}

// ---- 0003: kube-scheduler ----

func TestScheduler(t *testing.T) {
	r := &rec{}
	const one = 50 // ScheduleOne の goroutine。すべての Pod で同じ
	pod := func(op, uid, rv string) {
		r.add(op, apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 872, "key", "/registry/pods/default/"+op, "revision", rv)
		r.add(op, scheduler, builtin.ProbeSchedulerQueueAdd, 40, "uid", uid, "resourceVersion", rv, "parentGoroutine", "1")
	}
	// 2つの Pod が並行に処理される。a は1回目のスケジューリングに失敗し、2回目で binding まで進む。
	pod("a", "uid-a", "13")
	pod("b", "uid-b", "14")
	r.add("a", scheduler, builtin.ProbeSchedulerOne, one, "uid", "uid-a", "attempts", "1")
	r.add("a", scheduler, builtin.ProbeSchedulingCycle, one, "uid", "uid-a")
	r.add("a", scheduler, builtin.ProbeSchedulingFailure, one, "uid", "uid-a", "attempts", "1", "code", "Unschedulable")
	r.add("b", scheduler, builtin.ProbeSchedulerOne, one, "uid", "uid-b", "attempts", "1")
	r.add("b", scheduler, builtin.ProbeSchedulingCycle, one, "uid", "uid-b")
	r.add("b", scheduler, builtin.ProbeSchedulerAssume, one, "uid", "uid-b", "node", "n1")
	r.add("b", scheduler, builtin.ProbeRunBindingCycle, 900, "uid", "uid-b", "parentGoroutine", fmt.Sprint(one))
	r.add("b", scheduler, builtin.ProbeBindingCycle, 900, "uid", "uid-b", "parentGoroutine", fmt.Sprint(one))
	r.add("a-2", scheduler, builtin.ProbeSchedulerOne, one, "uid", "uid-a", "attempts", "2")
	r.add("b", scheduler, builtin.ProbeSchedulerBind, 900, "uid", "uid-b", "node", "n1")
	r.add("a-2", scheduler, builtin.ProbeSchedulingCycle, one, "uid", "uid-a")
	r.add("a-2", scheduler, builtin.ProbeSchedulerAssume, one, "uid", "uid-a", "node", "n2")
	r.add("a-2", scheduler, builtin.ProbeRunBindingCycle, 901, "uid", "uid-a", "parentGoroutine", fmt.Sprint(one))
	r.add("b", scheduler, builtin.ProbeSchedulerBinderBind, 900, "uid", "uid-b", "node", "n1")
	r.add("a-2", scheduler, builtin.ProbeBindingCycle, 901, "uid", "uid-a")
	r.add("a-2", scheduler, builtin.ProbeSchedulerBind, 901, "uid", "uid-a", "node", "n2")
	r.add("a-2", scheduler, builtin.ProbeSchedulerBinderBind, 901, "uid", "uid-a", "node", "n2")
	// 同じ goroutine の ID を持つ、関係のないコンポーネントのイベント。
	r.add("", kcm, builtin.ProbeBindingCycle, 900, "uid", "uid-x")

	// 同じ Pod の試行どうし（a と a-2）は UID で結ばれるので、正解の印を Pod ごとにまとめて確かめる。
	for i, op := range r.truth {
		if op == "a-2" {
			r.truth[i] = "a"
		}
	}
	links := apply(t, rules(t), r.events)
	checkLinks(t, r, links, map[string][][2]domain.ProbeID{
		"b": {
			{builtin.ProbeAPIServerEtcdWatchRecv, builtin.ProbeSchedulerQueueAdd},
			{builtin.ProbeSchedulerQueueAdd, builtin.ProbeSchedulerOne},
			{builtin.ProbeSchedulerOne, builtin.ProbeSchedulingCycle},
			{builtin.ProbeSchedulingCycle, builtin.ProbeSchedulerAssume},
			{builtin.ProbeSchedulerOne, builtin.ProbeRunBindingCycle},
			{builtin.ProbeRunBindingCycle, builtin.ProbeBindingCycle},
			{builtin.ProbeBindingCycle, builtin.ProbeSchedulerBind},
			{builtin.ProbeSchedulerBind, builtin.ProbeSchedulerBinderBind},
		},
	})
	// a の2回目の binding cycle は、2回目の ScheduleOne だけに結ばれる（1回目の後の時刻にあっても、UID と goroutine の
	// 組は同じなので、前後で2つとも候補になる。1回目の ScheduleOne は binding cycle より前に失敗で終わっている）。
	var fromOne []int
	for _, l := range links {
		if r.events[l.to].Probe == builtin.ProbeRunBindingCycle && r.events[l.to].Extracted["uid"] == "uid-a" && l.rule == "scheduler-goroutine" {
			fromOne = append(fromOne, l.from)
		}
	}
	if len(fromOne) == 0 {
		t.Error("the binding cycle of pod a is not linked to its ScheduleOne")
	}
}

// ---- 契約テスト ----

func TestContract(t *testing.T) {
	byName := map[string]port.CorrelationRule{}
	for _, r := range rules(t) {
		byName[r.Name()] = r
	}
	ev := func(c domain.ComponentName, p domain.ProbeID, gid domain.GoroutineID, sec int, kv ...string) domain.Event {
		x := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			x[kv[i]] = kv[i+1]
		}
		return domain.Event{Probe: p, Component: c, Goroutine: gid, Extracted: x, Time: time.Unix(int64(sec), 0)}
	}
	lost := domain.Event{Component: etcd, Lost: 3}
	fixtures := map[string]contract.CorrelationRuleFixture{
		"etcd-key-revision": {
			Linked: []contract.EventPair{
				{From: ev(apiserver, builtin.ProbeAPIServerEtcdWrite, 1, 2, "key", "/k", "revision", "5", "succeeded", "true"), To: ev(etcd, builtin.ProbeEtcdMVCCPut, 2, 1, "key", "/k", "revision", "5")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(apiserver, builtin.ProbeAPIServerEtcdWrite, 1, 2, "key", "/k", "revision", "5", "succeeded", "false"), To: ev(etcd, builtin.ProbeEtcdTxnDone, 2, 1, "key", "/k", "revision", "5", "succeeded", "false")},
				{From: ev(etcd, builtin.ProbeEtcdMVCCPut, 2, 1, "key", "/k", "revision", "5"), To: ev(apiserver, builtin.ProbeAPIServerEtcdWrite, 1, 2, "key", "/k", "revision", "5", "succeeded", "true")},
				{From: ev(etcd, builtin.ProbeEtcdMVCCPut, 2, 1, "key", "/k", "revision", "5"), To: ev(etcd, builtin.ProbeEtcdWatchNotify, 3, 2, "key", "/k", "revision", "6")},
				{From: lost, To: lost},
			},
			// 1つの保存を2つの watch が通知する。前後を表さないルールなので、すべて残す。
			SelectEvents: []domain.Event{
				ev(etcd, builtin.ProbeEtcdMVCCPut, 2, 1, "key", "/k", "revision", "5"),
				ev(etcd, builtin.ProbeEtcdWatchNotify, 3, 2, "key", "/k", "revision", "5"),
				ev(etcd, builtin.ProbeEtcdWatchNotify, 4, 3, "key", "/k", "revision", "5"),
			},
			WantSelected: [][2]int{{0, 1}, {0, 2}},
		},
		"etcd-txn-goroutine": {
			Linked: []contract.EventPair{
				{From: ev(etcd, builtin.ProbeEtcdTxnRecv, 7, 1, "key", "/k"), To: ev(etcd, builtin.ProbeEtcdTxnDone, 7, 2, "key", "/k", "revision", "5", "succeeded", "true")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(etcd, builtin.ProbeEtcdTxnRecv, 7, 1, "key", "/k"), To: ev(etcd, builtin.ProbeEtcdTxnDone, 8, 2, "key", "/k", "revision", "5", "succeeded", "true")},
				{From: ev(etcd, builtin.ProbeEtcdTxnRecv, 7, 3, "key", "/k"), To: ev(etcd, builtin.ProbeEtcdTxnDone, 7, 2, "key", "/k", "revision", "5", "succeeded", "true")},
			},
			// 同じ goroutine が同じキーの Txn を続けて受ける。入口は、後の最も近い戻りの行だけに結ぶ。
			SelectEvents: []domain.Event{
				ev(etcd, builtin.ProbeEtcdTxnRecv, 7, 1, "key", "/k"),
				ev(etcd, builtin.ProbeEtcdTxnDone, 7, 2, "key", "/k", "revision", "5", "succeeded", "true"),
				ev(etcd, builtin.ProbeEtcdTxnRecv, 7, 3, "key", "/k"),
				ev(etcd, builtin.ProbeEtcdTxnDone, 7, 4, "key", "/k", "revision", "6", "succeeded", "true"),
			},
			WantSelected: [][2]int{{0, 1}, {2, 3}},
		},
		"workqueue-key": {
			Linked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMReplicaSetSync, 2, 2, "key", "default/web")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 2, "key", "default/db")},
				{From: ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 2, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 3, "key", "default/web")},
			},
			MergeEvents: []domain.Event{
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 2, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 3, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 4, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 5, "key", "default/web"),
			},
			WantMerges: [][]int{{0, 1}},
			SelectEvents: []domain.Event{
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 2, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 3, "key", "default/web"),
			},
			WantSelected: [][2]int{{0, 1}},
		},
		"workqueue-branch": {
			Linked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMWorkqueueInsert, 1, 2, "key", "default/web")},
				{From: ev(kcm, builtin.ProbeKCMWorkqueueRequeue, 2, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMReplicaSetSync, 3, 2, "key", "default/web")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMWorkqueueInsert, 1, 2, "key", "default/db")},
				{From: ev(kcm, builtin.ProbeKCMWorkqueuePush, 1, 2, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMDeploymentSync, 3, 1, "key", "default/web")},
				{From: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMDeploymentSync, 3, 2, "key", "default/web")},
			},
			// まとめて Touch した追加は積み直しに結ばず、処理中で Touch しなかった追加は積み直しに結ぶ。分岐の行は同じ
			// goroutine の次の行だけに結ぶ。
			SelectEvents: []domain.Event{
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueMerged, 1, 2, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueTouch, 1, 3, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 2, 4, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueMerged, 2, 5, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueRequeue, 3, 6, "key", "default/web"),
			},
			WantSelected: [][2]int{{0, 1}, {1, 2}, {3, 4}, {4, 5}},
		},
		"kcm-handler-key": {
			Linked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMDeploymentAddEvent, 1, 1, "namespace", "default", "name", "web"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 2, "key", "default/web")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMDeploymentAddEvent, 1, 1, "namespace", "default", "name", "web"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 2, "key", "default/db")},
				{From: ev(kcm, builtin.ProbeKCMDeploymentAddEvent, 1, 1, "namespace", "default", "name", "web"), To: ev(scheduler, builtin.ProbeKCMWorkqueueAdd, 1, 2, "key", "default/web")},
			},
			// 同じキーの Add でも、同じ goroutine の次のイベントでなければ結ばない。
			// 別のコンポーネントの同じ goroutine の ID のイベントは、次のイベントに数えない。
			SelectEvents: []domain.Event{
				ev(kcm, builtin.ProbeKCMDeploymentAddEvent, 1, 1, "namespace", "default", "name", "web"),
				ev(scheduler, builtin.ProbeSchedulerOne, 1, 2, "uid", "u"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 2, 3, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 4, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 5, "key", "default/web"),
			},
			WantSelected: [][2]int{{0, 3}},
		},
		"kcm-handler-goroutine": {
			Linked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 1, 1, "ownerUID", "d1"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 2, "key", "default/web")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 1, 1, "ownerUID", "d1"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 2, 2, "key", "default/web")},
			},
			// 持ち主のキーは、記録の中の持ち主のイベントから引く。持ち主のキーと違う Add には結ばない。
			SelectEvents: []domain.Event{
				ev(kcm, builtin.ProbeKCMDeploymentSyncGot, 5, 1, "uid", "d1", "namespace", "default", "name", "web"),
				ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 1, 2, "ownerUID", "d1"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 3, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 1, 4, "ownerUID", "d1"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 5, "key", "default/db"),
				// 持ち主のイベントは同じコンポーネントのものだけを使う。
				ev(scheduler, builtin.ProbeKCMDeploymentSyncGot, 5, 6, "uid", "d2", "namespace", "default", "name", "db"),
				ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 1, 7, "ownerUID", "d2"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 8, "key", "default/db"),
			},
			WantSelected: [][2]int{{1, 2}},
		},
		"kcm-sync-object": {
			Linked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetSync, 1, 1, "key", "default/web-abc"), To: ev(kcm, builtin.ProbeKCMReplicaSetSyncGot, 1, 2, "namespace", "default", "name", "web-abc")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetSync, 1, 1, "key", "default/web-abc"), To: ev(kcm, builtin.ProbeKCMDeploymentSyncGot, 1, 2, "namespace", "default", "name", "web-abc")},
			},
			// キャッシュになかった sync（行を通らない）は、同じ goroutine の後の sync の行に結ばない。
			SelectEvents: []domain.Event{
				ev(kcm, builtin.ProbeKCMDeploymentSync, 1, 1, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSync, 1, 2, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSyncGot, 1, 3, "namespace", "default", "name", "web"),
			},
			WantSelected: [][2]int{{1, 2}},
		},
		"kcm-owner-uid": {
			Linked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetSyncGot, 1, 1, "uid", "r1"), To: ev(kcm, builtin.ProbeKCMWroteAt, 2, 2, "ownerUID", "r1", "resource", "pods")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetSyncGot, 1, 1, "uid", "r1"), To: ev(kcm, builtin.ProbeKCMWroteAt, 2, 2, "ownerUID", "r1", "resource", "replicasets")},
				{From: ev(kcm, builtin.ProbeKCMDeploymentSyncGot, 1, 2, "uid", "d1"), To: ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 1, "ownerUID", "d1")},
			},
			// 作成は、その前で最も近い同じオブジェクトの sync に結ぶ。1回の sync の作成がいくつあってもすべて結ぶ。
			SelectEvents: []domain.Event{
				ev(kcm, builtin.ProbeKCMReplicaSetSyncGot, 1, 1, "uid", "r1"),
				ev(kcm, builtin.ProbeKCMCreatePods, 2, 2, "ownerUID", "r1"),
				ev(kcm, builtin.ProbeKCMCreatePods, 3, 3, "ownerUID", "r1"),
				ev(kcm, builtin.ProbeKCMReplicaSetSyncGot, 1, 4, "uid", "r1"),
				ev(kcm, builtin.ProbeKCMCreatePods, 2, 5, "ownerUID", "r1"),
			},
			WantSelected: [][2]int{{0, 1}, {0, 2}, {3, 4}},
		},
		"kcm-created-object": {
			Linked: []contract.EventPair{
				// 作成の応答の行より先に、handler が通知を受け取ることがある。
				{From: ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 2, "uid", "r1", "resourceVersion", "101"), To: ev(kcm, builtin.ProbeKCMReplicaSetAddEvent, 2, 1, "uid", "r1", "resourceVersion", "101")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 1, "uid", "r1", "resourceVersion", "101"), To: ev(kcm, builtin.ProbeKCMReplicaSetAddEvent, 2, 2, "uid", "r1", "resourceVersion", "102")},
			},
			SelectEvents: []domain.Event{
				ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 1, "uid", "r1", "resourceVersion", "101"),
				ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 2, 2, "uid", "r1", "resourceVersion", "101"),
				ev(kcm, builtin.ProbeKCMReplicaSetAddEvent, 3, 3, "uid", "r1", "resourceVersion", "101"),
			},
			WantSelected: [][2]int{{0, 1}, {0, 2}},
		},
		"kcm-pod-written": {
			Linked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMWroteAt, 1, 1, "ownerUID", "r1", "resource", "pods", "resourceVersion", "103"), To: ev(kcm, builtin.ProbeKCMReplicaSetPodAddEvent, 2, 2, "ownerUID", "r1", "resourceVersion", "103")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMWroteAt, 1, 1, "ownerUID", "r1", "resource", "pods", "resourceVersion", "103"), To: ev(kcm, builtin.ProbeKCMReplicaSetPodAddEvent, 2, 2, "ownerUID", "r2", "resourceVersion", "103")},
				{From: ev(kcm, builtin.ProbeKCMWroteAt, 1, 1, "ownerUID", "r1", "resource", "replicasets", "resourceVersion", "103"), To: ev(kcm, builtin.ProbeKCMReplicaSetPodAddEvent, 2, 2, "ownerUID", "r1", "resourceVersion", "103")},
			},
			SelectEvents: []domain.Event{
				ev(kcm, builtin.ProbeKCMWroteAt, 1, 1, "ownerUID", "r1", "resource", "pods", "resourceVersion", "103"),
				ev(kcm, builtin.ProbeKCMReplicaSetPodAddEvent, 2, 2, "ownerUID", "r1", "resourceVersion", "103"),
			},
			WantSelected: [][2]int{{0, 1}},
		},
		"scheduler-pod-uid": {
			Linked: []contract.EventPair{
				{From: ev(scheduler, builtin.ProbeSchedulingCycle, 1, 1, "uid", "u"), To: ev(scheduler, builtin.ProbeSchedulingFailure, 1, 2, "uid", "u")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(scheduler, builtin.ProbeSchedulingCycle, 1, 1, "uid", "u"), To: ev(scheduler, builtin.ProbeSchedulerAssume, 1, 2, "uid", "v")},
				{From: ev(scheduler, builtin.ProbeSchedulingCycle, 1, 1, "uid", "u"), To: ev(kcm, builtin.ProbeSchedulerAssume, 1, 2, "uid", "u")},
			},
			SelectEvents: []domain.Event{
				ev(scheduler, builtin.ProbeSchedulerQueueAdd, 1, 1, "uid", "u"),
				ev(scheduler, builtin.ProbeSchedulerOne, 1, 2, "uid", "u"),
				ev(scheduler, builtin.ProbeSchedulerOne, 1, 3, "uid", "u"),
			},
			WantSelected: [][2]int{{0, 1}},
		},
		"scheduler-goroutine": {
			Linked: []contract.EventPair{
				{From: ev(scheduler, builtin.ProbeSchedulerOne, 50, 1, "uid", "u"), To: ev(scheduler, builtin.ProbeRunBindingCycle, 900, 2, "uid", "u", "parentGoroutine", "50")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(scheduler, builtin.ProbeSchedulerOne, 50, 1, "uid", "v"), To: ev(scheduler, builtin.ProbeRunBindingCycle, 900, 2, "uid", "u", "parentGoroutine", "50")},
				{From: ev(scheduler, builtin.ProbeRunBindingCycle, 900, 1, "uid", "u"), To: ev(scheduler, builtin.ProbeBindingCycle, 901, 2, "uid", "u")},
			},
			SelectEvents: []domain.Event{
				ev(scheduler, builtin.ProbeRunBindingCycle, 900, 1, "uid", "u"),
				ev(scheduler, builtin.ProbeBindingCycle, 900, 2, "uid", "u"),
				ev(scheduler, builtin.ProbeBindingCycle, 900, 3, "uid", "u"),
			},
			WantSelected: [][2]int{{0, 1}},
		},
		"resource-version": {
			Linked: []contract.EventPair{
				{From: ev(apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 1, 1, "key", "/registry/pods/default/p", "revision", "13"), To: ev(scheduler, builtin.ProbeSchedulerQueueAdd, 2, 2, "uid", "u", "resourceVersion", "13")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 1, 1, "key", "/registry/pods/default/p", "revision", "13"), To: ev(scheduler, builtin.ProbeSchedulerQueueAdd, 2, 2, "uid", "u", "resourceVersion", "14")},
			},
			SelectEvents: []domain.Event{
				ev(apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 1, 1, "key", "/registry/pods/default/p", "revision", "13"),
				ev(scheduler, builtin.ProbeSchedulerQueueAdd, 2, 2, "uid", "u", "resourceVersion", "13"),
				ev(scheduler, builtin.ProbeSchedulerQueueAdd, 3, 3, "uid", "u", "resourceVersion", "13"),
			},
			WantSelected: [][2]int{{0, 1}, {0, 2}},
		},
	}
	for name, r := range byName {
		f, ok := fixtures[name]
		if !ok {
			t.Errorf("rule %q has no contract fixture", name)
			continue
		}
		t.Run(name, func(t *testing.T) {
			contract.RunCorrelationRule(t, func(*testing.T) contract.CorrelationRuleFixture {
				f.Rule = r
				return f
			})
		})
	}
	for _, r := range byName {
		if k := r.Keys(lost); len(k) != 0 {
			t.Errorf("%s returned keys %v for a lost event", r.Name(), k)
		}
	}
}
