package builtin

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "builtin"

// KeyEtcdKeyRevision は、etcd のキーと revision の組を表すキーの種類。値は `<キー>@<revision>`
// （例: `/registry/deployments/default/web@124`）。中心のパッケージの種類の定数にはないので、ここで決める。
// 組み込みのルールの定義（rules.yaml）はこの値を文字列で書く（load_test.go の TestEtcdKeyRevisionKind が照合する）。
const KeyEtcdKeyRevision domain.CorrelationKeyKind = "etcd-key-revision"

// 取り出す値の名前（domain.Extraction.Name）。組み込みの観測する箇所の定義（#31）と同じ名前にする。組み込みのルールの
// 定義（rules.yaml）は、これらの名前を文字列で書く。
const (
	FieldKey       = "key"      // etcd のキー、または workqueue のキー（観測する箇所で意味が決まる）
	FieldRevision  = "revision" // etcd の revision
	FieldSucceeded = "succeeded"
	// FieldExpectedRevision は、kube-apiserver が etcd に書くときに比べる、キーの今の ModRevision。0 はキーが
	// まだないこと（OptimisticPut、#624）。
	FieldExpectedRevision = "expectedRevision"
	FieldUID              = "uid"
	FieldResourceVersion  = "resourceVersion"
	FieldNamespace        = "namespace"
	FieldName             = "name"
	FieldOwnerUID         = "ownerUID"
	FieldResource         = "resource" // controller が書き込んだリソース（consistency.WroteAt の resource.Resource）
	// FieldParentGoroutine は、観測した goroutine を起こした goroutine の ID（runtime.curg.parentGoid）。
	FieldParentGoroutine = "parentGoroutine"
)

// 観測する箇所の ID。組み込みの観測する箇所の定義（#31）と同じ ID にする。組み込みのルールの定義（rules.yaml）は
// これらの ID を文字列で書く。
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
	// Service へのアクセスは観測する箇所のイベントでないので、定義では書けない。コードのルールを最後に足す。
	return append(out, ServiceAccessRule(), PodEndpointRule()), nil
}
