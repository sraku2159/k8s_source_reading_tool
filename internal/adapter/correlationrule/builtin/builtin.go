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

func ep(p domain.ProbeID, fields ...string) Endpoint { return Endpoint{Probe: p, Fields: fields} }

func chain(fields []string, probes ...domain.ProbeID) []Edge {
	var out []Edge
	for i := 1; i < len(probes); i++ {
		out = append(out, Edge{From: ep(probes[i-1], fields...), To: ep(probes[i], fields...)})
	}
	return out
}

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
		// ソースから読んだだけで、実機では確かめていない（#97）。同じ goroutine が同じキーの Txn を続けて受けると、両方の戻りの行に結ぶ。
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
		// 1回の処理にまとめる。
		{
			Name:          "workqueue-key",
			Kind:          domain.KeyWorkqueueKey,
			SameComponent: true,
			Ordered:       true,
			Edges: []Edge{
				{From: ep(ProbeKCMWorkqueueAdd, FieldKey), To: ep(ProbeKCMDeploymentSync, FieldKey)},
				{From: ep(ProbeKCMWorkqueueAdd, FieldKey), To: ep(ProbeKCMReplicaSetSync, FieldKey)},
			},
			Merge: &Merge{
				Add:   []Endpoint{ep(ProbeKCMWorkqueueAdd, FieldKey)},
				Drain: []Endpoint{ep(ProbeKCMDeploymentSync, FieldKey), ep(ProbeKCMReplicaSetSync, FieldKey)},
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
		// そのまま受け取る、という部分はソースを追っておらず、実機でも確かめていない（0003 では「見込み」、#97 で確かめる）。
		// revision は書き込みごとに1つなので、一致すれば値だけで相手が決まる。
		{
			Name: "resource-version",
			Kind: domain.KeyResourceVersion,
			Edges: []Edge{
				{From: ep(ProbeAPIServerEtcdWatchRecv, FieldRevision), To: ep(ProbeSchedulerQueueAdd, FieldResourceVersion)},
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
