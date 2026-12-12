// Package builtin は port.ProbeCatalog の本物の実装。フェーズ1のコントロールプレーン（componentcatalog/builtin）で
// 観測する箇所を、実験で選んだ案から定義する。
//
//   - kube-controller-manager: 0002 の案C（docs/experiments/0002-goroutine-correlation.md）の関数の入口の5か所と
//     行の13か所。
//   - kube-scheduler: 0003 の案B（docs/experiments/0003-scheduler-queue.md）の9つの関数。
//   - kube-apiserver と etcd: 0009 の案A と C3（docs/experiments/0009-apiserver-etcd-correlation.md）の、
//     関数の入口の3か所、OptimisticPut の戻り、Txn の書き込みの戻りの行、sendLoop のイベントごとの行（C3）。
//
// 関数の入口と戻りの定義は、参照先（domain.ResolvedSource）によらず同じものを返す。どの関数も、Kubernetes
// v1.36.0 と v1.37.0、それぞれが指す etcd の v3.6.8 と v3.7.0 で、同じ名前と引数の名前で実在することを確かめた
// （sourcecheck_test.go。build tag sourcecheck）。
//
// 行は参照先の版で変わるので、行の定義は確かめた版（knownSources のタグのコミット）ごとに行番号を持ち、参照先の
// コミットがそのどれかで、作業ツリーに書きかけの変更がないときだけ返す。知らない版では行を推測せず、行の定義を
// 返さない（port.ProbeCatalog の決まり）。行の番号と、式が読む変数がその行で見えることも sourcecheck_test.go で
// 確かめた。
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
	// ValueSucceeded は、etcd の Txn が比べた条件を満たして書き込んだか（true か false）。失敗した Txn は結ばない（0009 の案A）。
	ValueSucceeded = "succeeded"
	// ValueWatchID と ValueIndex は、etcd が watch の応答に入れるイベントの、watch の ID と応答の中の位置（0009 の C3）。
	ValueWatchID = "watchID"
	ValueIndex   = "index"
)

// sourceVersion は、行を確かめた参照先の版。
type sourceVersion string

const (
	kubernetesV1_36_0 sourceVersion = "kubernetes v1.36.0"
	kubernetesV1_37_0 sourceVersion = "kubernetes v1.37.0"
	etcdV3_6_8        sourceVersion = "etcd v3.6.8"
	etcdV3_7_0        sourceVersion = "etcd v3.7.0"
)

// knownSources は、行を確かめた版のタグが指すコミット。タグの名前（Ref）は付け替えられうるので、コミットで見分ける。
var knownSources = map[string]sourceVersion{
	"ecf6decece6a6de25a57aad9ba90b6ce580f6f78": kubernetesV1_36_0,
	"f54c212e3a2f75d674b717a9b29052b20b60aefc": kubernetesV1_37_0,
	"4e814e204934c3c682d9e185db1dfb646d2510b3": etcdV3_6_8,
	"4d71f7c83a2cef992d57abd3284edfaf66c91a4a": etcdV3_7_0,
}

// versionOf は、参照先が行を確かめた版のどれかなら、その版を返す。作業ツリーに書きかけの変更があるときは、
// 行がずれうるので知らない版として扱う。
func versionOf(src domain.ResolvedSource) (sourceVersion, bool) {
	if src.Dirty {
		return "", false
	}
	v, ok := knownSources[src.Commit]
	return v, ok
}

// lineProbe は、関数の中の行を観測する定義。Probe の Line は空にしておき、版ごとの行番号を lines に持つ。
type lineProbe struct {
	probe domain.Probe
	lines map[sourceVersion]int
}

// at は、版 v での定義を返す。その版の行を持たなければ false を返す。
func (l lineProbe) at(v sourceVersion) (domain.Probe, bool) {
	n, ok := l.lines[v]
	if !ok {
		return domain.Probe{}, false
	}
	p := l.probe
	p.Line = n
	return p, true
}

// parentGoroutine は、今の goroutine の親の ID を読む Delve の式（0003 の tracepoints/b.json）。
const parentGoroutine = "runtime.curg.parentGoid"

// Catalog は port.ProbeCatalog の本物の実装。
type Catalog struct {
	probes map[domain.ComponentName][]domain.Probe
	lines  map[domain.ComponentName][]lineProbe
}

var _ port.ProbeCatalog = (*Catalog)(nil)

// New は、組み込みの定義を持つ Catalog を返す。
func New() *Catalog {
	c := &Catalog{probes: map[domain.ComponentName][]domain.Probe{}, lines: map[domain.ComponentName][]lineProbe{}}
	for _, p := range Probes() {
		c.probes[p.Component] = append(c.probes[p.Component], p)
	}
	for _, l := range lineProbes() {
		c.lines[l.probe.Component] = append(c.lines[l.probe.Component], l)
	}
	return c
}

