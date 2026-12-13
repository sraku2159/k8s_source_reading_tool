package builtin

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "builtin"

// KeyEtcdKeyRevision は、etcd のキーと revision の組を表すキーの種類。値は `<キー>@<revision>`
// （例: `/registry/deployments/default/web@124`）。中心のパッケージの種類の定数にはないので、ここで決める。
const KeyEtcdKeyRevision domain.CorrelationKeyKind = "etcd-key-revision"

// 取り出す値の名前（domain.Extraction.Name）。組み込みの観測する箇所の定義（#31）と同じ名前にする。
const (
	FieldKey             = "key"      // etcd のキー、または workqueue のキー（観測する箇所で意味が決まる）
	FieldRevision        = "revision" // etcd の revision
	FieldSucceeded       = "succeeded"
	FieldUID             = "uid"
	FieldResourceVersion = "resourceVersion"
	FieldNamespace       = "namespace"
	FieldName            = "name"
	FieldOwnerUID        = "ownerUID"
	FieldResource        = "resource" // controller が書き込んだリソース（consistency.WroteAt の resource.Resource）
	// FieldParentGoroutine は、観測した goroutine を起こした goroutine の ID（runtime.curg.parentGoid）。
	FieldParentGoroutine = "parentGoroutine"
)

// 観測する箇所の ID。組み込みの観測する箇所の定義（#31）と同じ ID にする。
//
// ProbeAPIServerEtcdWrite、ProbeEtcdTxnDone、ProbeEtcdWatchNotify は、関数の中の行と戻りを指す観測する箇所で、
// core の domain.Probe が行と戻りを持てるようになってから足す（#87、#88、#89）。ルールには先に入れておき、
// 観測する箇所の定義を足すだけでつながるようにする。
const (
	ProbeAPIServerEtcdWrite     domain.ProbeID = "apiserver-etcd-write"      // OptimisticPut の戻り
	ProbeAPIServerEtcdWatchRecv domain.ProbeID = "apiserver-etcd-watch-recv" // etcd3.parseEvent の入口
	ProbeEtcdTxnRecv            domain.ProbeID = "etcd-txn-recv"             // (*EtcdServer).Txn の入口
	ProbeEtcdTxnDone            domain.ProbeID = "etcd-txn-done"             // (*EtcdServer).Txn の書き込みの戻りの行
	ProbeEtcdMVCCPut            domain.ProbeID = "etcd-mvcc-put"             // (*storeTxnWrite).put の入口
	ProbeEtcdWatchNotify        domain.ProbeID = "etcd-watch-notify"         // sendLoop のイベントごとの行（0009 の C3）

	ProbeKCMWorkqueueAdd     domain.ProbeID = "kcm-workqueue-add"
	ProbeKCMDeploymentSync   domain.ProbeID = "kcm-deployment-sync"
	ProbeKCMReplicaSetSync   domain.ProbeID = "kcm-replicaset-sync"
	ProbeKCMCreatePods       domain.ProbeID = "kcm-create-pods"
	ProbeKCMWroteAt          domain.ProbeID = "kcm-consistency-wrote-at"
	ProbeSchedulerQueueAdd   domain.ProbeID = "scheduler-queue-add"
	ProbeSchedulerOne        domain.ProbeID = "scheduler-schedule-one"
	ProbeSchedulingCycle     domain.ProbeID = "scheduler-scheduling-cycle"
	ProbeSchedulerAssume     domain.ProbeID = "scheduler-assume"
	ProbeSchedulingFailure   domain.ProbeID = "scheduler-scheduling-failure"
	ProbeRunBindingCycle     domain.ProbeID = "scheduler-run-binding-cycle"
	ProbeBindingCycle        domain.ProbeID = "scheduler-binding-cycle"
	ProbeSchedulerBind       domain.ProbeID = "scheduler-bind"
	ProbeSchedulerBinderBind domain.ProbeID = "scheduler-binder-bind"
)

