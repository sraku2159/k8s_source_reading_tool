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

const (
	apiserver = domain.ComponentName("kube-apiserver")
	etcd      = domain.ComponentName("etcd")
	kcm       = domain.ComponentName("kube-controller-manager")
	scheduler = domain.ComponentName("kube-scheduler")
	kubeProxy = domain.ComponentName("kube-proxy")
)

type link struct {
	from, to int
	rule     string
}

// apply は、トレースのユースケースと同じように、ルールごとにすべての順序付きの組を Link で判定して候補を作り、
// Select で絞る。
func apply(t *testing.T, rules []port.CorrelationRule, events []domain.Event) []link {
	t.Helper()
	obs := observe(events)
	var out []link
	for _, r := range rules {
		var candidates []domain.ObservationLink
		for i := range events {
			for j := range events {
				if i == j {
					continue
				}
				if basis, ok := r.Link(obs[i], obs[j]); ok {
					if len(basis) == 0 {
						t.Errorf("%s linked %d -> %d without basis", r.Name(), i, j)
					}
					candidates = append(candidates, domain.ObservationLink{From: i, To: j, Basis: basis})
				}
			}
		}
		for _, l := range r.Select(obs, candidates) {
			out = append(out, link{l.From, l.To, r.Name()})
		}
	}
	return out
}