// ProbesFor は port.ProbeCatalog を満たす。関数の入口と戻りの定義はいつも返し、行の定義は参照先が確かめた版の
// ときだけ、その版の行で返す（パッケージの doc）。
func (c *Catalog) ProbesFor(_ context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.Probe, error) {
	out := clone(c.probes[component])
	if v, ok := versionOf(src); ok {
		for _, l := range c.lines[component] {
			if p, ok := l.at(v); ok {
				p.Extract = slices.Clone(p.Extract)
				out = append(out, p)
			}
		}
	}
	return out, nil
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

// Probes は、参照先の版によらない組み込みの定義（関数の入口と戻り）をすべて返す。コンポーネントごとの順に並べる。
// 行の定義は版ごとなので含めない（ProbesFor で版を指定して得る）。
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

// apiServer は 0009 の kube-apiserver の側。
func apiServer() []domain.Probe {
	const c = componentbuiltin.KubeAPIServer
	write := probe("apiserver-etcd-write", c, "go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut", "apiserver-etcd-write",
		x(ValueKey, "key"),
		x(ValueRevision, "resp.Revision"),
		x(ValueSucceeded, "resp.Succeeded"))
	// 書き込み。kube-apiserver の書き込みはどれもこの関数を通る（0009）。戻り値に名前があるので、戻りで resp を読める。
	// 戻りは関数の単位なので、版によらない。
	write.Return = true
	return []domain.Probe{
		write,
		// etcd の watch の通知を kube-apiserver が受け取ったところ。呼び出しは watcher.go の1か所だけ（0009）。
		probe("apiserver-etcd-watch-recv", c, "k8s.io/apiserver/pkg/storage/etcd3.parseEvent", "apiserver-watch-recv",
			x(ValueKey, "string(e.Kv.Key)"),
			x(ValueRevision, "e.Kv.ModRevision")),
	}
}

// txnCondition は、etcd の Txn のうち、キーの ModRevision を比べるもの（kube-apiserver の OptimisticPut）だけを観測する条件。
const txnCondition = "len(r.Compare) > 0"

// etcd は 0009 の etcd の側のうち、関数の入口に置いたもの。受信の revision（Txn の戻りの行）と watch の通知
// （C3、sendLoop の行）は行の定義（etcdLines）。
func etcd() []domain.Probe {
	const c = componentbuiltin.Etcd
	txn := probe("etcd-txn-recv", c, "go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn", "etcd-receive",
		x(ValueKey, "string(r.Compare[0].Key)"))
	// kube-apiserver の書き込みは、どれもキーの ModRevision を比べる Txn（OptimisticPut）。比べるもののない Txn では
	// 式の評価が失敗するので観測しない。
	txn.Condition = txnCondition
	return []domain.Probe{
		txn,
		// 保存。入口ではまだ書いていないが、書き込む revision は beginRev+1 に決まっている（0009）。
		probe("etcd-mvcc-put", c, "go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put", "etcd-write",
			x(ValueKey, "string(key)"),
			x(ValueRevision, "tw.beginRev+1")),
	}
}

// lineProbes は、行の定義をすべて返す。コンポーネントごとの順に並べる。
func lineProbes() []lineProbe {
	var out []lineProbe
	out = append(out, controllerManagerLines()...)
	out = append(out, etcdLines()...)
	return out
}

// lines は、版ごとの行番号。
type lines = map[sourceVersion]int

func line(id domain.ProbeID, component domain.ComponentName, function, file string, at lines, stepKind string, extract ...domain.Extraction) lineProbe {
	p := probe(id, component, function, stepKind, extract...)
	p.File = file
	return lineProbe{probe: p, lines: at}
}

// k8s は、Kubernetes の両方の版で同じ行番号のとき。
func k8s(n int) lines { return lines{kubernetesV1_36_0: n, kubernetesV1_37_0: n} }

// objectValues は、オブジェクトを指す式 obj から、関連付けに使う値（uid、namespace、name、resourceVersion）を取り出す式を作る。
func objectValues(obj string) []domain.Extraction {
	return podValues(obj, ValueUID, ValueNamespace, ValueName, ValueResourceVersion)
}

// controllerManagerLines は 0002 の案C（experiments/goroutine-corr/tracepoints/c.json）のうち、行に置いた13か所。
// 実験の行は v1.36.0 のもの。0002 で読んだ式のうち、関連付けに使わない値（更新の前の resourceVersion、
// controller の種類）は取り出さない。
func controllerManagerLines() []lineProbe {
	const c = componentbuiltin.KubeControllerManager
	const (
		deployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController)."
		replicaSet = "k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController)."
		workqueue  = "k8s.io/client-go/util/workqueue.(*Typed[string])."
		dcFile     = "pkg/controller/deployment/deployment_controller.go"
		rscFile    = "pkg/controller/replicaset/replica_set.go"
		queueFile  = "staging/src/k8s.io/client-go/util/workqueue/queue.go"
	)
	owner := x(ValueOwnerUID, "rs.ObjectMeta.OwnerReferences[0].UID")
	created := line("kcm-replicaset-created", c, deployment+"getNewReplicaSet", "pkg/controller/deployment/sync.go", k8s(233), "replicaset-create",
		x(ValueNamespace, "newRS.ObjectMeta.Namespace"),
		x(ValueName, "newRS.ObjectMeta.Name"),
		x(ValueOwnerUID, "newRS.ObjectMeta.OwnerReferences[0].UID"),
		x(ValueUID, "createdRS.ObjectMeta.UID"),
		x(ValueResourceVersion, "createdRS.ObjectMeta.ResourceVersion"))
	// 作成の直後の行。作成に失敗したとき（すでにあるときを含む）は createdRS が nil で、作っていないので観測しない。
	created.probe.Condition = "err == nil"
	return []lineProbe{
		// informer のイベントの handler。Deployment と ReplicaSet の追加と更新を受け取ったところ。
		line("kcm-deployment-add-event", c, deployment+"addDeployment", dcFile, k8s(203), "informer-add", objectValues("d")...),
		line("kcm-deployment-update-event", c, deployment+"updateDeployment", dcFile, k8s(210), "informer-update", objectValues("curD")...),
		line("kcm-deployment-rs-add-event", c, deployment+"addReplicaSet", dcFile, k8s(236), "informer-add", append(objectValues("rs"), owner)...),
		// workqueue の中。Add の中で、すでに待っているキーにまとめたところ、Touch、待ちに入れたところ、列に積んだところ。
		// Done の中で、処理中に追加されたキーを列に積み直したところ。
		line("kcm-workqueue-merged", c, workqueue+"Add", queueFile, k8s(236), "workqueue-merged", x(ValueKey, "item")),
		line("kcm-workqueue-touch", c, workqueue+"Add", queueFile, k8s(237), "workqueue-touch", x(ValueKey, "item")),
		line("kcm-workqueue-insert", c, workqueue+"Add", queueFile, k8s(244), "workqueue-insert", x(ValueKey, "item")),
		line("kcm-workqueue-push", c, workqueue+"Add", queueFile, k8s(249), "workqueue-push", x(ValueKey, "item")),
		line("kcm-workqueue-requeue", c, workqueue+"Done", queueFile, k8s(297), "workqueue-requeue", x(ValueKey, "item")),
		// sync の中。キャッシュから読んだオブジェクト（sync が見た resourceVersion）と、ReplicaSet の作成。
		line("kcm-deployment-sync-got", c, deployment+"syncDeployment", dcFile, lines{kubernetesV1_36_0: 614, kubernetesV1_37_0: 598}, "controller-sync-got", objectValues("deployment")...),
		created,
		line("kcm-replicaset-add-event", c, replicaSet+"addRS", rscFile, k8s(389), "informer-add", append(objectValues("rs"), owner)...),
		line("kcm-replicaset-pod-add-event", c, replicaSet+"addPod", rscFile, k8s(466), "informer-add",
			append(objectValues("pod"), x(ValueOwnerUID, "pod.ObjectMeta.OwnerReferences[0].UID"))...),
		line("kcm-replicaset-sync-got", c, replicaSet+"syncReplicaSet", rscFile, k8s(789), "controller-sync-got", objectValues("rs")...),
	}
}