// kube-controller-manager の行の観測する箇所の ID（0002 の案C、#89）。
const (
	ProbeKCMDeploymentAddEvent    domain.ProbeID = "kcm-deployment-add-event"    // addDeployment の handler
	ProbeKCMDeploymentUpdateEvent domain.ProbeID = "kcm-deployment-update-event" // updateDeployment の handler
	ProbeKCMDeploymentRSAddEvent  domain.ProbeID = "kcm-deployment-rs-add-event" // Deployment controller の addReplicaSet
	ProbeKCMReplicaSetAddEvent    domain.ProbeID = "kcm-replicaset-add-event"    // ReplicaSet controller の addRS
	ProbeKCMReplicaSetPodAddEvent domain.ProbeID = "kcm-replicaset-pod-add-event"
	ProbeKCMWorkqueueMerged       domain.ProbeID = "kcm-workqueue-merged"  // Add の中で、待っているキーにまとめた（queue.go L236）
	ProbeKCMWorkqueueTouch        domain.ProbeID = "kcm-workqueue-touch"   // まとめたキーが処理中でない（L237）
	ProbeKCMWorkqueueInsert       domain.ProbeID = "kcm-workqueue-insert"  // 待ちに入れた（L244）
	ProbeKCMWorkqueuePush         domain.ProbeID = "kcm-workqueue-push"    // 処理中でないので列に積んだ（L249）
	ProbeKCMWorkqueueRequeue      domain.ProbeID = "kcm-workqueue-requeue" // Done の中で、処理中に足されたキーを積み直した（L297）
	ProbeKCMDeploymentSyncGot     domain.ProbeID = "kcm-deployment-sync-got"
	ProbeKCMReplicaSetSyncGot     domain.ProbeID = "kcm-replicaset-sync-got"
	ProbeKCMReplicaSetCreated     domain.ProbeID = "kcm-replicaset-created"
)

func ep(p domain.ProbeID, fields ...string) Endpoint { return Endpoint{Probe: p, Fields: fields} }

// objKey は、オブジェクトの namespace と name から、workqueue のキー（`namespace/name`）と同じ形の値を作る端。
func objKey(p domain.ProbeID) Endpoint {
	return Endpoint{Probe: p, Fields: []string{FieldNamespace, FieldName}, Sep: "/"}
}

func chain(fields []string, probes ...domain.ProbeID) []Edge {
	var out []Edge
	for i := 1; i < len(probes); i++ {
		out = append(out, Edge{From: ep(probes[i-1], fields...), To: ep(probes[i], fields...)})
	}
	return out
}

// queueBranch は、workqueue の Add の中の分岐の行。どちらかは Add のたびに必ず通る（キューを止めているときを除く）ので、
// 記録に1つもなければ、分岐の行を観測していない。
var queueBranch = []domain.ProbeID{ProbeKCMWorkqueueMerged, ProbeKCMWorkqueueInsert}