// observe は、イベントを同じ順の観測にする。
func observe(events []domain.Event) []domain.Observation {
	out := make([]domain.Observation, len(events))
	for i, e := range events {
		out[i] = domain.ObservedEvent(e)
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

// 更新を検証の前に断ってやり直したとき、断った回の admission は、やり直した回の検証につながらない。
func TestRequestRetriedBeforeValidation(t *testing.T) {
	ev := func(p domain.ProbeID, sec int) domain.Event {
		return domain.Event{Probe: p, Component: apiserver, Goroutine: 8, Time: time.Unix(int64(sec), 0)}
	}
	got := apply(t, rules(t), []domain.Event{
		ev(builtin.ProbeAPIServerAdmit, 1),
		ev(builtin.ProbeAPIServerAdmit, 2),
		ev(builtin.ProbeAPIServerValidateUpdate, 3),
		ev(builtin.ProbeAPIServerAdmissionValidate, 4),
	})
	want := []link{{1, 2, "apiserver-request"}, {2, 3, "apiserver-request"}}
	if !slices.Equal(got, want) {
		t.Errorf("links = %v, want %v", got, want)
	}
}

func TestContract(t *testing.T) {
	byName := map[string]port.CorrelationRule{}
	for _, r := range rules(t) {
		byName[r.Name()] = r
	}
	ev := func(c domain.ComponentName, p domain.ProbeID, gid domain.GoroutineID, sec int, kv ...string) domain.Observation {
		x := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			x[kv[i]] = kv[i+1]
		}
		return domain.ObservedEvent(domain.Event{Probe: p, Component: c, Goroutine: gid, Extracted: x, Time: time.Unix(int64(sec), 0)})
	}
	// 組み込みのルールはイベントの変種だけを見るので、アクセスには何も返さない。
	access := domain.ObservedAccess(domain.Access{Component: etcd, Time: time.Unix(1, 0)})
	// kube-proxy の書き込み（ClusterIP は 16バイトの形）と、Service へのアクセス。
	write := func(p domain.ProbeID, sec int, ip ...string) domain.Observation {
		kv := []string{"clusterIPLen", "16", "clusterIP10", "255", "clusterIP11", "255", "port", "80", "protocol", "TCP"}
		for i, b := range ip {
			kv = append(kv, fmt.Sprintf("clusterIP%d", 12+i), b)
		}
		return ev(kubeProxy, p, 1, sec, kv...)
	}
	serviceAccess := func(sec int, dst string) domain.Observation {
		return domain.ObservedAccess(domain.Access{Component: kubeProxy, Time: time.Unix(int64(sec), 0), Flow: domain.FlowFacts{
			Protocol: domain.FlowTCP, Hook: domain.FlowLocalOut,
			Original: domain.FlowTuple{SrcIP: "10.244.0.5", SrcPort: 40000, DstIP: dst, DstPort: 80},
			Reply:    domain.FlowTuple{SrcIP: "10.244.0.9", SrcPort: 8080, DstIP: "10.244.0.5", DstPort: 40000},
		}})
	}
	podStatus := func(sec int, name, ip string) domain.Observation {
		return ev(apiserver, builtin.ProbeAPIServerPodStatus, 1, sec, "podIP", ip, "namespace", "default", "name", name)
	}
	fixtures := map[string]contract.CorrelationRuleFixture{
		"pod-endpoint": {
			Linked: []contract.ObservationPair{
				{From: podStatus(1, "web-a", "10.244.0.9"), To: serviceAccess(2, "10.96.0.100")},
			},
			Unlinked: []contract.ObservationPair{
				{From: podStatus(1, "web-a", "10.244.0.8"), To: serviceAccess(2, "10.96.0.100")},
				{From: podStatus(3, "web-a", "10.244.0.9"), To: serviceAccess(2, "10.96.0.100")},
				{From: serviceAccess(1, "10.96.0.100"), To: podStatus(2, "web-a", "10.244.0.9")},
			},
			// 同じ IP の2つの Pod の更新のあとのアクセスは、後の Pod の更新に結ぶ。
			SelectObservations: []domain.Observation{
				podStatus(1, "web-a", "10.244.0.9"),
				podStatus(2, "web-b", "10.244.0.9"),
				serviceAccess(3, "10.96.0.100"),
			},
			WantSelected: [][2]int{{1, 2}},
		},
		"service-access": {
			Linked: []contract.ObservationPair{
				{From: write(builtin.ProbeKubeProxyIPTablesEndpointRules, 1, "10", "96", "0", "100"), To: serviceAccess(2, "10.96.0.100")},
				{From: write(builtin.ProbeKubeProxyNFTablesEndpointDNATs, 1, "10", "96", "0", "100"), To: serviceAccess(2, "10.96.0.100")},
			},
			Unlinked: []contract.ObservationPair{
				{From: write(builtin.ProbeKubeProxyIPTablesEndpointRules, 1, "10", "96", "0", "101"), To: serviceAccess(2, "10.96.0.100")},
				{From: write(builtin.ProbeKubeProxyIPTablesEndpointRules, 3, "10", "96", "0", "100"), To: serviceAccess(2, "10.96.0.100")},
				{From: serviceAccess(1, "10.96.0.100"), To: write(builtin.ProbeKubeProxyIPTablesEndpointRules, 2, "10", "96", "0", "100")},
			},
			// 2回の書き込みのあとの2つのアクセスは、どちらも後の書き込みに結ぶ。
			SelectObservations: []domain.Observation{
				write(builtin.ProbeKubeProxyIPTablesEndpointRules, 1, "10", "96", "0", "100"),
				write(builtin.ProbeKubeProxyIPTablesEndpointRules, 2, "10", "96", "0", "100"),
				serviceAccess(3, "10.96.0.100"),
				serviceAccess(4, "10.96.0.100"),
			},
			WantSelected: [][2]int{{1, 2}, {1, 3}},
		},
		"etcd-key-revision": {
			Linked: []contract.ObservationPair{
				{From: ev(apiserver, builtin.ProbeAPIServerEtcdWrite, 1, 2, "key", "/k", "revision", "5", "succeeded", "true"), To: ev(etcd, builtin.ProbeEtcdMVCCPut, 2, 1, "key", "/k", "revision", "5")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(apiserver, builtin.ProbeAPIServerEtcdWrite, 1, 2, "key", "/k", "revision", "5", "succeeded", "false"), To: ev(etcd, builtin.ProbeEtcdTxnDone, 2, 1, "key", "/k", "revision", "5", "succeeded", "false")},
				{From: ev(etcd, builtin.ProbeEtcdMVCCPut, 2, 1, "key", "/k", "revision", "5"), To: ev(apiserver, builtin.ProbeAPIServerEtcdWrite, 1, 2, "key", "/k", "revision", "5", "succeeded", "true")},
				{From: ev(etcd, builtin.ProbeEtcdMVCCPut, 2, 1, "key", "/k", "revision", "5"), To: ev(etcd, builtin.ProbeEtcdWatchNotify, 3, 2, "key", "/k", "revision", "6")},
			},
			// 1つの保存を2つの watch が通知する。前後を表さないルールなので、すべて残す。
			SelectObservations: []domain.Observation{
				ev(etcd, builtin.ProbeEtcdMVCCPut, 2, 1, "key", "/k", "revision", "5"),
				ev(etcd, builtin.ProbeEtcdWatchNotify, 3, 2, "key", "/k", "revision", "5"),
				ev(etcd, builtin.ProbeEtcdWatchNotify, 4, 3, "key", "/k", "revision", "5"),
			},
			WantSelected: [][2]int{{0, 1}, {0, 2}},
		},
		"etcd-txn-goroutine": {
			Linked: []contract.ObservationPair{
				{From: ev(etcd, builtin.ProbeEtcdTxnRecv, 7, 1, "key", "/k"), To: ev(etcd, builtin.ProbeEtcdTxnDone, 7, 2, "key", "/k", "revision", "5", "succeeded", "true")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(etcd, builtin.ProbeEtcdTxnRecv, 7, 1, "key", "/k"), To: ev(etcd, builtin.ProbeEtcdTxnDone, 8, 2, "key", "/k", "revision", "5", "succeeded", "true")},
				{From: ev(etcd, builtin.ProbeEtcdTxnRecv, 7, 3, "key", "/k"), To: ev(etcd, builtin.ProbeEtcdTxnDone, 7, 2, "key", "/k", "revision", "5", "succeeded", "true")},
			},
			// 同じ goroutine が同じキーの Txn を続けて受ける。入口は、後の最も近い戻りの行だけに結ぶ。
			SelectObservations: []domain.Observation{
				ev(etcd, builtin.ProbeEtcdTxnRecv, 7, 1, "key", "/k"),
				ev(etcd, builtin.ProbeEtcdTxnDone, 7, 2, "key", "/k", "revision", "5", "succeeded", "true"),
				ev(etcd, builtin.ProbeEtcdTxnRecv, 7, 3, "key", "/k"),
				ev(etcd, builtin.ProbeEtcdTxnDone, 7, 4, "key", "/k", "revision", "6", "succeeded", "true"),
			},
			WantSelected: [][2]int{{0, 1}, {2, 3}},
		},
		"workqueue-key": {
			Linked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMReplicaSetSync, 2, 2, "key", "default/web")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 2, "key", "default/db")},
				{From: ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 2, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 3, "key", "default/web")},
			},
			MergeObservations: []domain.Observation{
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 2, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 3, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 4, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 5, "key", "default/web"),
			},
			WantMerges: [][]int{{0, 1}},
			SelectObservations: []domain.Observation{
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 2, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSync, 2, 3, "key", "default/web"),
			},
			WantSelected: [][2]int{{0, 1}},
		},
		"workqueue-branch": {
			Linked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMWorkqueueInsert, 1, 2, "key", "default/web")},
				{From: ev(kcm, builtin.ProbeKCMWorkqueueRequeue, 2, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMReplicaSetSync, 3, 2, "key", "default/web")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMWorkqueueInsert, 1, 2, "key", "default/db")},
				{From: ev(kcm, builtin.ProbeKCMWorkqueuePush, 1, 2, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMDeploymentSync, 3, 1, "key", "default/web")},
				{From: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 1, "key", "default/web"), To: ev(kcm, builtin.ProbeKCMDeploymentSync, 3, 2, "key", "default/web")},
			},
			// まとめて Touch した追加は積み直しに結ばず、処理中で Touch しなかった追加は積み直しに結ぶ。分岐の行は同じ
			// goroutine の次の行だけに結ぶ。
			SelectObservations: []domain.Observation{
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
			Linked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMDeploymentAddEvent, 1, 1, "namespace", "default", "name", "web"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 2, "key", "default/web")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMDeploymentAddEvent, 1, 1, "namespace", "default", "name", "web"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 2, "key", "default/db")},
				{From: ev(kcm, builtin.ProbeKCMDeploymentAddEvent, 1, 1, "namespace", "default", "name", "web"), To: ev(scheduler, builtin.ProbeKCMWorkqueueAdd, 1, 2, "key", "default/web")},
			},
			// 同じキーの Add でも、同じ goroutine の次のイベントでなければ結ばない。
			// 別のコンポーネントの同じ goroutine の ID のイベントは、次のイベントに数えない。
			SelectObservations: []domain.Observation{
				ev(kcm, builtin.ProbeKCMDeploymentAddEvent, 1, 1, "namespace", "default", "name", "web"),
				ev(scheduler, builtin.ProbeSchedulerOne, 1, 2, "uid", "u"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 2, 3, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 4, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 5, "key", "default/web"),
			},
			WantSelected: [][2]int{{0, 3}},
		},
		"kcm-handler-goroutine": {
			Linked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 1, 1, "ownerUID", "d1"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 2, "key", "default/web")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 1, 1, "ownerUID", "d1"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 2, 2, "key", "default/web")},
			},
			// 所有者のキーは、記録の中の所有者のイベントから引く。所有者のキーと違う Add には結ばない。
			SelectObservations: []domain.Observation{
				ev(kcm, builtin.ProbeKCMDeploymentSyncGot, 5, 1, "uid", "d1", "namespace", "default", "name", "web"),
				ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 1, 2, "ownerUID", "d1"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 3, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 1, 4, "ownerUID", "d1"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 5, "key", "default/db"),
				// 所有者のイベントは同じコンポーネントのものだけを使う。
				ev(scheduler, builtin.ProbeKCMDeploymentSyncGot, 5, 6, "uid", "d2", "namespace", "default", "name", "db"),
				ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 1, 7, "ownerUID", "d2"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 1, 8, "key", "default/db"),
			},
			WantSelected: [][2]int{{1, 2}},
		},
		"kcm-sync-object": {
			Linked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetSync, 1, 1, "key", "default/web-abc"), To: ev(kcm, builtin.ProbeKCMReplicaSetSyncGot, 1, 2, "namespace", "default", "name", "web-abc")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetSync, 1, 1, "key", "default/web-abc"), To: ev(kcm, builtin.ProbeKCMDeploymentSyncGot, 1, 2, "namespace", "default", "name", "web-abc")},
			},
			// キャッシュになかった sync（行を通らない）は、同じ goroutine の後の sync の行に結ばない。
			SelectObservations: []domain.Observation{
				ev(kcm, builtin.ProbeKCMDeploymentSync, 1, 1, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSync, 1, 2, "key", "default/web"),
				ev(kcm, builtin.ProbeKCMDeploymentSyncGot, 1, 3, "namespace", "default", "name", "web"),
			},
			WantSelected: [][2]int{{1, 2}},
		},
		"kcm-owner-uid": {
			Linked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetSyncGot, 1, 1, "uid", "r1"), To: ev(kcm, builtin.ProbeKCMWroteAt, 2, 2, "ownerUID", "r1", "resource", "pods")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetSyncGot, 1, 1, "uid", "r1"), To: ev(kcm, builtin.ProbeKCMWroteAt, 2, 2, "ownerUID", "r1", "resource", "replicasets")},
				{From: ev(kcm, builtin.ProbeKCMDeploymentSyncGot, 1, 2, "uid", "d1"), To: ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 1, "ownerUID", "d1")},
			},
			// 作成は、その前で最も近い同じオブジェクトの sync に結ぶ。1回の sync の作成がいくつあってもすべて結ぶ。
			SelectObservations: []domain.Observation{
				ev(kcm, builtin.ProbeKCMReplicaSetSyncGot, 1, 1, "uid", "r1"),
				ev(kcm, builtin.ProbeKCMCreatePods, 2, 2, "ownerUID", "r1"),
				ev(kcm, builtin.ProbeKCMCreatePods, 3, 3, "ownerUID", "r1"),
				ev(kcm, builtin.ProbeKCMReplicaSetSyncGot, 1, 4, "uid", "r1"),
				ev(kcm, builtin.ProbeKCMCreatePods, 2, 5, "ownerUID", "r1"),
			},
			WantSelected: [][2]int{{0, 1}, {0, 2}, {3, 4}},
		},
		"kcm-created-object": {
			Linked: []contract.ObservationPair{
				// 作成の応答の行より先に、handler が通知を受け取ることがある。
				{From: ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 2, "uid", "r1", "resourceVersion", "101"), To: ev(kcm, builtin.ProbeKCMReplicaSetAddEvent, 2, 1, "uid", "r1", "resourceVersion", "101")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 1, "uid", "r1", "resourceVersion", "101"), To: ev(kcm, builtin.ProbeKCMReplicaSetAddEvent, 2, 2, "uid", "r1", "resourceVersion", "102")},
			},
			SelectObservations: []domain.Observation{
				ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 1, "uid", "r1", "resourceVersion", "101"),
				ev(kcm, builtin.ProbeKCMDeploymentRSAddEvent, 2, 2, "uid", "r1", "resourceVersion", "101"),
				ev(kcm, builtin.ProbeKCMReplicaSetAddEvent, 3, 3, "uid", "r1", "resourceVersion", "101"),
			},
			WantSelected: [][2]int{{0, 1}, {0, 2}},
		},
		"kcm-replicaset-key": {
			Linked: []contract.ObservationPair{
				// 作成の応答の行より先に、informer の通知から Add されることがある。
				{From: ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 2, "namespace", "default", "name", "web-abc"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 2, 1, "key", "default/web-abc")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 1, "namespace", "default", "name", "web-abc"), To: ev(kcm, builtin.ProbeKCMWorkqueueAdd, 2, 2, "key", "default/web")},
			},
			// 積み直す Add も、ほかの handler の Add も、同じキーならすべて作成に結ぶ。
			SelectObservations: []domain.Observation{
				ev(kcm, builtin.ProbeKCMReplicaSetCreated, 1, 1, "namespace", "default", "name", "web-abc"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 2, 2, "key", "default/web-abc"),
				ev(kcm, builtin.ProbeKCMWorkqueueAdd, 3, 3, "key", "default/web-abc"),
			},
			WantSelected: [][2]int{{0, 1}, {0, 2}},
		},
		"kcm-pod-written": {
			Linked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMWroteAt, 1, 1, "ownerUID", "r1", "resource", "pods", "resourceVersion", "103"), To: ev(kcm, builtin.ProbeKCMReplicaSetPodAddEvent, 2, 2, "ownerUID", "r1", "resourceVersion", "103")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(kcm, builtin.ProbeKCMWroteAt, 1, 1, "ownerUID", "r1", "resource", "pods", "resourceVersion", "103"), To: ev(kcm, builtin.ProbeKCMReplicaSetPodAddEvent, 2, 2, "ownerUID", "r2", "resourceVersion", "103")},
				{From: ev(kcm, builtin.ProbeKCMWroteAt, 1, 1, "ownerUID", "r1", "resource", "replicasets", "resourceVersion", "103"), To: ev(kcm, builtin.ProbeKCMReplicaSetPodAddEvent, 2, 2, "ownerUID", "r1", "resourceVersion", "103")},
			},
			SelectObservations: []domain.Observation{
				ev(kcm, builtin.ProbeKCMWroteAt, 1, 1, "ownerUID", "r1", "resource", "pods", "resourceVersion", "103"),
				ev(kcm, builtin.ProbeKCMReplicaSetPodAddEvent, 2, 2, "ownerUID", "r1", "resourceVersion", "103"),
			},
			WantSelected: [][2]int{{0, 1}},
		},
		"scheduler-pod-uid": {
			Linked: []contract.ObservationPair{
				{From: ev(scheduler, builtin.ProbeSchedulingCycle, 1, 1, "uid", "u"), To: ev(scheduler, builtin.ProbeSchedulingFailure, 1, 2, "uid", "u")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(scheduler, builtin.ProbeSchedulingCycle, 1, 1, "uid", "u"), To: ev(scheduler, builtin.ProbeSchedulerAssume, 1, 2, "uid", "v")},
				{From: ev(scheduler, builtin.ProbeSchedulingCycle, 1, 1, "uid", "u"), To: ev(kcm, builtin.ProbeSchedulerAssume, 1, 2, "uid", "u")},
			},
			SelectObservations: []domain.Observation{
				ev(scheduler, builtin.ProbeSchedulerQueueAdd, 1, 1, "uid", "u"),
				ev(scheduler, builtin.ProbeSchedulerOne, 1, 2, "uid", "u"),
				ev(scheduler, builtin.ProbeSchedulerOne, 1, 3, "uid", "u"),
			},
			WantSelected: [][2]int{{0, 1}},
		},
		"scheduler-goroutine": {
			Linked: []contract.ObservationPair{
				{From: ev(scheduler, builtin.ProbeSchedulerOne, 50, 1, "uid", "u"), To: ev(scheduler, builtin.ProbeRunBindingCycle, 900, 2, "uid", "u", "parentGoroutine", "50")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(scheduler, builtin.ProbeSchedulerOne, 50, 1, "uid", "v"), To: ev(scheduler, builtin.ProbeRunBindingCycle, 900, 2, "uid", "u", "parentGoroutine", "50")},
				{From: ev(scheduler, builtin.ProbeRunBindingCycle, 900, 1, "uid", "u"), To: ev(scheduler, builtin.ProbeBindingCycle, 901, 2, "uid", "u")},
			},
			SelectObservations: []domain.Observation{
				ev(scheduler, builtin.ProbeRunBindingCycle, 900, 1, "uid", "u"),
				ev(scheduler, builtin.ProbeBindingCycle, 900, 2, "uid", "u"),
				ev(scheduler, builtin.ProbeBindingCycle, 900, 3, "uid", "u"),
			},
			WantSelected: [][2]int{{0, 1}},
		},
		"pod-bound-status": {
			Linked: []contract.ObservationPair{
				{From: ev(scheduler, builtin.ProbeSchedulerBinderBind, 1, 1, "uid", "u"), To: ev(apiserver, builtin.ProbeAPIServerPodStatus, 2, 2, "uid", "u", "podIP", "10.244.0.9")},
				// コンポーネントをまたぐ観測の時刻は処理の順を表さないので、前後は見ない。
				{From: ev(scheduler, builtin.ProbeSchedulerBinderBind, 1, 3, "uid", "u"), To: ev(apiserver, builtin.ProbeAPIServerPodStatus, 2, 2, "uid", "u", "podIP", "10.244.0.9")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(scheduler, builtin.ProbeSchedulerBinderBind, 1, 1, "uid", "u"), To: ev(apiserver, builtin.ProbeAPIServerPodStatus, 2, 2, "uid", "v", "podIP", "10.244.0.9")},
				{From: ev(scheduler, builtin.ProbeSchedulerBind, 1, 1, "uid", "u"), To: ev(apiserver, builtin.ProbeAPIServerPodStatus, 2, 2, "uid", "u", "podIP", "10.244.0.9")},
				{From: ev(apiserver, builtin.ProbeAPIServerPodStatus, 2, 2, "uid", "u"), To: ev(scheduler, builtin.ProbeSchedulerBinderBind, 1, 3, "uid", "u")},
			},
			// 1回の bind のあとの status の更新は、どれもその bind に結ぶ。bind の関数を観測できるときは、assume から直接は結ばない。
			SelectObservations: []domain.Observation{
				ev(scheduler, builtin.ProbeSchedulerAssume, 1, 1, "uid", "u"),
				ev(scheduler, builtin.ProbeSchedulerBind, 1, 1, "uid", "u"),
				ev(scheduler, builtin.ProbeSchedulerBinderBind, 1, 1, "uid", "u"),
				ev(apiserver, builtin.ProbeAPIServerPodStatus, 2, 2, "uid", "u", "podIP", "10.244.0.9"),
				ev(apiserver, builtin.ProbeAPIServerPodStatus, 3, 3, "uid", "u", "podIP", "10.244.0.9"),
			},
			WantSelected: [][2]int{{2, 3}, {2, 4}},
		},
		// UID のない bind（Kubernetes v1.6）。同じ名前でも、名前空間が違えば結ばない。
		"scheduler-pod-name": {
			Linked: []contract.ObservationPair{
				{From: ev(scheduler, builtin.ProbeSchedulerAssume, 1, 1, "uid", "u", "namespace", "default", "name", "p"), To: ev(scheduler, builtin.ProbeSchedulerBinderBind, 2, 2, "namespace", "default", "name", "p")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(scheduler, builtin.ProbeSchedulerAssume, 1, 1, "namespace", "default", "name", "p"), To: ev(scheduler, builtin.ProbeSchedulerBinderBind, 2, 2, "namespace", "other", "name", "p")},
				{From: ev(scheduler, builtin.ProbeSchedulerAssume, 1, 1, "name", "p"), To: ev(scheduler, builtin.ProbeSchedulerBinderBind, 2, 2, "namespace", "default", "name", "p")},
				{From: ev(scheduler, builtin.ProbeSchedulerAssume, 1, 3, "namespace", "default", "name", "p"), To: ev(scheduler, builtin.ProbeSchedulerBinderBind, 2, 2, "namespace", "default", "name", "p")},
			},
			// bind に失敗してやり直した Pod の bind は、直前の assume だけに結ぶ。
			SelectObservations: []domain.Observation{
				ev(scheduler, builtin.ProbeSchedulerAssume, 1, 1, "namespace", "default", "name", "p"),
				ev(scheduler, builtin.ProbeSchedulerBinderBind, 2, 2, "namespace", "default", "name", "p"),
				ev(scheduler, builtin.ProbeSchedulerAssume, 1, 3, "namespace", "default", "name", "p"),
				ev(scheduler, builtin.ProbeSchedulerBinderBind, 3, 4, "namespace", "default", "name", "p"),
			},
			WantSelected: [][2]int{{0, 1}, {2, 3}},
		},
		// 要求を受け取る goroutine（7）と、そこから始めて etcd に書く goroutine（8）。
		"apiserver-request": {
			Linked: []contract.ObservationPair{
				{From: ev(apiserver, builtin.ProbeAPIServerRequestBody, 7, 1), To: ev(apiserver, builtin.ProbeAPIServerDecode, 7, 2)},
				{From: ev(apiserver, builtin.ProbeAPIServerDecode, 7, 1), To: ev(apiserver, builtin.ProbeAPIServerAdmit, 8, 2, "parentGoroutine", "7")},
				// v1.17 以前の作成。
				{From: ev(apiserver, builtin.ProbeAPIServerDecode, 7, 1), To: ev(apiserver, builtin.ProbeAPIServerAdmit, 7, 2)},
				{From: ev(apiserver, builtin.ProbeAPIServerRequestBody, 7, 1), To: ev(apiserver, builtin.ProbeAPIServerPatchApply, 8, 2, "parentGoroutine", "7")},
				{From: ev(apiserver, builtin.ProbeAPIServerAdmissionValidate, 8, 1), To: ev(apiserver, builtin.ProbeAPIServerEtcdWrite, 8, 2)},
				{From: ev(apiserver, builtin.ProbeAPIServerAdmissionValidate, 8, 1), To: ev(apiserver, builtin.ProbeAPIServerEtcdDelete, 8, 2)},
			},
			Unlinked: []contract.ObservationPair{
				// 別の要求の goroutine。
				{From: ev(apiserver, builtin.ProbeAPIServerRequestBody, 7, 1), To: ev(apiserver, builtin.ProbeAPIServerDecode, 9, 2)},
				{From: ev(apiserver, builtin.ProbeAPIServerDecode, 7, 1), To: ev(apiserver, builtin.ProbeAPIServerAdmit, 8, 2, "parentGoroutine", "9")},
				// 親の goroutine を読めない古いバージョン（Go 1.20 以前）。
				{From: ev(apiserver, builtin.ProbeAPIServerDecode, 7, 1), To: ev(apiserver, builtin.ProbeAPIServerAdmit, 8, 2)},
				{From: ev(apiserver, builtin.ProbeAPIServerAdmit, 8, 3), To: ev(apiserver, builtin.ProbeAPIServerValidateCreate, 8, 2)},
			},
			// etcd に断られてやり直した patch。やり直しの処理も同じ受け取りにつながり、書き込みは直前の admission だけにつながる。
			SelectObservations: []domain.Observation{
				ev(apiserver, builtin.ProbeAPIServerRequestBody, 7, 1),
				ev(apiserver, builtin.ProbeAPIServerPatchApply, 8, 2, "parentGoroutine", "7"),
				ev(apiserver, builtin.ProbeAPIServerAdmit, 8, 3, "parentGoroutine", "7"),
				ev(apiserver, builtin.ProbeAPIServerValidateUpdate, 8, 4),
				ev(apiserver, builtin.ProbeAPIServerAdmissionValidate, 8, 5),
				ev(apiserver, builtin.ProbeAPIServerEtcdWrite, 8, 6, "succeeded", "false"),
				ev(apiserver, builtin.ProbeAPIServerPatchApply, 8, 7, "parentGoroutine", "7"),
				ev(apiserver, builtin.ProbeAPIServerAdmit, 8, 8, "parentGoroutine", "7"),
				ev(apiserver, builtin.ProbeAPIServerValidateUpdate, 8, 9),
				ev(apiserver, builtin.ProbeAPIServerAdmissionValidate, 8, 10),
				ev(apiserver, builtin.ProbeAPIServerEtcdWrite, 8, 11, "succeeded", "true"),
			},
			WantSelected: [][2]int{{0, 1}, {0, 6}, {1, 2}, {2, 3}, {3, 4}, {4, 5}, {6, 7}, {7, 8}, {8, 9}, {9, 10}},
		},
		"resource-version": {
			Linked: []contract.ObservationPair{
				{From: ev(apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 1, 1, "key", "/registry/pods/default/p", "revision", "13"), To: ev(scheduler, builtin.ProbeSchedulerQueueAdd, 2, 2, "uid", "u", "resourceVersion", "13")},
			},
			Unlinked: []contract.ObservationPair{
				{From: ev(apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 1, 1, "key", "/registry/pods/default/p", "revision", "13"), To: ev(scheduler, builtin.ProbeSchedulerQueueAdd, 2, 2, "uid", "u", "resourceVersion", "14")},
			},
			SelectObservations: []domain.Observation{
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
		if k := r.Keys(access); len(k) != 0 {
			t.Errorf("%s returned keys %v for an access", r.Name(), k)
		}
		for _, p := range fixtures[r.Name()].Linked {
			if _, ok := r.Link(p.From, access); ok {
				t.Errorf("%s linked an event to an access", r.Name())
			}
			if _, ok := r.Link(access, p.To); ok {
				t.Errorf("%s linked an access to an event", r.Name())
			}
		}
	}
}