// etcdLines は 0009 の etcd の側のうち、行に置いたもの。実験の行は v3.6.8 のもの。
func etcdLines() []lineProbe {
	const c = componentbuiltin.Etcd
	// 受信の書き込みの戻りの行（return resp.(*pb.TxnResponse), nil）。Txn の応答は名前のない戻り値で、Delve の式で
	// 書けない（~r0）ので、戻りではなく戻る直前の行で読む。入口と同じ条件で、比べるもののない Txn は観測しない。
	done := line("etcd-txn-done", c, "go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn", "server/etcdserver/v3_server.go",
		lines{etcdV3_6_8: 200, etcdV3_7_0: 379}, "etcd-receive-done",
		x(ValueKey, "string(r.Compare[0].Key)"),
		x(ValueRevision, "resp.(*etcdserverpb.TxnResponse).Header.Revision"),
		x(ValueSucceeded, "resp.(*etcdserverpb.TxnResponse).Succeeded"))
	done.probe.Condition = txnCondition
	return []lineProbe{
		done,
		// watch の通知（C3）。gRPC のストリームごとの sendLoop の、応答に入れるイベントごとの行。イベントのない応答では
		// 止まらず、1つの応答の複数のイベントをそれぞれ観測する。
		line("etcd-watch-notify", c, "go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop", "server/etcdserver/api/v3rpc/watch.go",
			lines{etcdV3_6_8: 433, etcdV3_7_0: 448}, "etcd-watch-notify",
			x(ValueKey, "string(evs[i].Kv.Key)"),
			x(ValueRevision, "evs[i].Kv.ModRevision"),
			x(ValueWatchID, "wresp.WatchID"),
			x(ValueIndex, "i")),
	}
}
