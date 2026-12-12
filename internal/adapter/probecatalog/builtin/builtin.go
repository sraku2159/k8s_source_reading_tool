// Package builtin は port.ProbeCatalog の本物の実装。フェーズ1のコントロールプレーン（componentcatalog/builtin）で
// 観測する箇所を、実験で選んだ案から定義する。
//
//   - kube-controller-manager: 0002 の案C（docs/experiments/0002-goroutine-correlation.md）のうち、関数の入口の5か所。
//   - kube-scheduler: 0003 の案B（docs/experiments/0003-scheduler-queue.md）の9つの関数。
//   - kube-apiserver と etcd: 0009 の案A と C3（docs/experiments/0009-apiserver-etcd-correlation.md）のうち、
//     関数の入口の3か所。
//
// domain.Probe はまだ関数の入口しか指せないので、行や戻りに置く観測箇所（0002 の行の13か所、0009 の
// OptimisticPut の戻り、Txn の戻りの行、C3 の sendLoop の行）は入れていない。#87（core）、#88（Delve）の後に
// #89 で足す。足すときの ID と値の名前は #32 と合わせて予約してある（#32 のコメント）。
//
// どの関数も、Kubernetes v1.36.0 と v1.37.0、それぞれが指す etcd の v3.6.8 と v3.7.0 で、同じ名前と引数の名前で
// 実在することを確かめた（sourcecheck_test.go。build tag sourcecheck）。関数の位置は版で変わらない定義なので、
// 参照先（domain.ResolvedSource）によらず同じ定義を返す。
//
// 取り出す値の名前（domain.Extraction.Name）は、関連付けのルール（correlationrule/builtin、#32）との約束。
// 同じ意味の値には、コンポーネントをまたいで同じ名前を使う（uid、namespace、name、resourceVersion、key、revision など）。
package builtin