// Definitions は組み込みのルールの定義を返す。呼ぶたびに新しい値を返す。
func Definitions() []Definition {
	keyRev := []string{FieldKey, FieldRevision}
	gid := []string{FieldGoroutine}
	return []Definition{
		// 0009: kube-apiserver と etcd のあいだは etcd のキーと revision（案A）。etcd の watch の通知は C3 で観測する。
		// 失敗した Txn の revision は、その時点の etcd の revision で、別の書き手がそのキーに書いた revision と
		// 同じになりうるので、成功した Txn（succeeded が true）だけを結ぶ。
		{
			Name:    "etcd-key-revision",
			Kind:    KeyEtcdKeyRevision,
			Require: map[string]string{FieldSucceeded: "true"},
			Edges: []Edge{
				{From: ep(ProbeAPIServerEtcdWrite, keyRev...), To: ep(ProbeEtcdTxnDone, keyRev...)},
				{From: ep(ProbeAPIServerEtcdWrite, keyRev...), To: ep(ProbeEtcdMVCCPut, keyRev...)},
				{From: ep(ProbeEtcdMVCCPut, keyRev...), To: ep(ProbeEtcdWatchNotify, keyRev...)},
				{From: ep(ProbeEtcdWatchNotify, keyRev...), To: ep(ProbeAPIServerEtcdWatchRecv, keyRev...)},
			},
		},
		// 0009: etcd の受信の入口では revision が決まらないので、同じ goroutine の書き込みの戻りの行に結ぶ。
		// etcd v3.6.8 が使う grpc-go v1.71.1 のサーバーは、numServerWorkers が 0 なら stream（unary の呼び出しも1つの
		// stream）ごとに go f() でハンドラーを動かす（grpc-go v1.71.1 server.go:1035、server.go:1038、server.go:1046）。
		// etcd は NumStreamWorkers を指定しない（etcd v3.6.8 server/etcdserver/api/v3rpc/grpc.go:44-78）。
		// 実験 0013（#97）で、使い回しの起きない既定の構成では受信と戻りが同じ goroutine で動くことを確かめた（365 件、
		// record_test.go）。そこでは goroutine が Txn を続けて受けることがなく、ルールがその場合に正しく結ぶかは実機では
		// 確かめていない（作ったデータのテストだけ）。同じ goroutine が同じキーの Txn を続けて受けると、両方の戻りの行に結ぶ。
		{
			Name:          "etcd-txn-goroutine",
			Kind:          domain.KeyGoroutine,
			SameComponent: true,
			Ordered:       true,
			Edges: []Edge{
				{From: ep(ProbeEtcdTxnRecv, FieldKey, FieldGoroutine), To: ep(ProbeEtcdTxnDone, FieldKey, FieldGoroutine)},
			},
		},
		// 0002: kube-controller-manager の workqueue は、キーで追加から sync に結び、取り出しまでの同じキーの追加を
		// 1回の処理にまとめる。Add の中の分岐の行（workqueue-branch）を観測しているときは、分岐を通して結ぶので、
		// 追加から sync へは直接結ばない（0002 の案C の AddBranch）。
		{
			Name:          "workqueue-key",
			Kind:          domain.KeyWorkqueueKey,
			SameComponent: true,
			Ordered:       true,
			Edges: []Edge{
				{From: ep(ProbeKCMWorkqueueAdd, FieldKey), To: ep(ProbeKCMDeploymentSync, FieldKey), UnlessObserved: queueBranch},
				{From: ep(ProbeKCMWorkqueueAdd, FieldKey), To: ep(ProbeKCMReplicaSetSync, FieldKey), UnlessObserved: queueBranch},
			},
			Merge: &Merge{
				Add:   []Endpoint{ep(ProbeKCMWorkqueueAdd, FieldKey)},
				Drain: []Endpoint{ep(ProbeKCMDeploymentSync, FieldKey), ep(ProbeKCMReplicaSetSync, FieldKey)},
			},
		},
		// 0002 の案C（AddBranch）: workqueue の Add の中の分岐を観測した行を通して、追加を sync に結ぶ。分岐はどれも
		// queue のロックの中で、Add を呼んだ goroutine が続けて通る（client-go v1.36.0 util/workqueue/queue.go L229-L251）。
		//   - まとめた（L236）うえで、処理中でない（L237 の Touch）: 列で待っているので、次の sync で処理する。
		//   - まとめたが、処理中だった（Touch なし）: Done が積み直した（L297）あとの sync で処理する。
		//   - 待ちに入れ（L244）、列に積んだ（L249）: 次の sync で処理する。
		//   - 待ちに入れたが、処理中だった（積まない）: Done が積み直したあとの sync で処理する。
		// 同じキーの Deployment と ReplicaSet（名前が同じ）があると、2つの controller の workqueue を見分けられない
		// （観測する箇所が同じ Typed[string].Add のため）。workqueue-key と同じ限界。
		{
			Name:          "workqueue-branch",
			Kind:          domain.KeyWorkqueueKey,
			SameComponent: true,
			Ordered:       true,
			Edges: []Edge{
				{From: ep(ProbeKCMWorkqueueAdd, FieldKey), To: ep(ProbeKCMWorkqueueMerged, FieldKey), Next: true},
				{From: ep(ProbeKCMWorkqueueAdd, FieldKey), To: ep(ProbeKCMWorkqueueInsert, FieldKey), Next: true},
				{From: ep(ProbeKCMWorkqueueMerged, FieldKey), To: ep(ProbeKCMWorkqueueTouch, FieldKey), Next: true},
				{From: ep(ProbeKCMWorkqueueInsert, FieldKey), To: ep(ProbeKCMWorkqueuePush, FieldKey), Next: true},
				{From: ep(ProbeKCMWorkqueueMerged, FieldKey), To: ep(ProbeKCMWorkqueueRequeue, FieldKey), UnlessNext: []domain.ProbeID{ProbeKCMWorkqueueTouch}},
				{From: ep(ProbeKCMWorkqueueInsert, FieldKey), To: ep(ProbeKCMWorkqueueRequeue, FieldKey), UnlessNext: []domain.ProbeID{ProbeKCMWorkqueuePush}},
				{From: ep(ProbeKCMWorkqueueTouch, FieldKey), To: ep(ProbeKCMDeploymentSync, FieldKey)},
				{From: ep(ProbeKCMWorkqueueTouch, FieldKey), To: ep(ProbeKCMReplicaSetSync, FieldKey)},
				{From: ep(ProbeKCMWorkqueuePush, FieldKey), To: ep(ProbeKCMDeploymentSync, FieldKey)},
				{From: ep(ProbeKCMWorkqueuePush, FieldKey), To: ep(ProbeKCMReplicaSetSync, FieldKey)},
				{From: ep(ProbeKCMWorkqueueRequeue, FieldKey), To: ep(ProbeKCMDeploymentSync, FieldKey)},
				{From: ep(ProbeKCMWorkqueueRequeue, FieldKey), To: ep(ProbeKCMReplicaSetSync, FieldKey)},
			},
		},
		// 0002 の案C（GoroutineInCall）: informer の handler は、同じ goroutine で workqueue の Add を呼ぶ。handler の行の
		// 次に同じ goroutine で観測した Add で、キーがオブジェクトの `namespace/name` と同じものに結ぶ。
		{
			Name:          "kcm-handler-key",
			Kind:          domain.KeyWorkqueueKey,
			SameComponent: true,
			Edges: []Edge{
				{From: objKey(ProbeKCMDeploymentAddEvent), To: ep(ProbeKCMWorkqueueAdd, FieldKey), Next: true},
				{From: objKey(ProbeKCMDeploymentUpdateEvent), To: ep(ProbeKCMWorkqueueAdd, FieldKey), Next: true},
				{From: objKey(ProbeKCMReplicaSetAddEvent), To: ep(ProbeKCMWorkqueueAdd, FieldKey), Next: true},
			},
		},
		// ReplicaSet を受けた Deployment controller と、Pod を受けた ReplicaSet controller は、持ち主（OwnerReferences）の
		// キーを Add する。行は持ち主を解決する前の行で（Kubernetes v1.36.0 pkg/controller/deployment/deployment_controller.go
		// L236-L251、pkg/controller/replicaset/replica_set.go L466-L486）、持ち主が見つからなければ Add を呼ばない。そこで、
		// handler の行の次に同じ goroutine で観測した Add のうち、キーが持ち主のキーと同じものだけに結ぶ。持ち主のキーは、
		// 記録の中の持ち主のイベント（UID が持ち主の UID と同じもの）の namespace と name から引く（0002 の案C と同じ）。
		// 持ち主のない ReplicaSet（Pod）は、合う Deployment（ReplicaSet）をいくつも Add しうるが、次の1つにしか結ばない。
		{
			Name:          "kcm-handler-goroutine",
			Kind:          domain.KeyGoroutine,
			SameComponent: true,
			Edges: []Edge{
				{
					From: ep(ProbeKCMDeploymentRSAddEvent, FieldGoroutine), To: ep(ProbeKCMWorkqueueAdd, FieldGoroutine), Next: true,
					Via: &Via{Field: FieldOwnerUID, Match: FieldUID, To: ep(ProbeKCMWorkqueueAdd, FieldKey), Lookup: []Endpoint{
						objKey(ProbeKCMDeploymentAddEvent), objKey(ProbeKCMDeploymentUpdateEvent), objKey(ProbeKCMDeploymentSyncGot),
					}},
				},
				{
					From: ep(ProbeKCMReplicaSetPodAddEvent, FieldGoroutine), To: ep(ProbeKCMWorkqueueAdd, FieldGoroutine), Next: true,
					Via: &Via{Field: FieldOwnerUID, Match: FieldUID, To: ep(ProbeKCMWorkqueueAdd, FieldKey), Lookup: []Endpoint{
						objKey(ProbeKCMReplicaSetAddEvent), objKey(ProbeKCMDeploymentRSAddEvent), objKey(ProbeKCMReplicaSetSyncGot),
					}},
				},
			},
		},
		// sync の入口から、同じ goroutine で次に観測した、キャッシュから読んだオブジェクトの行へ（キーが同じもの）。
		// キャッシュにないとき（消された）は行を通らないので結ばない。
		{
			Name:          "kcm-sync-object",
			Kind:          domain.KeyWorkqueueKey,
			SameComponent: true,
			Edges: []Edge{
				{From: ep(ProbeKCMDeploymentSync, FieldKey), To: objKey(ProbeKCMDeploymentSyncGot), Next: true},
				{From: ep(ProbeKCMReplicaSetSync, FieldKey), To: objKey(ProbeKCMReplicaSetSyncGot), Next: true},
			},
		},
		// 0002 の案C: sync が読んだオブジェクトの UID と、sync の中で作ったオブジェクトの持ち主の UID で結ぶ。同じ
		// オブジェクトの次の sync までの作成を、すべてその sync に結ぶ（ReplicaSet controller は1回の sync で Pod を
		// いくつも、別の goroutine で作る）。controller が書き込んだ resourceVersion を覚える関数は、Pod のものだけを結ぶ。
		{
			Name:          "kcm-owner-uid",
			Kind:          domain.KeyUID,
			SameComponent: true,
			Ordered:       true,
			Require:       map[string]string{FieldResource: "pods"},
			Edges: []Edge{
				{From: ep(ProbeKCMDeploymentSyncGot, FieldUID), To: ep(ProbeKCMReplicaSetCreated, FieldOwnerUID), Latest: true},
				{From: ep(ProbeKCMReplicaSetSyncGot, FieldUID), To: ep(ProbeKCMCreatePods, FieldOwnerUID), Latest: true},
				{From: ep(ProbeKCMReplicaSetSyncGot, FieldUID), To: ep(ProbeKCMWroteAt, FieldOwnerUID), Latest: true},
			},
		},
		// 0002 の案C: 作った ReplicaSet と、それを受け取った2つの controller の handler を、UID と resourceVersion で結ぶ。
		// 作成の応答と informer の通知はどちらが先に観測されるか決まらないので、前後は見ない。
		{
			Name: "kcm-created-object",
			Kind: domain.KeyUID,
			Edges: []Edge{
				{From: ep(ProbeKCMReplicaSetCreated, FieldUID, FieldResourceVersion), To: ep(ProbeKCMDeploymentRSAddEvent, FieldUID, FieldResourceVersion)},
				{From: ep(ProbeKCMReplicaSetCreated, FieldUID, FieldResourceVersion), To: ep(ProbeKCMReplicaSetAddEvent, FieldUID, FieldResourceVersion)},
			},
		},
		// 0002 の案C: controller が書き込んだ Pod の resourceVersion と持ち主の UID で、その Pod を受け取った handler に結ぶ。
		{
			Name:    "kcm-pod-written",
			Kind:    domain.KeyResourceVersion,
			Require: map[string]string{FieldResource: "pods"},
			Edges: []Edge{
				{From: ep(ProbeKCMWroteAt, FieldResourceVersion, FieldOwnerUID), To: ep(ProbeKCMReplicaSetPodAddEvent, FieldResourceVersion, FieldOwnerUID)},
			},
		},
		// 0003: kube-scheduler は Pod の UID で各段階を結ぶ（案B）。
		{
			Name:          "scheduler-pod-uid",
			Kind:          domain.KeyUID,
			SameComponent: true,
			Ordered:       true,
			Edges: append(
				chain([]string{FieldUID}, ProbeSchedulerQueueAdd, ProbeSchedulerOne, ProbeSchedulingCycle, ProbeSchedulerAssume),
				Edge{From: ep(ProbeSchedulingCycle, FieldUID), To: ep(ProbeSchedulingFailure, FieldUID)},
			),
		},
		// 0003: binding cycle は ScheduleOne の goroutine が起こした子の goroutine で動く。ScheduleOne の goroutine は
		// すべての Pod で1つなので、子への関連付けは UID と goroutine の組で決め、子の中の段階は goroutine で結ぶ。
		{
			Name:          "scheduler-goroutine",
			Kind:          domain.KeyGoroutine,
			SameComponent: true,
			Ordered:       true,
			Edges: append(
				[]Edge{{
					From: ep(ProbeSchedulerOne, FieldUID, FieldGoroutine),
					To:   ep(ProbeRunBindingCycle, FieldUID, FieldParentGoroutine),
				}},
				chain(gid, ProbeRunBindingCycle, ProbeBindingCycle, ProbeSchedulerBind, ProbeSchedulerBinderBind)...,
			),
		},
		// 0002 と 0003: kube-apiserver は etcd の watch のイベントの ModRevision を rev にし（Kubernetes v1.36.0
		// staging/src/k8s.io/apiserver/pkg/storage/etcd3/event.go:67）、オブジェクトを decode するときに
		// resourceVersion をその rev にする（同 watcher.go:712、watcher.go:771）。観測箇所 apiserver-etcd-watch-recv の
		// revision は e.Kv.ModRevision なので、この2つは同じ値になる。そこから cacher を経て informer がオブジェクトを
		// そのまま受け取る、という部分はソースを追っていないが、実験 0013（#97）で、Pod の追加 48 件すべての resourceVersion が
		// 同じ Pod のキーの revision と一致した（record_test.go。更新は scheduler-queue-add を通らないので確かめていない）。
		// revision は書き込みごとに1つなので、一致すれば値だけで相手が決まる。
		{
			Name: "resource-version",
			Kind: domain.KeyResourceVersion,
			Edges: []Edge{
				{From: ep(ProbeAPIServerEtcdWatchRecv, FieldRevision), To: ep(ProbeSchedulerQueueAdd, FieldResourceVersion)},
				{From: ep(ProbeAPIServerEtcdWatchRecv, FieldRevision), To: ep(ProbeKCMDeploymentAddEvent, FieldResourceVersion)},
				{From: ep(ProbeAPIServerEtcdWatchRecv, FieldRevision), To: ep(ProbeKCMDeploymentUpdateEvent, FieldResourceVersion)},
				{From: ep(ProbeAPIServerEtcdWatchRecv, FieldRevision), To: ep(ProbeKCMDeploymentRSAddEvent, FieldResourceVersion)},
				{From: ep(ProbeAPIServerEtcdWatchRecv, FieldRevision), To: ep(ProbeKCMReplicaSetAddEvent, FieldResourceVersion)},
				{From: ep(ProbeAPIServerEtcdWatchRecv, FieldRevision), To: ep(ProbeKCMReplicaSetPodAddEvent, FieldResourceVersion)},
			},
		},
	}
}

// Rules は組み込みのルールを返す。
func Rules() ([]port.CorrelationRule, error) {
	var out []port.CorrelationRule
	for _, d := range Definitions() {
		r, err := New(d)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}
