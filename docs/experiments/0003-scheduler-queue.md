# 0003 kube-scheduler 独自のキューでの関連付け

- 関係する Issue: #4
- 状態: 下調べ済み（実機での試行待ち）
- 試した環境: 未実施。予定は OrbStack の Linux マシン、Kubernetes v1.36.0（`DBG=1` でビルドした kube-scheduler）、Delve（バージョンは試すときに記録する）

要件の「[実装の前に確かめること](../requirements.md#実装の前に確かめること)」のうち、kube-scheduler 独自のキュー（SchedulingQueue）での関連付けを扱う。対象は「[データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)」の replicas: 3 の Deployment を送信する行のうち、「kube-scheduler での受信と binding の POST（3回）」の部分である。

この記録の Kubernetes のソースの根拠は、すべて v1.36.0 のタグを指す。kube-scheduler のキュー（PriorityQueue、activeQ、backoffQ、unschedulablePods）は、v1.36.0 では `pkg/scheduler/backend/queue/` にある。

## 比べる基準

- 要件を満たすか: replicas: 3 の Deployment を送信したとき、3つの Pod それぞれについて、kube-scheduler での受信から binding の POST までが1本の流れとして関連付けられ、根拠の値（Pod の UID など）を示せること。送信したデータに関係する処理だけが並ぶこと。名前だけを変えて5回送信したときに同じ形のトレースになること。
- 計測した値: 1つの Pod あたりの tracepoint の到達回数、送信から3つ目の binding の POST までの時間（追跡あり・なし）、kube-scheduler のメモリ。
- 実装と保守の手間: 観測する関数の数、関数が非公開か公開か、v1.37.0 でも同じ関数名と引数名で使えるか（[拡張性の受入条件](../requirements.md#拡張性の受入条件)の参照先を v1.36.0 と v1.37.0 にする行）。

## 前提にした feature gate の既定値

v1.36.0 の既定値で、Pod 1つの通り道に関係するものを並べる。

| feature gate | 既定値と段階 | 通り道への影響 | 根拠 |
| --- | --- | --- | --- |
| SchedulerAsyncAPICalls | false（Beta） | false のときは API の呼び出しを非同期に送る仕組み（APIDispatcher）を作らず、binding の POST は binding cycle の goroutine から直接送る | [kube_features.go#L1935](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1935)、[scheduler.go#L356](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/scheduler.go?plain=1#L356)、[scheduler.go#L437](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/scheduler.go?plain=1#L437) |
| SchedulerQueueingHints | true（GA、既定値に固定） | Pop した Pod を UID で inFlightPods に登録し、Done で外す | [kube_features.go#L1948](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1948)、[active_queue.go#L292](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L292) |
| SchedulerPopFromBackoffQ | true（Beta） | activeQ が空のとき、Pop は backoffQ からも取り出す | [kube_features.go#L1944](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1944)、[active_queue.go#L313](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L313) |
| NominatedNodeNameForExpectation | true（Beta） | binding cycle の初めに PreBindPreFlight を呼ぶ。PreBind で処理する Pod だけ、binding の前に NominatedNodeName を更新する API 呼び出しが増える | [kube_features.go#L1739](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1739)、[schedule_one.go#L411](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L411) |
| OpportunisticBatching | true（Beta） | 同じ形の Pod では、前の Pod の結果をノードの候補（nodeHint）として使う。replicas: 3 の Pod は同じ形なので、2つ目以降の Pod は1つ目と違う関数を通ることがある | [kube_features.go#L1744](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1744)、[schedule_one.go#L660](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L660)、[schedule_one.go#L666](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L666) |
| GenericWorkload、GangScheduling | false（Alpha） | false のときは Pod を1つずつ扱う scheduleOnePod を通る | [kube_features.go#L1474](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1474)、[kube_features.go#L1478](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1478)、[schedule_one.go#L78](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L78) |

Deployment の Pod は PVC も ResourceClaim も持たないので、PreBindPreFlight は VolumeBinding、DynamicResources とも Skip を返し（[volume_binding.go#L546](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/volumebinding/volume_binding.go?plain=1#L546)、[volume_binding.go#L561](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/volumebinding/volume_binding.go?plain=1#L561)、[dynamicresources.go#L1460](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/dynamicresources/dynamicresources.go?plain=1#L1460)）、kube-scheduler が送る API 呼び出しは binding の POST だけになる見込みである。

## Pod が informer で届いてから binding の POST までの流れ

既定の feature gate で、Pod 1つが kube-scheduler に届いてから binding の POST を送るまでに通る関数を順に並べる。関数名は Delve で指定するときの形（パッケージのパスを除いたもの）で書く。

| 順 | goroutine | 関数と処理 | 根拠 |
| --- | --- | --- | --- |
| 1 | informer のハンドラーの goroutine（client-go の `processorListener.run`。ハンドラーの登録ごとに1つ） | `(*processorListener).run` が `ResourceEventHandlerFuncs.OnAdd` を呼び、kube-scheduler が登録した `(*Scheduler).addPod` に Pod を渡す | [shared_informer.go#L1135](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1135)、[shared_informer.go#L1360](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1360)、[controller.go#L299](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L299)、[eventhandlers.go#L498](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L498) |
| 2 | 同上 | `(*Scheduler).addPod` は、ノードが決まっていない Pod で、プロファイルが担当する Pod を `(*Scheduler).addPodToSchedulingQueue(pod)` に渡す | [eventhandlers.go#L128](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L128)、[eventhandlers.go#L139](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L139)、[eventhandlers.go#L210](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L210) |
| 3 | 同上 | `(*PriorityQueue).Add(ctx, pod)` が `newQueuedPodInfo` で QueuedPodInfo を作る | [eventhandlers.go#L216](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L216)、[scheduling_queue.go#L741](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L741)、[scheduling_queue.go#L1530](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1530) |
| 4 | 同上 | `(*PriorityQueue).moveToActiveQ(logger, pInfo, event, movesFromBackoffQ)` が PreEnqueue プラグインを呼び、通れば `(*unlockedActiveQueue).add` で activeQ（ヒープ）に入れる。待っている Pop を `broadcast` で起こす | [scheduling_queue.go#L672](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L672)、[scheduling_queue.go#L706](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L706)、[active_queue.go#L108](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L108) |
| 5 | ScheduleOne の goroutine（`Run` が1つだけ起動し、`ScheduleOne` を繰り返し呼ぶ） | `(*Scheduler).ScheduleOne` が `NextPod` を呼ぶ。`NextPod` には `(*PriorityQueue).Pop` が入っている | [scheduler.go#L560](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/scheduler.go?plain=1#L560)、[scheduler.go#L460](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/scheduler.go?plain=1#L460)、[schedule_one.go#L69](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L69) |
| 6 | 同上 | `(*PriorityQueue).Pop` → `(*activeQueue).unlockedPop` が、空なら `cond.Wait` で待ち、ヒープから取り出して `(*activeQueue).unlockedMovePodToInFlight(pInfo)` を呼ぶ。ここで `Attempts` を1増やし、Pod の UID を inFlightPods に登録し、scheduling cycle の番号（`schedCycle`）を1増やす | [scheduling_queue.go#L1010](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1010)、[active_queue.go#L328](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L328)、[active_queue.go#L342](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L342)、[active_queue.go#L281](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L281) |
| 7 | 同上 | `(*Scheduler).scheduleOnePod(ctx, podInfo)` → `(*Scheduler).schedulingCycle` → `schedulingAlgorithm` → `SchedulePod`（中身は `(*Scheduler).schedulePod`）でノードを選ぶ。Filter はノードごとに Parallelizer の goroutine で並行に動く | [schedule_one.go#L99](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L99)、[schedule_one.go#L140](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L140)、[schedule_one.go#L187](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L187)、[schedule_one.go#L570](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L570)、[schedule_one.go#L846](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L846) |
| 8 | 同上 | `prepareForBindingCycle` → `(*Scheduler).assumeAndReserve` が QueuedPodInfo を `DeepCopy` し、`(*Scheduler).assume(logger, state, assumedPodInfo, host)` で `Spec.NodeName` を設定して `Cache.AssumePod` に渡す。続いて Reserve と Permit を呼ぶ | [schedule_one.go#L192](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L192)、[schedule_one.go#L323](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L323)、[schedule_one.go#L1113](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L1113)、[schedule_one.go#L1132](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L1132) |
| 9 | ScheduleOne の goroutine から、Pod ごとに新しい goroutine を作る | `go sched.runBindingCycle(ctx, state, fwk, scheduleResult, assumedPodInfo, start, podsToActivate)`。ScheduleOne の goroutine は次の Pod の Pop に戻る | [schedule_one.go#L147](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L147) |
| 10 | binding cycle の goroutine | `(*Scheduler).runBindingCycle` → `(*Scheduler).bindingCycle` が PreBindPreFlight と WaitOnPermit を呼び、`SchedulingQueue.Done(assumedPod.UID)` で inFlightPods から外し、PreBind を呼ぶ | [schedule_one.go#L151](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L151)、[schedule_one.go#L397](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L397)、[schedule_one.go#L453](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L453) |
| 11 | 同上 | `(*Scheduler).bind(ctx, schedFramework, assumed, targetNode, state)` → `RunBindPlugins` → `runBindPlugin` → `DefaultBinder.Bind(ctx, state, p, nodeName)` | [schedule_one.go#L476](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L476)、[schedule_one.go#L1148](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L1148)、[framework.go#L1775](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/runtime/framework.go?plain=1#L1775)、[framework.go#L1813](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/runtime/framework.go?plain=1#L1813)、[default_binder.go#L51](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/defaultbinder/default_binder.go?plain=1#L51) |
| 12 | 同上 | `DefaultBinder.Bind` が namespace、name、UID を持つ Binding を作り、`APICacher()` が nil なので `Pods(ns).Bind` を直接呼ぶ。client-go の `(*pods).Bind` が `POST /api/v1/namespaces/{namespace}/pods/{name}/binding` を送る | [default_binder.go#L54](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/defaultbinder/default_binder.go?plain=1#L54)、[default_binder.go#L70](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/defaultbinder/default_binder.go?plain=1#L70)、[pod_expansion.go#L49](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/kubernetes/typed/core/v1/pod_expansion.go?plain=1#L49) |

binding の POST のあと、ノードが決まった Pod の更新が informer で届き、`(*Scheduler).updatePod` が `addAssignedPodToCache` を呼んで、assume した Pod をキャッシュで確定させる（[eventhandlers.go#L161](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L161)、[eventhandlers.go#L375](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L375)）。これも同じ UID の処理なので、トレースの最後のステップとして並べられる。

## goroutine が切り替わる箇所と関連付けに使える値

| 切り替わる箇所 | 前後の goroutine | 越えて使える値 | 変わる値と注意 |
| --- | --- | --- | --- |
| kube-apiserver の watch から informer へ | kube-apiserver → informer のハンドラーの goroutine | Pod の UID、namespace/name、resourceVersion。`addPod` が受け取る Pod の resourceVersion は、kube-controller-manager の Pod の POST で etcd に書いた resourceVersion と一致する見込み（実機で確かめる） | ハンドラーの goroutine はすべての Pod で共通で、goroutine の ID は3つの Pod で同じ値になる。Pod の区別には UID を使う |
| activeQ（`Add` から `Pop` まで） | informer のハンドラーの goroutine → ScheduleOne の goroutine | Pod の UID、namespace/name（activeQ と backoffQ のヒープのキーは `namespace/name`、[scheduling_queue.go#L1545](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1545)）。`Add` で作った QueuedPodInfo のポインタがそのまま `Pop` で返るので、ポインタの値も使える | activeQ にいる間に Pod の更新が届くと、同じ QueuedPodInfo の中の Pod が新しいものに置き換わり、resourceVersion が変わる（[active_queue.go#L118](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L118)）。`Attempts` は `Pop` で1増える |
| `go sched.runBindingCycle` | ScheduleOne の goroutine → binding cycle の goroutine（Pod ごとに新しく作る） | Pod の UID、namespace/name、resourceVersion（`DeepCopy` で同じ値を写す）、`Spec.NodeName` と `scheduleResult.SuggestedHost`（選んだノード）、`Attempts`。binding cycle の goroutine は Pod ごとに別なので、この goroutine の中では goroutine の ID で同じ Pod の処理をまとめられる | QueuedPodInfo は `DeepCopy` した別のオブジェクト（assumedPodInfo）になり、ポインタの値が変わる（[schedule_one.go#L323](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L323)、[types.go#L663](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/types.go?plain=1#L663)） |
| binding の POST | binding cycle の goroutine → kube-apiserver | Binding の namespace、name、UID（[default_binder.go#L54](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/defaultbinder/default_binder.go?plain=1#L54)）。kube-apiserver 側では `BindingREST.Create` が受け取り、UID を前提条件に使う（[storage.go#L177](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/registry/core/pod/storage/storage.go?plain=1#L177)、[storage.go#L213](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/registry/core/pod/storage/storage.go?plain=1#L213)） | Binding は resourceVersion を持たない。kube-apiserver 側の処理と Audit-ID で結ぶ方法は、kube-apiserver の観測と合わせて決める |
| 再試行（backoffQ、unschedulablePods から activeQ へ） | ScheduleOne の goroutine（`handleSchedulingFailure`）または binding cycle の goroutine（`handleBindingCycleError`）→ キューの定期処理の goroutine（[scheduling_queue.go#L439](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L439)、[scheduling_queue.go#L442](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L442)）や informer のハンドラーの goroutine → ScheduleOne の goroutine | Pod の UID、namespace/name。`Attempts` は試行ごとに増えるので、何回目の試行かを示せる | `handleSchedulingFailure` は informer のキャッシュにある最新の Pod で中身を置き換えるので、resourceVersion が変わる（[schedule_one.go#L1266](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L1266)）。binding に失敗したときは assumedPodInfo（コピー）がキューに戻るので、QueuedPodInfo のポインタも変わる（[schedule_one.go#L535](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L535)） |

まとめると、kube-scheduler の中で受信から binding の POST まで変わらずに使える値は Pod の UID で、namespace/name がそれに次ぐ。resourceVersion は kube-scheduler の外（kube-controller-manager の Pod の POST）と結ぶのに使い、kube-scheduler の中では途中で変わることがある値として扱う。goroutine の ID は、ScheduleOne の goroutine がすべての Pod で共通なので、Pod ごとの関連付けには binding cycle の goroutine の中でだけ使う。

### 同じ Pod が何度もキューに入るとき

- activeQ と backoffQ は `namespace/name` をキーにしたヒープで、同じキーの追加は上書きになる（[scheduling_queue.go#L409](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L409)、[active_queue.go#L108](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L108)）。unschedulablePods は `name_namespace` をキーにした map である（[unschedulable_pods.go#L42](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/unschedulable_pods.go?plain=1#L42)）。
- キューにいる間に Pod の更新が届くと、`(*PriorityQueue).Update` は同じ QueuedPodInfo の中の Pod を置き換える（[scheduling_queue.go#L1125](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1125)）。2つの informer のイベントが1回のスケジューリングにまとまるので、workqueue のときと同じように「まとまった」ことをトレースに表示できる。
- Pod がスケジューリング中（inFlightPods にいる間）に更新が届くと、キューには入れずにイベントとして記録し、失敗して戻るときの判断に使う（[scheduling_queue.go#L1116](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1116)）。
- resourceVersion が同じ更新は `updatePodInSchedulingQueue` の最初で捨てる（[eventhandlers.go#L284](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L284)）。
- 同じ UID の Pod が inFlightPods に二重に入ろうとすると、エラーとして記録してその Pod を捨てる（[active_queue.go#L288](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L288)）。
- 失敗した Pod は `(*PriorityQueue).AddUnschedulableIfNotPresent` で backoffQ か unschedulablePods に戻り（[scheduling_queue.go#L905](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L905)）、`flushBackoffQCompleted` などで activeQ に移って再び Pop される（[scheduling_queue.go#L968](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L968)）。同じ UID で `Attempts` が増えていくので、試行ごとに分けて並べられる。

## Delve で取れる値

- tracepoint は止めずに続ける breakpoint で、到達したときの引数、goroutine の情報、スタックを取れる。`dlv trace` は正規表現に合う関数すべてに tracepoint を置き、`-p` で動いているプロセスに取り付けられる（[dlv trace](https://github.com/go-delve/delve/blob/master/Documentation/usage/dlv_trace.md)、[CLI のコマンド](https://github.com/go-delve/delve/blob/master/Documentation/cli/README.md)）。
- API の Breakpoint には、tracepoint にする `Tracepoint`、goroutine の情報を取る `Goroutine`、評価する式の `Variables`、引数を読む `LoadArgs` がある。到達したときの BreakpointInfo に goroutine、引数、式の値が入る（[service/api](https://pkg.go.dev/github.com/go-delve/delve/service/api)、v1.27.2 で確認）。
- goroutine の情報は ID、`GoStatementLoc`（その goroutine を作った `go` 文の位置）、`StartLoc`、Labels である。ID はその goroutine 自身のもので、親の goroutine を知るには、`GODEBUG=tracebackancestors=N` で起動して `stack -a` で祖先のスタックを読む（[CLI のコマンド](https://github.com/go-delve/delve/blob/master/Documentation/cli/README.md)、[runtime の GODEBUG](https://pkg.go.dev/runtime)）。
- binding cycle の goroutine は `GoStatementLoc` が schedule_one.go の147行目を指すはずなので、binding cycle の goroutine であることを位置で確かめられる。`StartLoc` はコンパイラが作る包み関数を指すかもしれない（推測。実機で確かめる）。
- `Variables` には `pInfo.PodInfo.Pod.ObjectMeta.UID` のようにフィールドをたどる式を書く。埋め込みフィールドを省いた `pInfo.Pod.UID` の形で読めるかは実機で確かめる。

## 案A: キューに出し入れする関数を観測する

### 案A の仕組み

PriorityQueue に Pod を入れる関数と取り出す関数に tracepoint を置き、Pod の UID と namespace/name で入れた側と取り出した側を結ぶ。`Pop` の引数は logger だけで、Pod は戻り値で返るので、取り出しは `Pop` の中で QueuedPodInfo を引数に受け取る `(*activeQueue).unlockedMovePodToInFlight` で観測する（[active_queue.go#L281](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L281)）。binding cycle の goroutine では `(*PriorityQueue).Done(pod)` が UID を引数に受け取る（[schedule_one.go#L453](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L453)、[scheduling_queue.go#L1051](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1051)）。binding の POST はキューの外にあるので、終わりの点として `DefaultBinder.Bind` を加える。

### 案A の見込み

- 関連付け: 受信（`addPodToSchedulingQueue`）、入れる（`Add`、`moveToActiveQ`）、取り出す（`unlockedMovePodToInFlight`）、binding cycle での `Done`、binding の POST（`DefaultBinder.Bind`）が、すべて Pod の UID を持つ。3つの Pod それぞれを1本の流れにできる見込みである。
- キューの出し入れが見えるので、activeQ、backoffQ、unschedulablePods の間の移動と再試行、キューの中での更新のまとまりをトレースに出せる。
- scheduling cycle の中（ノードの選択、assume）はステップとして並ばない。Pop と `Done` の間にある処理は、ScheduleOne の goroutine の ID と時刻の順で「この Pod の scheduling cycle の中」と見なすことになる。ScheduleOne は Pod を1つずつ順に処理するので、Pop から次の Pop までをその Pod の処理と見なせる。
- 保守: `unlockedMovePodToInFlight` は非公開の関数で、キューの作りの変更で名前や形が変わりやすい（推測）。v1.37.0 で同じ名前と引数で使えるかを確かめる。

### 案A で観測する関数と取り出す値

| 関数 | goroutine | 取り出す引数と式 |
| --- | --- | --- |
| `k8s.io/kubernetes/pkg/scheduler.(*Scheduler).addPodToSchedulingQueue` | informer のハンドラー | `pod` の `ObjectMeta.UID`、`Namespace`、`Name`、`ResourceVersion` |
| `k8s.io/kubernetes/pkg/scheduler/backend/queue.(*PriorityQueue).moveToActiveQ` | informer のハンドラー、キューの定期処理 | `pInfo` の `PodInfo.Pod.ObjectMeta.UID`、`Namespace`、`Name`、`ResourceVersion`、`pInfo.Attempts`、`event`、`movesFromBackoffQ`、`pInfo` のポインタの値 |
| `k8s.io/kubernetes/pkg/scheduler/backend/queue.(*PriorityQueue).Update` | informer のハンドラー | `oldPod` と `newPod` の UID と `ResourceVersion` |
| `k8s.io/kubernetes/pkg/scheduler/backend/queue.(*activeQueue).unlockedMovePodToInFlight` | ScheduleOne | `pInfo` の UID、`Namespace`、`Name`、`ResourceVersion`、`pInfo.Attempts`（増やす前の値）、`pInfo` のポインタの値 |
| `k8s.io/kubernetes/pkg/scheduler/backend/queue.(*PriorityQueue).AddUnschedulableIfNotPresent` | ScheduleOne、binding cycle | `pInfo` の UID、`ResourceVersion`、`pInfo.Attempts`、`podSchedulingCycle` |
| `k8s.io/kubernetes/pkg/scheduler/backend/queue.(*PriorityQueue).Done` | binding cycle（失敗時は ScheduleOne） | `pod`（UID） |
| `k8s.io/kubernetes/pkg/scheduler/framework/plugins/defaultbinder.DefaultBinder.Bind` | binding cycle | `p` の UID、`Namespace`、`Name`、`ResourceVersion`、`nodeName` |

すべてで goroutine の情報（ID と `GoStatementLoc`）を取る。

### 案A を実機で試す手順

1. kube-scheduler を `DBG=1` でビルドし、Node の模擬（要件の「[実装の前に確かめること](../requirements.md#実装の前に確かめること)」の項目で選ぶ方法）でノードを用意したクラスタを起動する。
2. Delve を kube-scheduler のプロセスに取り付け（`dlv attach` をヘッドレスで動かすか、`dlv trace -p`）、上の表の関数に tracepoint を置く。`DefaultBinder.Bind` は interface 経由で呼ばれるので、値レシーバーの関数とポインタレシーバーの包み関数のどちらで止まるかを確かめる。
3. replicas: 3 の Deployment を送信し、tracepoint の記録を集める。
4. 記録を UID ごとにまとめ、3つの UID それぞれで、受信から binding の POST までがそろうかを確かめる。kube-scheduler のログ（`--v=2` の "Successfully bound pod to node"）とも突き合わせる。
5. 名前だけを変えて5回送信し、毎回同じ形になるかを確かめる。
6. ノードがない状態で送信して Pod をスケジューリングできない状態にし、あとからノードを足す。同じ UID で `Attempts` が増え、resourceVersion が変わっても1本の流れになるかを確かめる。
7. 追跡を外した状態でも同じ送信をし、時間を比べる。

### 案A で計測する値

- 3つの Pod のうち、受信から binding の POST までが1本につながった数と、関連付けられなかった処理の数
- 1つの Pod あたりの tracepoint の到達回数
- 送信から3つ目の binding の POST までの時間（追跡あり・なし、各5回の中央値。`dlv trace --timestamp` の時刻と kube-scheduler のログの時刻で測る）
- kube-scheduler の RSS（追跡あり・なし。`ps` で測る）
- v1.37.0 のソースで、観測する関数の名前と引数名が変わっていないか（`grep -n` で確かめる）

### 案A の結果

未実施

### 案A で計測した値

未実施

## 案B: スケジューリングの各段階の関数を観測する

### 案B の仕組み

scheduling cycle と binding cycle の各段階の関数に tracepoint を置く。各段階の関数は Pod か QueuedPodInfo を引数に受け取るので、どの goroutine でも Pod の UID で結べる。受信は案A と同じ `addPodToSchedulingQueue` で観測する。ScheduleOne の goroutine から binding cycle の goroutine へ移るところは、`runBindingCycle` の引数の assumedPodInfo の UID と、goroutine の `GoStatementLoc`（[schedule_one.go#L147](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L147)）で結ぶ。

### 案B の見込み

- 関連付け: 受信、scheduling cycle の始まり、assume、binding cycle の始まり、bind、binding の POST が、すべて Pod の UID を持つ。3つの Pod それぞれを1本の流れにできる見込みである。
- トレースのステップが、kube-scheduler の公式ドキュメントにある scheduling cycle と binding cycle の区切りに合うので、ソースコードリーディングの道具として読みやすい。
- キューの中の動き（activeQ に入った時刻、backoffQ にいた時間、更新のまとまり）は、入れる側の関数がないと見えない。再試行を並べるには、失敗の処理（`handleSchedulingFailure`）を観測に加える。
- 保守: 観測する関数の多くは scheduler パッケージの中の主要な関数で、キューの作りの変更の影響を受けにくい（推測）。v1.37.0 で同じ名前と引数で使えるかを確かめる。
- OpportunisticBatching により、2つ目以降の Pod は `schedulePod` の中で1つ目と違う関数を通ることがある（[schedule_one.go#L666](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L666)）。同じ形のトレースにするため、tracepoint は `schedulePod` より外側の関数に置き、`schedulePod` の中は折りたたむ関数の流れとして扱う。

### 案B で観測する関数と取り出す値

| 関数 | goroutine | 取り出す引数と式 |
| --- | --- | --- |
| `k8s.io/kubernetes/pkg/scheduler.(*Scheduler).addPodToSchedulingQueue` | informer のハンドラー | `pod` の `ObjectMeta.UID`、`Namespace`、`Name`、`ResourceVersion` |
| `k8s.io/kubernetes/pkg/scheduler.(*Scheduler).scheduleOnePod` | ScheduleOne | `podInfo` の `PodInfo.Pod.ObjectMeta.UID`、`Namespace`、`Name`、`ResourceVersion`、`podInfo.Attempts` |
| `k8s.io/kubernetes/pkg/scheduler.(*Scheduler).schedulingCycle` | ScheduleOne | `podInfo` の UID |
| `k8s.io/kubernetes/pkg/scheduler.(*Scheduler).assume` | ScheduleOne | `assumedPodInfo` の UID、`host` |
| `k8s.io/kubernetes/pkg/scheduler.(*Scheduler).handleSchedulingFailure` | ScheduleOne、binding cycle | `podInfo` の UID、`podInfo.Attempts`、`status` |
| `k8s.io/kubernetes/pkg/scheduler.(*Scheduler).runBindingCycle` | binding cycle | `assumedPodInfo` の UID、`scheduleResult.SuggestedHost` |
| `k8s.io/kubernetes/pkg/scheduler.(*Scheduler).bindingCycle` | binding cycle | `assumedPodInfo` の UID |
| `k8s.io/kubernetes/pkg/scheduler.(*Scheduler).bind` | binding cycle | `assumed` の UID、`targetNode` |
| `k8s.io/kubernetes/pkg/scheduler/framework/plugins/defaultbinder.DefaultBinder.Bind` | binding cycle | `p` の UID、`Namespace`、`Name`、`ResourceVersion`、`nodeName` |

すべてで goroutine の情報（ID と `GoStatementLoc`）を取る。

### 案B を実機で試す手順

案A の手順と同じ流れで、置く tracepoint を上の表の関数に替える。加えて次を確かめる。

1. `runBindingCycle` で取った goroutine の `GoStatementLoc` が schedule_one.go の147行目を指すか、`StartLoc` が何を指すか。
2. 3つの binding cycle の goroutine が並行に動いたとき、ほかの Pod のステップと混ざらずに UID ごとに分かれるか。
3. 2つ目以降の Pod でも、観測した関数の並びが1つ目と同じになるか。

### 案B で計測する値

案A と同じ項目を測る。

### 案B の結果

未実施

### 案B で計測した値

未実施

## 選んだ案と理由

下調べの時点での見立てとして、案B を軸にし、受信と再試行の箇所に案A の関数（`moveToActiveQ`、`Update`、`AddUnschedulableIfNotPresent`）を足す組み合わせを第一候補にする。実機で試して計測した値で最終的に選ぶ。

- どちらの案も、関連付けの値には Pod の UID を使う。UID は受信から binding の POST まで変わらず、どの goroutine でも引数から読める。resourceVersion は kube-controller-manager の Pod の POST と結ぶ値として、受信のステップで記録する。
- 案B の関数は、binding cycle の goroutine の中まで Pod を引数に受け取るので、binding の POST まで UID で直接つながる。トレースのステップが scheduling cycle と binding cycle の区切りに合い、記事でソースを読む順にも合う。
- 案A だけでは binding の POST に届かず、終わりの点として `DefaultBinder.Bind` を足す必要がある。取り出しの観測が非公開の `unlockedMovePodToInFlight` に頼るので、参照先のバージョンが変わったときの保守の手間が増える見込みである。
- 一方で、キューの中での更新のまとまりと再試行は案A の入れる側の関数でしか見えない。要件の「workqueue で複数のイベントが1回の処理にまとまったとき」の表示を kube-scheduler でも同じように出すため、入れる側の関数は加える。
- goroutine の ID は、binding cycle の goroutine の中で同じ Pod の処理をまとめるのに使い、Pod ごとの関連付けの根拠には UID を使う。
- tracepoint の数は組み合わせると1つの Pod あたり10前後になる。Delve の tracepoint は到達のたびにプロセスを止めるので、追跡の負荷（要件の「[実装の前に確かめること](../requirements.md#実装の前に確かめること)」の項目）の計測で数を減らす必要が出たら、`schedulingCycle` と `bindingCycle` を外し、`scheduleOnePod`、`assume`、`runBindingCycle`、`DefaultBinder.Bind` を残す。
