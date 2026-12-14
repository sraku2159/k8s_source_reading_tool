package builtin_test

import (
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const (
	apiserver = domain.ComponentName("kube-apiserver")
	etcd      = domain.ComponentName("etcd")
	kcm       = domain.ComponentName("kube-controller-manager")
	scheduler = domain.ComponentName("kube-scheduler")
)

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
		"kcm-replicaset-key": {
			Linked: []contract.EventPair{
				// 作成の応答の行より先に、informer の通知から Add されることがある。
				{From: ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 2, "namespace", "default", "name", "web-abc"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 2, 1, "key", "default/web-abc")},
			},
			Unlinked: []contract.EventPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 1, "namespace", "default", "name", "web-abc"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 2, 2, "key", "default/web")},
			},
			// 積み直す Add も、ほかの handler の Add も、同じキーならすべて作成に結ぶ。
			SelectEvents: []domain.Event{
				ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 1, "namespace", "default", "name", "web-abc"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 2, 2, "key", "default/web-abc"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 3, 3, "key", "default/web-abc"),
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