import (
	"context"
	"slices"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前。
const Name = "builtin"

// 取り出す値の名前。関連付けのルールはこの名前で Event.Extracted を読む。
const (
	ValueUID             = "uid"
	ValueNamespace       = "namespace"
	ValueName            = "name"
	ValueResourceVersion = "resourceVersion"
	ValueOwnerUID        = "ownerUID"
	ValueGenerateName    = "generateName"
	ValueResource        = "resource"
	// ValueKey は、workqueue と sync のキー（namespace/name）と、etcd のキー（/registry/...）の両方に使う。
	// どちらの意味かは観測する箇所（StepKind）で決まる。
	ValueKey      = "key"
	ValueRevision = "revision"
	ValueNode     = "node"
	ValueAttempts = "attempts"
	ValueCode     = "code"
	// ValueParentGoroutine は、観測した goroutine を作った goroutine の ID。0003 で binding cycle の goroutine を
	// スケジューリングの goroutine に結ぶのに使った。
	ValueParentGoroutine = "parentGoroutine"
)

// parentGoroutine は、今の goroutine の親の ID を読む Delve の式（0003 の tracepoints/b.json）。
const parentGoroutine = "runtime.curg.parentGoid"

// Catalog は port.ProbeCatalog の本物の実装。
type Catalog struct {
	probes map[domain.ComponentName][]domain.Probe
}

var _ port.ProbeCatalog = (*Catalog)(nil)

// New は、組み込みの定義を持つ Catalog を返す。
func New() *Catalog {
	c := &Catalog{probes: map[domain.ComponentName][]domain.Probe{}}
	for _, p := range Probes() {
		c.probes[p.Component] = append(c.probes[p.Component], p)
	}
	return c
}

// ProbesFor は port.ProbeCatalog を満たす。定義は参照先の版によらない（パッケージの doc）。
func (c *Catalog) ProbesFor(_ context.Context, component domain.ComponentName, _ domain.ResolvedSource) ([]domain.Probe, error) {
	return clone(c.probes[component]), nil
}

// clone は、呼び出し側が書き換えても定義が変わらないように、Extract まで写す。
func clone(probes []domain.Probe) []domain.Probe {
	if len(probes) == 0 {
		return nil
	}
	out := slices.Clone(probes)
	for i := range out {
		out[i].Extract = slices.Clone(out[i].Extract)
	}
	return out
}

// Probes は組み込みの定義をすべて返す。コンポーネントごとの順に並べる。
func Probes() []domain.Probe {
	var out []domain.Probe
	out = append(out, controllerManager()...)
	out = append(out, scheduler()...)
	out = append(out, apiServer()...)
	out = append(out, etcd()...)
	return out
}

func probe(id domain.ProbeID, component domain.ComponentName, function, stepKind string, extract ...domain.Extraction) domain.Probe {
	return domain.Probe{
		ID: id, Component: component, Function: function,
		// 詳しく記録する関数は利用者が UI で選ぶ（要件の「詳しく記録する関数を UI で指定できます」）。既定はステップだけ。
		Detail:   domain.DetailStep,
		StepKind: stepKind,
		Extract:  extract,
	}
}

func x(name, expr string) domain.Extraction { return domain.Extraction{Name: name, Expr: expr} }

// controllerManager は 0002 の案C（experiments/goroutine-corr/tracepoints/c.json）のうち、関数の入口に置いたもの。
func controllerManager() []domain.Probe {
	const c = componentbuiltin.KubeControllerManager
	return []domain.Probe{
		// workqueue の Add。0002 ではこの名前で置けた（Delve は型引数を具体的な型で書いた名前を受け付ける）。
		probe("kcm-workqueue-add", c, "k8s.io/client-go/util/workqueue.(*Typed[string]).Add", "workqueue-add",
			x(ValueKey, "item")),
		probe("kcm-deployment-sync", c, "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment", "controller-sync",
			x(ValueKey, "key")),
		probe("kcm-replicaset-sync", c, "k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet", "controller-sync",
			x(ValueKey, "key")),
		// Pod の作成。owner の参照は呼び出し側（GetPodFromTemplate）で入れてあるので、入口で読める。
		probe("kcm-create-pods", c, "k8s.io/kubernetes/pkg/controller.RealPodControl.createPods", "pod-create",
			x(ValueNamespace, "namespace"),
			x(ValueGenerateName, "pod.ObjectMeta.GenerateName"),
			x(ValueOwnerUID, "pod.ObjectMeta.OwnerReferences[0].UID")),
		// controller が書き込んだ resourceVersion を覚える関数。書き込みの応答の resourceVersion が分かる。
		probe("kcm-consistency-wrote-at", c, "k8s.io/kubernetes/pkg/controller/util/consistency.(*RealConsistencyStore).WroteAt", "consistency-wrote-at",
			x(ValueNamespace, "owner.Namespace"),
			x(ValueName, "owner.Name"),
			x(ValueOwnerUID, "ownerUID"),
			x(ValueResource, "resource.Resource"),
			x(ValueResourceVersion, "rv")),
	}
}

// podValues は、Pod を指す式 pod から、関連付けに使う値を取り出す式を作る。
func podValues(pod string, names ...string) []domain.Extraction {
	field := map[string]string{
		ValueUID:             ".ObjectMeta.UID",
		ValueNamespace:       ".ObjectMeta.Namespace",
		ValueName:            ".ObjectMeta.Name",
		ValueResourceVersion: ".ObjectMeta.ResourceVersion",
	}
	out := make([]domain.Extraction, 0, len(names))
	for _, n := range names {
		out = append(out, x(n, pod+field[n]))
	}
	return out
}

// scheduler は 0003 の案B（experiments/scheduler-queue/tracepoints/b.json）の9つの関数。
func scheduler() []domain.Probe {
	const c = componentbuiltin.KubeScheduler
	const pkg = "k8s.io/kubernetes/pkg/scheduler"
	const queued = "podInfo.PodInfo.Pod"
	const assumed = "assumedPodInfo.PodInfo.Pod"
	with := func(base []domain.Extraction, more ...domain.Extraction) []domain.Extraction {
		return append(append(base, more...), x(ValueParentGoroutine, parentGoroutine))
	}
	return []domain.Probe{
		probe("scheduler-queue-add", c, pkg+".(*Scheduler).addPodToSchedulingQueue", "scheduler-queue-add",
			with(podValues("pod", ValueUID, ValueNamespace, ValueName, ValueResourceVersion))...),
		probe("scheduler-schedule-one", c, pkg+".(*Scheduler).scheduleOnePod", "scheduler-schedule-one",
			with(podValues(queued, ValueUID, ValueNamespace, ValueName, ValueResourceVersion), x(ValueAttempts, "podInfo.Attempts"))...),
		probe("scheduler-scheduling-cycle", c, pkg+".(*Scheduler).schedulingCycle", "scheduler-scheduling-cycle",
			with(podValues(queued, ValueUID, ValueName))...),
		probe("scheduler-assume", c, pkg+".(*Scheduler).assume", "scheduler-assume",
			with(podValues(assumed, ValueUID, ValueName), x(ValueNode, "host"))...),
		probe("scheduler-scheduling-failure", c, pkg+".(*Scheduler).handleSchedulingFailure", "scheduler-scheduling-failure",
			with(podValues(queued, ValueUID, ValueName, ValueResourceVersion), x(ValueAttempts, "podInfo.Attempts"), x(ValueCode, "status.code"))...),
		probe("scheduler-run-binding-cycle", c, pkg+".(*Scheduler).runBindingCycle", "scheduler-run-binding-cycle",
			with(podValues(assumed, ValueUID, ValueName), x(ValueNode, "scheduleResult.SuggestedHost"))...),
		probe("scheduler-binding-cycle", c, pkg+".(*Scheduler).bindingCycle", "scheduler-binding-cycle",
			with(podValues(assumed, ValueUID, ValueName))...),
		probe("scheduler-bind", c, pkg+".(*Scheduler).bind", "scheduler-bind",
			with(podValues("assumed", ValueUID, ValueName), x(ValueNode, "targetNode"))...),
		probe("scheduler-binder-bind", c, pkg+"/framework/plugins/defaultbinder.DefaultBinder.Bind", "scheduler-binder-bind",
			with(podValues("p", ValueUID, ValueNamespace, ValueName, ValueResourceVersion), x(ValueNode, "nodeName"))...),
	}
}

// apiServer は 0009 の kube-apiserver の側のうち、関数の入口に置いたもの。書き込み（OptimisticPut の戻り）は #89 で足す。
func apiServer() []domain.Probe {
	const c = componentbuiltin.KubeAPIServer
	return []domain.Probe{
		// etcd の watch の通知を kube-apiserver が受け取ったところ。呼び出しは watcher.go の1か所だけ（0009）。
		probe("apiserver-etcd-watch-recv", c, "k8s.io/apiserver/pkg/storage/etcd3.parseEvent", "apiserver-watch-recv",
			x(ValueKey, "string(e.Kv.Key)"),
			x(ValueRevision, "e.Kv.ModRevision")),
	}
}

// etcd は 0009 の etcd の側のうち、関数の入口に置いたもの。受信の revision（Txn の戻りの行）と watch の通知
// （C3、sendLoop の行）は #89 で足す。
func etcd() []domain.Probe {
	const c = componentbuiltin.Etcd
	txn := probe("etcd-txn-recv", c, "go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn", "etcd-receive",
		x(ValueKey, "string(r.Compare[0].Key)"))
	// kube-apiserver の書き込みは、どれもキーの ModRevision を比べる Txn（OptimisticPut）。比べるもののない Txn では
	// 式の評価が失敗するので観測しない。
	txn.Condition = "len(r.Compare) > 0"
	return []domain.Probe{
		txn,
		// 保存。入口ではまだ書いていないが、書き込む revision は beginRev+1 に決まっている（0009）。
		probe("etcd-mvcc-put", c, "go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put", "etcd-write",
			x(ValueKey, "string(key)"),
			x(ValueRevision, "tw.beginRev+1")),
	}
}
