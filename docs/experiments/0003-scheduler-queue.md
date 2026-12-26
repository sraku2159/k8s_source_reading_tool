# 0003 kube-scheduler 独自のキューでの関連付け

- 関係する Issue: #4
- 状態: 実機で試した（2026-12-06）。名前だけを変えた送信が同じ形になるかは、受入条件の今の定義ではどの案も満たさなかったので相談し、案B に決めた（2026-12-07）。「同じ形」の定義は、Issue #3 の提案をもとに要件を変える（#65、PR #66。[名前だけを変えた送信の形](#名前だけを変えた送信の形)）
- 試した環境:
  - マシン: Mac の OrbStack のマシン `kaidoku-exp`（Ubuntu 26.04.1 LTS、aarch64、11 CPU、メモリ 16 GB、カーネル 7.2.12-orbstack）。Issue #2 で用意したものを使い回した。
  - Kubernetes: v1.36.0（`ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）を `DBG=1` でビルドしたバイナリ、etcd 3.6.8、Go 1.26.2。コントロールプレーンは `hack/local-up-cluster.sh -O` を `START_MODE=nokubelet,nokubeproxy`、`API_BIND_ADDR=127.0.0.1` で起動した。kube-scheduler は local-up-cluster.sh のデフォルトのとおり leader election なし、`--v=3` で動く（[local-up-cluster.sh#L102](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L102)、[#L1120-L1121](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L1120-L1121)）。
  - Node の模擬: Issue #2 の「Node と Lease を自前で更新する」案の selfsim（[experiments/node-sim/selfsim](../../experiments/node-sim/selfsim/main.go)）。Node は Deployment を送る前に作り、Ready になってから送った。
  - Delve: 1.27.2（`360e7b2181d3da54115aaee4f569954bca95cfe3`。Issue #3 が `~/go/bin/dlv` に入れたもの）。
  - v1.37.0 との比べ: v1.36.0 と v1.37.0 のタグの `pkg/scheduler` のファイルを GitHub から取り、観測する関数の宣言を比べた。v1.37.0 のバイナリは作っていない。
  - 試したコードと手順: [experiments/scheduler-queue/](../../experiments/scheduler-queue/README.md)。結果の数は `experiments/scheduler-queue/results/` にある。集計（`analyze-*.txt`）は `results/` のファイルだけから `analyze.sh` でやり直せる。

要件の「[実装の前に確かめること](../requirements.md#実装の前に確かめること)」のうち、kube-scheduler 独自のキュー（SchedulingQueue）での関連付けを扱う。対象は「[データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)」の replicas: 3 の Deployment を送信する行のうち、「kube-scheduler での受信と binding の POST（3回）」の部分である。

この記録の Kubernetes のソースの根拠は、すべて v1.36.0 のタグを指す。kube-scheduler のキュー（PriorityQueue、activeQ、backoffQ、unschedulablePods）は、v1.36.0 では `pkg/scheduler/backend/queue/` にある。

## 比べる基準

- 要件を満たすか: replicas: 3 の Deployment を送信したとき、3つの Pod それぞれについて、kube-scheduler での受信から binding の POST までが1本の流れとして関連付けられ、根拠の値（Pod の UID など）を示せること。送信したデータに関係する処理だけが並ぶこと。名前だけを変えて5回送信したときに同じ形のトレースになること。
- 計測した値: 1つの Pod あたりの tracepoint の到達回数、送信から3つ目の binding の POST までの時間（追跡あり・なし）、kube-scheduler のメモリ。
- 実装と保守の手間: 観測する関数の数、関数が非公開か公開か、v1.37.0 でも同じ関数名と引数名で使えるか（[拡張性の受入条件](../requirements.md#拡張性の受入条件)の参照先を v1.36.0 と v1.37.0 にする行）。

## 前提にした feature gate のデフォルト値

v1.36.0 のデフォルト値で、Pod 1つの通り道に関係するものを並べる。

| feature gate | デフォルト値と段階 | 通り道への影響 | 根拠 |
| --- | --- | --- | --- |
| SchedulerAsyncAPICalls | false（Beta） | false のときは API の呼び出しを非同期に送る仕組み（APIDispatcher）を作らず、binding の POST は binding cycle の goroutine から直接送る | [kube_features.go#L1935](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1935)、[scheduler.go#L356](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/scheduler.go?plain=1#L356)、[scheduler.go#L437](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/scheduler.go?plain=1#L437) |
| SchedulerQueueingHints | true（GA、デフォルト値に固定） | Pop した Pod を UID で inFlightPods に登録し、Done で外す | [kube_features.go#L1948](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1948)、[active_queue.go#L292](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L292) |
| SchedulerPopFromBackoffQ | true（Beta） | activeQ が空のとき、Pop は backoffQ からも取り出す | [kube_features.go#L1944](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1944)、[active_queue.go#L313](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L313) |
| NominatedNodeNameForExpectation | true（Beta） | binding cycle の初めに PreBindPreFlight を呼ぶ。PreBind で処理する Pod だけ、binding の前に NominatedNodeName を更新する API 呼び出しが増える | [kube_features.go#L1739](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1739)、[schedule_one.go#L411](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L411) |
| OpportunisticBatching | true（Beta） | 同じ形の Pod では、前の Pod の結果をノードの候補（nodeHint）として使う。replicas: 3 の Pod は同じ形なので、2つ目以降の Pod は1つ目と違う関数を通ることがある | [kube_features.go#L1744](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1744)、[schedule_one.go#L660](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L660)、[schedule_one.go#L666](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L666) |
| GenericWorkload、GangScheduling | false（Alpha） | false のときは Pod を1つずつ扱う scheduleOnePod を通る | [kube_features.go#L1474](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1474)、[kube_features.go#L1478](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L1478)、[schedule_one.go#L78](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L78) |

Deployment の Pod は PVC も ResourceClaim も持たないので、PreBindPreFlight は VolumeBinding、DynamicResources とも Skip を返し（[volume_binding.go#L546](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/volumebinding/volume_binding.go?plain=1#L546)、[volume_binding.go#L561](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/volumebinding/volume_binding.go?plain=1#L561)、[dynamicresources.go#L1460](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/dynamicresources/dynamicresources.go?plain=1#L1460)）、kube-scheduler が送る API 呼び出しは binding の POST だけになる見込みである。

## Pod が informer で届いてから binding の POST までの流れ

デフォルトの feature gate で、Pod 1つが kube-scheduler に届いてから binding の POST を送るまでに通る関数を順に並べる。関数名は Delve で指定するときの形（パッケージのパスを除いたもの）で書く。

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
| `go sched.runBindingCycle` | ScheduleOne の goroutine → binding cycle の goroutine（Pod ごとに新しく作る） | Pod の UID、namespace/name、resourceVersion（`DeepCopy` で同じ値をコピーする）、`Spec.NodeName` と `scheduleResult.SuggestedHost`（選んだノード）、`Attempts`。binding cycle の goroutine は Pod ごとに別なので、この goroutine の中では goroutine の ID で同じ Pod の処理をまとめられる | QueuedPodInfo は `DeepCopy` した別のオブジェクト（assumedPodInfo）になり、ポインタの値が変わる（[schedule_one.go#L323](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L323)、[types.go#L663](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/types.go?plain=1#L663)） |
| binding の POST | binding cycle の goroutine → kube-apiserver | Binding の namespace、name、UID（[default_binder.go#L54](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/defaultbinder/default_binder.go?plain=1#L54)）。kube-apiserver 側では `BindingREST.Create` が受け取り、UID を前提条件に使う（[storage.go#L177](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/registry/core/pod/storage/storage.go?plain=1#L177)、[storage.go#L213](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/registry/core/pod/storage/storage.go?plain=1#L213)） | Binding は resourceVersion を持たない。kube-apiserver 側の処理と Audit-ID で結ぶ方法は、kube-apiserver の観測と合わせて決める |
| 再試行（backoffQ、unschedulablePods から activeQ へ） | ScheduleOne の goroutine（`handleSchedulingFailure`）または binding cycle の goroutine（`handleBindingCycleError`）→ キューの定期処理の goroutine（[scheduling_queue.go#L439](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L439)、[scheduling_queue.go#L442](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L442)）や informer のハンドラーの goroutine → ScheduleOne の goroutine | Pod の UID、namespace/name。`Attempts` は試行ごとに増えるので、何回目の試行かを示せる | `handleSchedulingFailure` は informer のキャッシュにある最新の Pod で中身を置き換えるので、resourceVersion が変わる（[schedule_one.go#L1266](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L1266)）。binding に失敗したときは assumedPodInfo（コピー）がキューに戻るので、QueuedPodInfo のポインタも変わる（[schedule_one.go#L535](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L535)） |

まとめると、kube-scheduler の中で受信から binding の POST まで変わらずに使える値は Pod の UID で、namespace/name がそれに次ぐ。resourceVersion は kube-scheduler の外（kube-controller-manager の Pod の POST）と結ぶのに使い、kube-scheduler の中では途中で変わることがある値として扱う。goroutine の ID は、ScheduleOne の goroutine がすべての Pod で共通なので、Pod ごとの関連付けには binding cycle の goroutine の中でだけ使う。

### 同じ Pod が何度もキューに入るとき

- activeQ と backoffQ は `namespace/name` をキーにしたヒープで、同じキーの追加は上書きになる（[scheduling_queue.go#L409](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L409)、[active_queue.go#L108](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L108)）。unschedulablePods は `name_namespace` をキーにした map である（[unschedulable_pods.go#L42](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/unschedulable_pods.go?plain=1#L42)）。
- キューにいる間に Pod の更新が届くと、`(*PriorityQueue).Update` は同じ QueuedPodInfo の中の Pod を置き換える（[scheduling_queue.go#L1125](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1125)）。2つの informer のイベントが1回のスケジューリングにまとまるので、workqueue のときと同じように「まとまった」ことをトレースに表示できる。ただし、要件がまとまりの表示を求めているのは workqueue だけで（[データの追跡とソースコードリーディング](../requirements.md#データの追跡とソースコードリーディング)、[データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)のフェイクの追跡方式の行）、kube-scheduler のキューのまとまりの表示は要件の対象ではない。この記録は、この表示を要件ではなく追加で見られるものとして比べる。
- Pod がスケジューリング中（inFlightPods にいる間）に更新が届くと、キューには入れずにイベントとして記録し、失敗して戻るときの判断に使う（[scheduling_queue.go#L1116](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1116)）。
- resourceVersion が同じ更新は `updatePodInSchedulingQueue` の最初で捨てる（[eventhandlers.go#L284](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L284)）。
- 同じ UID の Pod が inFlightPods に二重に入ろうとすると、エラーとして記録してその Pod を捨てる（[active_queue.go#L288](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L288)）。
- 失敗した Pod は `(*PriorityQueue).AddUnschedulableIfNotPresent` で backoffQ か unschedulablePods に戻り（[scheduling_queue.go#L905](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L905)）、`flushBackoffQCompleted` などで activeQ に移って再び Pop される（[scheduling_queue.go#L968](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L968)）。同じ UID で `Attempts` が増えていくので、試行ごとに分けて並べられる。

## Delve で取れる値

- tracepoint は止めずに続ける breakpoint で、到達したときの引数、goroutine の情報、スタックを取れる。`dlv trace` は正規表現に合う関数すべてに tracepoint を置き、`-p` で動いているプロセスにアタッチできる（[dlv trace](https://github.com/go-delve/delve/blob/master/Documentation/usage/dlv_trace.md)、[CLI のコマンド](https://github.com/go-delve/delve/blob/master/Documentation/cli/README.md)）。
- API の Breakpoint には、tracepoint にする `Tracepoint`、goroutine の情報を取る `Goroutine`、評価する式の `Variables`、引数を読む `LoadArgs` がある。到達したときの BreakpointInfo に goroutine、引数、式の値が入る（[service/api](https://pkg.go.dev/github.com/go-delve/delve/service/api)、v1.27.2 で確認）。
- goroutine の情報は ID、`GoStatementLoc`（その goroutine を作った `go` 文の位置）、`StartLoc`、Labels である。ID はその goroutine 自身のもので、親の goroutine を知るには、`GODEBUG=tracebackancestors=N` で起動して `stack -a` で祖先のスタックを読む（[CLI のコマンド](https://github.com/go-delve/delve/blob/master/Documentation/cli/README.md)、[runtime の GODEBUG](https://pkg.go.dev/runtime)）。
- binding cycle の goroutine は `GoStatementLoc` が schedule_one.go の147行目を指すはずなので、binding cycle の goroutine であることを位置で確かめられる。`StartLoc` はコンパイラが作る包み関数を指すかもしれない（推測。実機で確かめる）。
- `Variables` には `pInfo.PodInfo.Pod.ObjectMeta.UID` のようにフィールドをたどる式を書く。埋め込みフィールドを省いた `pInfo.Pod.UID` の形で読めるかは実機で確かめる。

## 実機で試した方法

4つの案に共通する方法を書く。

- 追跡: `dlv attach <kube-scheduler の PID> --headless --listen=127.0.0.1:2345 --api-version=2 --accept-multiclient` でアタッチし、Issue #3 の tracer（Delve の `service/rpc2` を使う JSON-RPC のクライアント）をコピーしたもので tracepoint を置いた。tracepoint には `Goroutine: true` を付け、引数の値は `Variables` の式で読んだ。止まるたびに、止まった回の番号、goroutine の ID、goroutine の最初の関数、`go` 文の位置、式の値を JSON Lines に書いた。
- 送信: 案ごとに、replicas: 3 の Deployment を5つ1つずつ順に送り（前の送信の3つの Pod に Node が割り当てられてから2秒待つ）、続けて5つを同時に送った。最後に Node を cordon してから1つ送り、3つの Pod が PodScheduled=False になってから uncordon した（再試行）。案ごとに、前の案の Deployment、ReplicaSet、Pod を消してから始めた。Delve をアタッチしない状態（以下「追跡なし」）でも同じように送り、所要時間の基準と案D に使った。
- 関連付けの規則（案A、案B、案C で共通）: 監査ログの Pod の POST のレスポンスの UID と resourceVersion を起点にし、引数から読んだ Pod の UID が同じステップを記録の順に並べた。前後のステップで UID のほかに一致する値（resourceVersion、QueuedPodInfo のポインタ、goroutine の ID）があれば根拠に添えた。根拠の値は、関連付けの先のステップの引数か監査ログから読んだ値を示す。binding の POST は、監査ログの Binding の `metadata.uid` が Pod の UID と一致し、かつ同じトレースに `DefaultBinder.Bind` のステップがあるときに結んだ（[internal/correlate](../../experiments/scheduler-queue/internal/correlate/correlate.go)）。
- 名前の検査: 引数から読んだ Pod の名前を、Pod の POST のレスポンスの名前と比べた。名前は UID と同じオブジェクトから同じ式の前置きで読むので、この検査は関連付けのエラーを見つけられない。名前の検査は Delve の読み取りの整合を見ている。関連付けの確かめは、関連付けに使わなかった観測で行った（[関連付けに使わなかった観測での確認](#関連付けに使わなかった観測での確認)）。
- 形: 名前だけを変えた送信の形は、Deployment 1つ（送信1つ）の3つの Pod のトレースから、3つの定義で数えた（[名前だけを変えた送信の形](#名前だけを変えた送信の形)）。Pod のトレースが3つそろわない送信と、つながっていない Pod がある送信は、そろった送信と別の形として数える。
- 所要時間: 監査ログの時刻（マイクロ秒まで）で、次の2つを測った。
  - 送信から3つ目の binding の POST まで: Deployment の POST を受けた時刻（`requestReceivedTimestamp`）から、その Deployment の Pod の binding の POST の応答を返した時刻（`stageTimestamp`）の最も遅いものまで。
  - kube-scheduler の中の時間: Pod ごとに、kube-controller-manager の Pod の POST の応答を返した時刻から、その Pod の binding の POST を受けた時刻まで。watch の配送と kube-scheduler の処理を含み、kube-apiserver が binding の POST にかけた時間を含まない。watch は応答を返す前に届くことがあるので、追跡なしでは負の値（最小 -1.1 ms）も出た。1 ms より細かい差は読まない。
- メモリ: kube-scheduler と Delve（`dlv`）の RSS を `ps` で測った。
- 実験の全体（クラスタの起動から集計まで）は2回行い、値は「1回目 / 2回目」の形で書く（`results/run1`、`results/run2`）。
- 集計に使う記録: `results/run*/` には、監査ログから抜き出した列（`audit-min.jsonl.gz`。時刻、userAgent、動詞、リソース、名前、応答のコード、UID、ownerReferences の UID、resourceVersion）、送信した Deployment の一覧（`sent-*.tsv`）、kube-scheduler のログから抜き出した列（`schedlog-pods.tsv`）、tracer の記録（`events-*.jsonl.gz`）を置いた（[extract.sh](../../experiments/scheduler-queue/extract.sh)）。`audit-min.jsonl.gz` と `sent-*.tsv` は、レビューのあとで、マシンの中の記録を読むだけで抜き出して足した。クラスタは動かしていない。

### 下調べと実機で食い違った点

- binding cycle の goroutine の最初の関数（Delve の `StartLoc`）は、コンパイラが作る包み関数ではなく `(*Scheduler).runBindingCycle` そのものだった。`go` 文の位置は schedule_one.go の147行目だった（`results/run1/analyze-b.txt` の「tracepoint ごとの goroutine を起こした go 文と最初の関数」）。`go` 文の行は v1.37.0 で141行目に移る（[v1.37.0 schedule_one.go#L141](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/schedule_one.go?plain=1#L141)）ので、binding cycle の goroutine は行ではなく最初の関数で見分けることにした。
- `DefaultBinder.Bind` は値レシーバーの関数 `defaultbinder.DefaultBinder.Bind` で止まった（default_binder.go の51行目。2回の実験の各案で33/33）。
- `pInfo.PodInfo.Pod.ObjectMeta.UID` のように埋め込みフィールドの名前を書く式と、`uintptr(pInfo)` でポインタの値を読む式は、すべての停止で読めた。
- 下調べでは、Pod をスケジューリングできない状態を「Node がない状態で送り、あとから Node を足す」で作る予定だった。kube-scheduler が Node を待つ時間がトレースに入らないよう、Node は Deployment より先に用意して Ready を待つので、Node を cordon してから送り、3つの Pod が PodScheduled=False になってから uncordon した。
- 下調べでは、時間を `dlv trace --timestamp` の時刻と kube-scheduler のログの時刻で測る予定だった。送信と binding の POST を同じ時計で測れるので、監査ログの時刻で測った。kube-scheduler のログは、下調べで書いた `--v=2` ではなく、local-up-cluster.sh のデフォルトの `--v=3` で出した。[案A を実機で試す手順](#案a-を実機で試す手順)と[案A で計測する値](#案a-で計測する値)は、実際に行ったものに直した。
- 再試行で resourceVersion が変わったのは、kube-scheduler 自身が `handleSchedulingFailure` で PodScheduled=False の condition を書き込んだ更新が informer で戻ってきたためである（[schedule_one.go#L1290](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L1290)）。この更新は unschedulablePods にいる Pod に `(*PriorityQueue).Update` で入り、次の取り出しにまとまった。
- 再試行の Pod が activeQ を経ずに backoffQ から直接取り出されると、`moveToActiveQ` を通らずに `unlockedMovePodToInFlight` に届いた（SchedulerPopFromBackoffQ、[active_queue.go#L336](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L336)）。2回目の実験の3つの再試行の Pod はすべてこれで（`qUnschedulable > qDone > qUpdate > qPop`）、1回目の実験の3つは `moveToActiveQ` を通った（`results/run*/analyze-a.txt` の「再試行の Pod」）。backoffQ に入るところは、どの案でも観測していない。
- 最初の実行では、実験の手順のエラーで3つの問題が起きた。どれも直してから、`results/` の2回を取り直した。
  - 前の案の Pod を残したまま次の案を始めたため、4つ目の案で selfsim の Node の Pod の上限（110、[selfsim/main.go#L79](../../experiments/node-sim/selfsim/main.go#L79)）に達し、Pod が「Too many pods」でスケジューリングできなくなった。
  - 前の案の Pod を消すときに、ReplicaSet を残したまま Pod を強制的に消したため、ReplicaSet controller が Pod を作り直し、次の案の記録に混ざった。Deployment と ReplicaSet を orphan で先に消すようにした。
  - 5つを同時に送るときに、送信の一覧のファイルへ5つの kubectl が同時に書き、行が混ざった。送信ごとのファイルに書いてから一覧にまとめるようにした。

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
2. Delve を kube-scheduler のプロセスにアタッチ（`dlv attach` をヘッドレスで動かす）、tracer から上の表の関数に tracepoint を置く。`DefaultBinder.Bind` は interface 経由で呼ばれるので、値レシーバーの関数とポインタレシーバーの包み関数のどちらで止まるかを確かめる。
3. replicas: 3 の Deployment を送信し、tracepoint の記録を集める。
4. 記録を UID ごとにまとめ、3つの UID それぞれで、受信から binding の POST までがそろうかを確かめる。kube-scheduler のログ（`--v=3`）の Pod ごとの "Attempting to schedule pod" と "Attempting to bind pod to node" の行の数とも突き合わせる。
5. 名前だけを変えて5回送信し、毎回同じ形になるかを確かめる。
6. Node を cordon してから送信して Pod をスケジューリングできない状態にし、3つの Pod が PodScheduled=False になってから uncordon する。同じ UID で `Attempts` が増え、resourceVersion が変わっても1本の流れになるかを確かめる。
7. 追跡を外した状態でも同じ送信をし、時間を比べる。

### 案A で計測する値

- 3つの Pod のうち、受信から binding の POST までが1本につながった数と、関連付けられなかった処理の数
- 1つの Pod あたりの tracepoint の到達回数
- 送信から3つ目の binding の POST までの時間と、Pod ごとの kube-scheduler の中の時間（追跡あり・なし、各5回の中央値。監査ログの時刻で測る。[実機で試した方法](#実機で試した方法)）
- kube-scheduler の RSS（追跡あり・なし。`ps` で測る）
- v1.37.0 のソースで、観測する関数の名前と引数名が変わっていないか（`grep -n` で確かめる）

### 案A の結果

試した内容: [tracepoints/a.json](../../experiments/scheduler-queue/tracepoints/a.json) の7つの関数に tracepoint を置いた。上の表のとおりで、`Add` は置かず、受信は `addPodToSchedulingQueue` で観測した。

結果:

- 2回の実験の33個の Pod（順に送った15、同時に送った15、再試行の3）のすべてで、Pod の POST から、受信、キューへの出し入れ、binding cycle、binding の POST までが1本につながった（`results/run1/analyze-a.txt`、`results/run2/analyze-a.txt`）。Pod ごとの試行と binding の POST を送った数は、33/33 で kube-scheduler のログと一致した（[関連付けに使わなかった観測での確認](#関連付けに使わなかった観測での確認)）。名前が Pod と違うステップと、送信した Pod の UID を持たないイベントは、どちらも0だったが、この2つは仕組みの上で0になる値である。
- 根拠の値は、受信が「UID と resourceVersion」（kube-controller-manager の Pod の POST のレスポンスと一致）、取り出しが「UID と QueuedPodInfo のポインタ」（入れたときの `uintptr(pInfo)` と一致）、binding cycle の中が「UID と goroutine」、binding の POST が「UID（Binding の metadata.uid）」だった。1つ目の送信の例は次のとおり（`results/run2/analyze-a.txt`。左の数字はイベントの番号、g の後ろは goroutine の ID。ほかの Pod のイベントが間に入るので番号は飛ぶ）。

  ```text
  Pod の POST -> 1 recvPod(g458)                UID と resourceVersion           118d1343-09d2-4dc3-b3ec-70a7bf668b3f 735
  1 recvPod(g458) -> 2 qMoveToActive(g458)      UID                              118d1343-09d2-4dc3-b3ec-70a7bf668b3f
  2 qMoveToActive(g458) -> 3 qPop(g581)         UID と QueuedPodInfo のポインタ  118d1343-09d2-4dc3-b3ec-70a7bf668b3f 115594133435728
  3 qPop(g581) -> 8 qDone(g850)                 UID                              118d1343-09d2-4dc3-b3ec-70a7bf668b3f
  8 qDone(g850) -> 10 binderBind(g850)          UID と goroutine                 118d1343-09d2-4dc3-b3ec-70a7bf668b3f 850
  10 binderBind(g850) -> binding の POST        UID（Binding の metadata.uid）   118d1343-09d2-4dc3-b3ec-70a7bf668b3f
  ```

- 名前だけを変えた5回の送信は、受入条件の定義（Deployment ごとのステップの種類の並び）では同じ形にならなかった（同じ形になった送信は最大で 1/5、2/5 / 1/5、1/5）。Pod ごとの並び（`Pod の POST > recvPod > qMoveToActive > qPop > qDone > binderBind > binding の POST`）は、どの Pod でも同じだった。違ったのは Pod どうしのステップの順序である（[名前だけを変えた送信の形](#名前だけを変えた送信の形)）。
- 再試行では、同じ UID のまま resourceVersion が1〜2回変わり、`Attempts` が増えても1本につながった（6つの Pod のすべてで）。取り出しごとに、キューにいる間の更新（`qUpdate`）が1つずつまとまったことを数えられた（`results/run*/analyze-a.txt` の「再試行の Pod」の「取り出しごとの置き換わり=[0 1]」など）。
- scheduling cycle の中（ノードの選択と assume）はステップに並ばない。`qPop` と `qDone` の間がそれにあたる。
- v1.37.0 では、7つの関数のうち3つが変わる（[v1.37.0 で観測する関数](#v1370-で観測する関数)）。

### 案A で計測した値

| 値 | 1回目 / 2回目 |
| --- | --- |
| 受信から binding の POST までがつながった Pod | 33/33 / 33/33 |
| Pod ごとの試行と binding の POST を送った数がログと一致した Pod | 33/33 / 33/33 |
| 名前が Pod と違うステップ、送信した Pod の UID を持たないイベント（どちらも仕組みの上で0になる） | 0、0 / 0、0 |
| 1つの Pod あたりの tracepoint の到達回数（順、同時） | 5 / 5（すべての Pod で同じ） |
| 1つの Pod あたりの tracepoint の到達回数（再試行） | 10 / 9〜13 |
| 名前だけを変えた5回で同じ形になった送信の数の最大（受入条件の定義。順の5回、同時の5回） | 1/5、2/5 / 1/5、1/5 |
| 同（Pod ごとの並びの組 / 提案の定義） | 5/5、5/5 / 5/5、5/5（どちらの定義でも同じ） |
| tracepoint を置くのにかかった時間 | 0.49 秒 / 0.66 秒 |
| Delve をアタッチしていたあいだに止まった回数と、記録したイベントの数 | 148回、180 / 143回、181 |
| kube-scheduler の中の時間の中央値（順に送った15の Pod） | 23.5 ms / 21.9 ms（追跡なしは 1.7 ms / 1.1 ms） |
| kube-scheduler の中の時間の中央値（同時に送った15の Pod） | 175.1 ms / 99.4 ms（追跡なしは 19.4 ms / 5.3 ms） |
| 送信から3つ目の binding の POST までの中央値（順の5回） | 54.9 ms / 58.1 ms（追跡なしは 31.1 ms / 36.0 ms） |
| 送信から3つ目の binding の POST までの中央値（同時の5回） | 269.9 ms / 156.9 ms（追跡なしは 851.0 ms / 51.5 ms） |
| Delve（`dlv`）の RSS | 393 MiB / 353 MiB |
| kube-scheduler の RSS（アタッチする前 → 送信のあと） | 76.8 → 78.2 MiB / 77.4 → 78.6 MiB |

値は `results/run1/`、`results/run2/` の `analyze-a.txt`、`analyze-none.txt`、`metrics-a.txt`、`metrics-none.txt` から読んだ。追跡なしの1回目の同時に送ったときの 851.0 ms は、kube-apiserver が binding の POST の応答に約 340 ms かかったためで（`results/run1/audit-min.jsonl.gz` の `noneb1` の3つの binding の POST は、受信が 13:18:11.882〜11.907、応答が 13:18:12.249〜12.252）、kube-scheduler の中の時間（19.4 ms）には表れていない。kube-scheduler の RSS は、追跡なしでも同じ程度（74.1 → 76.7 MiB / 72.8 → 77.0 MiB）増えたので、Delve による増え方は測れる大きさではなかった。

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

試した内容: [tracepoints/b.json](../../experiments/scheduler-queue/tracepoints/b.json) の9つの関数に tracepoint を置いた。

結果:

- 2回の実験の33個の Pod のすべてで、受信から binding の POST までが1本につながった（`results/run*/analyze-b.txt`）。Pod ごとの試行と binding の POST を送った数は、33/33 で kube-scheduler のログと一致した。名前が Pod と違うステップと、送信した Pod の UID を持たないイベントは、どちらも0だった（仕組みの上で0になる値）。
- 根拠の値は、受信が「UID と resourceVersion」、ScheduleOne の goroutine の中（`scheduleOnePod`、`schedulingCycle`、`assume`）と binding cycle の goroutine への移り（`assume` → `runBindingCycle`）が「UID」、binding cycle の中（`runBindingCycle` → `bindingCycle` → `bind` → `DefaultBinder.Bind`）が「UID と goroutine」、binding の POST が「UID（Binding の metadata.uid）」だった。
- binding cycle の goroutine は Pod ごとに別で（goroutine の ID は33種類）、どの Pod でも binding cycle のステップが1つの goroutine にそろった（33/33）。同時に送った15の Pod の binding cycle が並行に動いても、ほかの Pod のステップは混ざらなかった。binding cycle のステップの `runtime.curg.parentGoid` は、すべてその Pod をスケジューリングした ScheduleOne の goroutine の ID と一致した（各回 132/132。`results/run*/analyze-b.txt` の「参考の値（関連付けの確認ではない）」）。ScheduleOne の goroutine は全 Pod で1つなので、この一致は Pod を区別しない。binding cycle の goroutine が ScheduleOne の goroutine から起きたことを示す。
- ScheduleOne の goroutine、informer のハンドラの goroutine は、どちらも全 Pod で1つだった（`analyze-b.txt` の「tracepoint ごとの goroutine の ID の種類」で `scheduleOnePod=1`、`recvPod=1`）。goroutine の ID では Pod を区別できず、UID が要る。
- 名前だけを変えた5回の送信は、受入条件の定義では同じ形にならなかった（同じ形になった送信は最大で 1/5、1/5 / 1/5、1/5）。Pod ごとの並び（`Pod の POST > recvPod > scheduleOnePod > schedulingCycle > assume > runBindingCycle > bindingCycle > schedBind > binderBind > binding の POST`）は、2つ目以降の Pod でも1つ目と同じだった。OpportunisticBatching で `schedulePod` の中が変わっても、それより外側の関数の並びは変わらなかった。違ったのは、ある Pod の binding cycle と次の Pod の scheduling cycle の順序である（[名前だけを変えた送信の形](#名前だけを変えた送信の形)）。
- 再試行では、`schedulingFailure` を挟んで `scheduleOnePod` が2〜3回並び、1本につながった。キューにいる間の更新は観測していないので、取り出しにまとまった更新の数は分からない（「取り出しごとの置き換わり=[0 0]」）。
- v1.37.0 では、9つの関数のどれも、名前と引数が変わらない（[v1.37.0 で観測する関数](#v1370-で観測する関数)）。

### 案B で計測した値

| 値 | 1回目 / 2回目 |
| --- | --- |
| 受信から binding の POST までがつながった Pod | 33/33 / 33/33 |
| Pod ごとの試行と binding の POST を送った数がログと一致した Pod | 33/33 / 33/33 |
| 名前が Pod と違うステップ、送信した Pod の UID を持たないイベント（どちらも仕組みの上で0になる） | 0、0 / 0、0 |
| 1つの Pod あたりの tracepoint の到達回数（順、同時） | 8 / 8（すべての Pod で同じ） |
| 1つの Pod あたりの tracepoint の到達回数（再試行） | 11〜14 / 11〜14 |
| 名前だけを変えた5回で同じ形になった送信の数の最大（受入条件の定義。順の5回、同時の5回） | 1/5、1/5 / 1/5、1/5 |
| 同（Pod ごとの並びの組 / 提案の定義） | 5/5、5/5 / 5/5、5/5（どちらの定義でも同じ） |
| binding cycle のステップが1つの goroutine にそろった Pod | 33/33 / 33/33 |
| binding cycle のステップの parentGoid が ScheduleOne の goroutine と一致 | 132/132 / 132/132 |
| tracepoint を置くのにかかった時間 | 0.52 秒 / 0.68 秒 |
| Delve をアタッチしていたあいだに止まった回数と、記録したイベントの数 | 197回、276 / 196回、276 |
| kube-scheduler の中の時間の中央値（順に送った15の Pod） | 25.7 ms / 23.3 ms（追跡なしは 1.7 ms / 1.1 ms） |
| kube-scheduler の中の時間の中央値（同時に送った15の Pod） | 85.6 ms / 134.4 ms（追跡なしは 19.4 ms / 5.3 ms） |
| 送信から3つ目の binding の POST までの中央値（順の5回） | 57.4 ms / 53.8 ms（追跡なしは 31.1 ms / 36.0 ms） |
| 送信から3つ目の binding の POST までの中央値（同時の5回） | 115.6 ms / 168.7 ms（追跡なしは 851.0 ms / 51.5 ms） |
| Delve（`dlv`）の RSS | 405 MiB / 397 MiB |
| kube-scheduler の RSS（アタッチする前 → 送信のあと） | 78.9 → 79.4 MiB / 78.9 → 79.6 MiB |

値は `results/run1/`、`results/run2/` の `analyze-b.txt`、`metrics-b.txt`、`analyze-none.txt` から読んだ。

## 案C: 案B にキューに入れる関数を足す

### 案C の仕組み

下調べの「選んだ案と理由」で第一候補にした組み合わせを試した。案B の9つの関数に、案A の `moveToActiveQ`、`Update`、`AddUnschedulableIfNotPresent` を足す（[tracepoints/c.json](../../experiments/scheduler-queue/tracepoints/c.json)。12の関数）。関連付けの規則は案A、案B と同じである。キューの中の動き（activeQ に入った、unschedulablePods に戻った、キューにいる間に中身が置き換わった）を、スケジューリングの各段階と同じトレースに並べられるかを確かめる。

### 案C の結果

- 2回の実験の33個の Pod のすべてで1本につながった（`results/run*/analyze-c.txt`）。Pod ごとの試行と binding の POST を送った数は、33/33 で kube-scheduler のログと一致した。binding cycle のステップは33/33で1つの goroutine にそろった。名前が Pod と違うステップと、送信した Pod の UID を持たないイベントは0だった（仕組みの上で0になる値）。
- 名前だけを変えた5回の送信は、受入条件の定義では同じ形にならなかった（同じ形になった送信は最大で 1/5、1/5 / 1/5、2/5）。Pod ごとの並び（案B の並びの `recvPod` の後ろに `qMoveToActive` が入ったもの）は、どの Pod でも同じだった。
- 再試行では、`schedulingFailure > qUnschedulable > qUpdate > scheduleOnePod` の並びで、unschedulablePods に戻ったことと、戻っている間の更新が次の取り出しにまとまったこと（「取り出しごとの置き換わり=[0 1 1]」など）を、スケジューリングの段階と同じトレースに並べられた。
- v1.37.0 では、12の関数のうち2つ（`moveToActiveQ`、`AddUnschedulableIfNotPresent`）が変わる。

### 案C で計測した値

| 値 | 1回目 / 2回目 |
| --- | --- |
| 受信から binding の POST までがつながった Pod | 33/33 / 33/33 |
| Pod ごとの試行と binding の POST を送った数がログと一致した Pod | 33/33 / 33/33 |
| 名前が Pod と違うステップ、送信した Pod の UID を持たないイベント（どちらも仕組みの上で0になる） | 0、0 / 0、0 |
| 1つの Pod あたりの tracepoint の到達回数（順、同時） | 9 / 9（すべての Pod で同じ） |
| 1つの Pod あたりの tracepoint の到達回数（再試行） | 14〜19 / 14〜19 |
| 名前だけを変えた5回で同じ形になった送信の数の最大（受入条件の定義。順の5回、同時の5回） | 1/5、1/5 / 1/5、2/5 |
| 同（Pod ごとの並びの組 / 提案の定義） | 5/5、5/5 / 5/5、5/5（どちらの定義でも同じ） |
| binding cycle のステップの parentGoid が ScheduleOne の goroutine と一致 | 132/132 / 132/132 |
| tracepoint を置くのにかかった時間 | 0.77 秒 / 0.86 秒 |
| Delve をアタッチしていたあいだに止まった回数と、記録したイベントの数 | 213回、317 / 226回、317 |
| kube-scheduler の中の時間の中央値（順に送った15の Pod） | 30.3 ms / 31.9 ms（追跡なしは 1.7 ms / 1.1 ms） |
| kube-scheduler の中の時間の中央値（同時に送った15の Pod） | 221.8 ms / 248.6 ms（追跡なしは 19.4 ms / 5.3 ms） |
| 送信から3つ目の binding の POST までの中央値（順の5回） | 61.7 ms / 62.1 ms（追跡なしは 31.1 ms / 36.0 ms） |
| 送信から3つ目の binding の POST までの中央値（同時の5回） | 249.6 ms / 352.4 ms（追跡なしは 851.0 ms / 51.5 ms） |
| Delve（`dlv`）の RSS | 399 MiB / 404 MiB |
| kube-scheduler の RSS（アタッチする前 → 送信のあと） | 79.4 → 79.1 MiB / 79.6 → 78.4 MiB |

値は `results/run1/`、`results/run2/` の `analyze-c.txt`、`metrics-c.txt`、`analyze-none.txt` から読んだ。

## 案D: kube-scheduler のログの namespace/name で関連付ける

### 案D の仕組み

追跡の負荷がない比べの基準として、Delve を使わない方法を試した。kube-scheduler は `--v=3` で、Pod の受信、スケジューリングの開始、bind の開始、bind の成功を `pod="namespace/name"` 付きでログに出す（[eventhandlers.go#L214](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L214)、[schedule_one.go#L123](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L123)、[default_binder.go#L69](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/defaultbinder/default_binder.go?plain=1#L69)、[schedule_one.go#L481](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L481)）。監査ログの Pod の POST と binding の POST を、ログの行と namespace/name で結ぶ。追跡なしの回の kube-scheduler のログを使った。

### 案D の結果

- 受信から binding の POST までは、2回の実験の33個の Pod のすべてでつながった（`results/run*/analyze-none.txt`）。名前で結ぶので、根拠の値は namespace/name だけで、UID も resourceVersion も示せない。
- 名前だけを変えた5回の送信は、案A〜C と同じ定義で数えた。受入条件の定義では、順に送った5回も同時に送った5回も5種類 / 5種類の形になった。Pod ごとの並びの組でも、順に送った5回で4種類 / 5種類、同時に送った5回で3種類 / 3種類になった。binding cycle の goroutine が出す「Successfully bound pod to node」と、informer のハンドラの goroutine が出す「Add event for scheduled pod」の行の順が、Pod ごとに入れ替わったためである（`results/run1/schedlog-pods.tsv`）。提案の定義では5/5 / 5/5 で同じ形になり、要るステップの数も送信で決まる数と一致した。
- ログに出るのは kube-scheduler が書いたメッセージだけで、関数の引数、スタック、goroutine は分からない。要件の「スタックトレースが表示され、そのステップの関数の引数とローカル変数が見られる」行は満たせない。
- 追跡の負荷はない。時間は上の「追跡なし」の値そのものである。

### 案D で計測した値

| 値 | 1回目 / 2回目 |
| --- | --- |
| 受信から binding の POST までがつながった Pod | 33/33 / 33/33 |
| 1つの Pod あたりのログの行（順、同時） | 7 / 7 |
| 名前だけを変えた5回の形の種類（受入条件の定義。順の5回、同時の5回） | 5、5 / 5、5 |
| 同（Pod ごとの並びの組） | 4、3 / 5、3 |
| 同（提案の定義） | 1、1 / 1、1 |
| 送信から3つ目の binding の POST までの中央値（順の5回、同時の5回） | 31.1 ms、851.0 ms / 36.0 ms、51.5 ms |

## 名前だけを変えた送信の形

受入条件の言葉「同じ形のトレース」は、コンポーネントとステップの種類の並びが一致するトレースで、トレースは送信1つにつき1つである（[受入条件で使う言葉](../requirements.md#受入条件で使う言葉)）。この実験は Pod ごとにトレースを組み立てたので、Deployment 1つの3つの Pod のトレースを合わせて、次の3つの定義で数えた（[internal/correlate/shape.go](../../experiments/scheduler-queue/internal/correlate/shape.go)）。

- 受入条件の定義: Deployment 1つのステップの種類（kube-apiserver か kube-scheduler かと、ステップの名前）を観測した順に並べ、並びが一致するかを比べる。tracepoint のステップは tracer の記録の順、ログのステップはログの行の順に並べる。監査ログのステップは、Delve とログの時刻と比べられない（tracer の時刻は停止を受け取った時刻で、案C の2回目の1つの Pod では、Pod の POST の応答の時刻が最初の tracepoint の時刻より後だった。`results/run2/audit-min.jsonl.gz` と `events-c.jsonl.gz` の時刻を比べた）ので、Pod の POST はその Pod の最初のステップの直前に、binding の POST はそれを送ったステップの直後に置いた。このため、Pod の POST どうしの順序の揺れはこの並びに入らない。Pod の番号（初めて現れた順）を付けて比べても、種類の数は変わらなかった。
- Pod ごとの並びの組（参考）: Pod ごとの並びを3つ集め、Pod どうしの間の順序は比べない。この記録の前のバージョンはこの定義で数えていた。
- 提案の定義: Issue #3 が提案した定義（[#3 の提案](https://github.com/sraku2159/k8s_source_reading_tool/pull/40)、[Issue #3](https://github.com/sraku2159/k8s_source_reading_tool/issues/3)。要るステップの種類ごとの数で比べ、名前だけを変えた送信で数が揺れる処理だけを「1回以上」にまとめ、要るステップの数が送信で決まる数と一致するかを組み合わせる）を kube-scheduler に合わせたもの。kube-scheduler のステップはどれも1つの Pod のものなので、数は Deployment 全体ではなく Pod ごとに数え、3つの Pod の数え方の組を比べる。Pod ごとに数えるので、1つの Pod だけステップが欠けた送信も別の形になる。名前だけを変えた送信（順の5回と同時の5回）では、どの Pod でも、どの種類も数が変わらなかった（案A〜C の1つの Pod あたりの tracepoint の到達回数はすべての Pod で同じで、案D のメッセージごとの行の数もすべての送信で同じだった）。#3 の方針（名前だけを変えた送信で数が変わらない種類はまとめない）に従い、「1回以上」にまとめる種類は置かず、どの種類も数まで比べる。要るステップ（Pod の POST、受信、binding の POST を送ったステップ、binding の POST）は、それぞれ送信で決まる数（3）とちょうど一致するかを別に確かめる。
- スケジューリングの再試行: 試行の回数は Node の状態と、キューに戻ってから取り出されるまでの時刻で変わるので、提案の定義では形の違いとして現れる。Node を cordon した再試行の送信では、3つの Pod の試行の回数が Pod ごとに違った回がある（3回、2回、2回。1回目の案A だけは3つとも2回だった。`results/run*/analyze-*.txt` の「再試行の Pod」と、案D は `results/run*/schedlog-pods.tsv` の「Attempting to schedule pod」の行）。名前だけを変えた送信どうしでは、再試行は起きなかった。

結果は次のとおり（同じ形になった送信の数の最大。`results/run*/analyze-*.txt` の「Deployment ごとのトレースの形」）。どの案でも、2回の実験の22の送信（順、同時、再試行）のすべてでトレースがそろい、要るステップの数が送信で決まる数と一致した。

| 定義 | 案A | 案B | 案C | 案D |
| --- | --- | --- | --- | --- |
| 受入条件の定義（順の5回、同時の5回） | 1/5、2/5 / 1/5、1/5 | 1/5、1/5 / 1/5、1/5 | 1/5、1/5 / 1/5、2/5 | 1/5、1/5 / 1/5、1/5 |
| Pod ごとの並びの組 | 5/5、5/5 / 5/5、5/5 | 5/5、5/5 / 5/5、5/5 | 5/5、5/5 / 5/5、5/5 | 2/5、2/5 / 1/5、3/5 |
| 提案の定義 | 5/5、5/5 / 5/5、5/5 | 5/5、5/5 / 5/5、5/5 | 5/5、5/5 / 5/5、5/5 | 5/5、5/5 / 5/5、5/5 |

受入条件の定義で形がそろわなかったのは、関連付けの方法ではなく、kube-scheduler が3つの Pod を並行に処理するためである。ScheduleOne の goroutine は、ある Pod の binding cycle の goroutine を起こすとすぐに次の Pod の Pop に戻る（[schedule_one.go#L147](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L147)）。このため、前の Pod の binding cycle と次の Pod の scheduling cycle のステップの順序が送信ごとに変わる。たとえば `results/run1/events-b.jsonl.gz` の最初の送信（seq 1〜24）では、2つ目の Pod の `scheduleOnePod`（Delve の停止 6）のあとに、1つ目の Pod の `runBindingCycle`（停止 7）が来た。1つ目の Pod を最後まで進めてから2つ目の Pod に移る順なら、この2つは逆になる。Pod の POST を受け取る順序も、ReplicaSet controller の Pod の作成が並行なので変わる。前に Node が割り当てられるのを待ってから送った「順の5回」でも、1つの送信の3つの Pod の間では同じことが起きた。どの案の観測でも、同じ処理を観測する限り並びは揺れる。

同じ回の Delve の停止の中の前後は分からない。受入条件の定義の並びは、tracer の記録の順（seq）をそのまま使った。2つ以上の Pod のステップを含む停止は、Deployment ごとに数えて足すと、順の5回と同時の5回で、案A が 9、4 / 9、5 回、案B が 19、18 / 26、16 回、案C が 30、20 / 31、10 回あった（`analyze-*.txt` の「2つ以上の Pod のステップを含む Delve の停止」）。この揺れを除くため、tracepoint のステップを停止の番号の順に並べ、同じ停止の中を種類の名前の順に並べ直した並びでも数えた（`SequenceByStop`）。同じ形になった送信は、最大で 1/5〜2/5 のままだった（案A 1/5、1/5 / 1/5、1/5、案B 1/5、1/5 / 1/5、1/5、案C 1/5、1/5 / 1/5、2/5。案D はログの行の順なので変わらない）。並びの揺れは、停止をまたいだ順序の違いで起きている。

このため、受入条件の今の定義では、どの案も「名前だけを変えた Deployment を5回送信する」の行を満たさない。Issue #3 も Deployment と ReplicaSet の controller で同じ結論になり、定義の変更を提案している。この記録でも、提案の定義（Pod ごとに数える変更を加えたもの）で、案A〜D のすべてが 5/5 になった。提案の定義と Pod ごとの並びの組の両方で 5/5 になったのは案A〜C で、案D はログの行の順が Pod ごとに入れ替わるので、Pod ごとの並びの組ではそろわなかった。要件の変更はこの実験では行わず、別の Issue で判断する。

単体テストでは、受入条件の定義が、Pod どうしの順序だけが違う送信を別の形にし（`TestFiveSendsWithOneDifferentOrder`）、提案の定義が、再試行の回数が違う送信と binderBind の数が違う送信を別の形にする（`TestCountsCompareEveryKind`）こと、停止の番号で並べ直した並びが、同じ停止の中の順序だけが違う送信を同じ形に、停止をまたいだ順序が違う送信を別の形にする（`TestSequenceByStopIgnoresOrderInsideOneStop`）こと、同じ停止の中を Pod のトレースの並びではなく種類の名前の順に並べる（`TestSequenceByStopOrdersInsideOneStopByKind`）ことを確かめた。Pod のトレースが足りない送信、受信の tracepoint がない送信、tracepoint のイベントがない送信は、どの定義でも、そろった送信と別の形になる（`TestMissingTraceMakesAnotherShape`）。

## 関連付けに使わなかった観測での確認

記録の数のうち、次の2つは仕組みの上で0になるので、関連付けが正しいことの裏付けにはならない。

- 名前が Pod と違うステップ: 名前は UID と同じオブジェクトから同じ式の前置きで読むので、UID で選んだステップの名前は、Delve が正しく読めていれば必ず Pod の名前と一致する。名前の検査は Delve の読み取りの整合を見ている。
- 送信した Pod の UID を持たないイベント（関係のない処理）: この環境では、kube-scheduler がスケジューリングするのは送信した Pod だけで、leader election もない（[local-up-cluster.sh#L102](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L102)）。ほかの Pod のスケジューリングもリースの更新も起きないので、ほかの処理で tracepoint に止まることがない。また、UID を持つイベントは UID のトレースにしか入らないので、この数はトレースに入った関係のない処理の数ではない。

代わりに、関連付けに使わなかった値で次を確かめた（`results/run*/analyze-{a,b,c}.txt` の「関連付けに使わなかった観測での確認」。値は1回目 / 2回目）。

| 確認 | 案A | 案B | 案C |
| --- | --- | --- | --- |
| Pod ごとのスケジューリングの試行（`scheduleOnePod`、なければ `qPop`）と binding の POST を送った数（`binderBind`）が、kube-scheduler のログの名前でまとめた「Attempting to schedule pod」「Attempting to bind pod to node」の行の数と一致した Pod | 33/33 / 33/33 | 33/33 / 33/33 | 33/33 / 33/33 |
| binding cycle のステップが1つの goroutine にそろった Pod（goroutine の ID は関連付けに使ったが、Pod のまとめには使っていない。ほかの Pod の binding cycle のステップが入れば、その Pod の goroutine が2つになる） | 33/33 / 33/33 | 33/33 / 33/33 | 33/33 / 33/33 |

ログとの比べは、UID でまとめた tracepoint の数と、名前でまとめたログの行の数を比べる。UID の読み違いでステップがほかの Pod に入れば、両方の Pod で数が食い違う。再試行の Pod は試行の回数が Pod ごとに違う回がある（3回、2回、2回）ので、その回では、試行のステップがほかの Pod に入ったことをこの比べで見分けられる。1回目の案A は3つの Pod がどれも2回だったので、この比べでは見分けられない。ただし、同じ数のステップが2つの Pod の間で入れ替わった場合は見つけられない。単体テストでは、ステップがほかの Pod に入ると両方の Pod で数が食い違うこと（`TestCompareWithLogFindsStepsOnAnotherPod`）を確かめた。

次の2つは、関連付けのエラーを見つけられないので、関連付けの確認ではない参考の値として書く（`results/run*/analyze-{a,b,c}.txt` の「参考の値（関連付けの確認ではない）」）。

- UID を使わずに数えた binding cycle の goroutine（最初の関数が `runBindingCycle`）の数と、送信した Pod の binding の POST の数: 案A〜C のすべてで 33、33 / 33、33。binding cycle が Pod ごとに1つの goroutine で動いたことを示すが、どのステップをどの Pod に結んだかには関わらない。
- binding cycle のステップの `parentGoid` が、その Pod をスケジューリングした goroutine の ID と一致した数: 案A 66/66 / 66/66、案B と案C 132/132 / 132/132。ScheduleOne の goroutine は全 Pod で1つなので、ステップをほかの Pod に結んでも一致する。binding cycle の goroutine が ScheduleOne の goroutine から起きたことを示す。

関係のない処理が混ざらないことは、この環境では確かめられない。次の2つは、クラスタで測り直しが要るので行っていない（[未実施の項目](#未実施の項目)）。

- 送信した Pod と同時に、ほかの Pod（別の名前空間の Pod など）がスケジューリングされる送信。
- kube-scheduler を leader election ありで動かし、リースの更新が起きる中での送信。

## v1.37.0 で観測する関数

v1.36.0 と v1.37.0 のタグのソースで、各案が観測する関数の宣言を比べた（スクリプトで宣言の行を抜き出し、文字列で比べた）。

| 関数 | 案 | 公開か | v1.36.0 | v1.37.0 |
| --- | --- | --- | --- | --- |
| `(*Scheduler).addPodToSchedulingQueue(pod)` | A、B、C | 非公開 | [eventhandlers.go#L210](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L210) | 同じ（[#L238](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/eventhandlers.go?plain=1#L238)） |
| `(*PriorityQueue).moveToActiveQ` | A、C | 非公開 | 引数 `pInfo *framework.QueuedPodInfo`（[scheduling_queue.go#L672](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L672)） | 引数が `entity framework.QueuedEntityInfo`（interface）に変わり、`strategy` が増える（[#L811](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L811)、[types.go#L538](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/framework/types.go?plain=1#L538)） |
| `(*PriorityQueue).Update(ctx, oldPod, newPod)` | A、C | 公開 | [scheduling_queue.go#L1094](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1094) | 同じ（[#L1353](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1353)） |
| `(*activeQueue).unlockedMovePodToInFlight(pInfo)` | A | 非公開 | [active_queue.go#L281](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L281) | なくなり、`unlockedMoveEntityToInFlight(logger, entity framework.QueuedEntityInfo)` になる（[active_queue.go#L268](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/backend/queue/active_queue.go?plain=1#L268)） |
| `(*PriorityQueue).AddUnschedulableIfNotPresent` | A、C | 公開 | [scheduling_queue.go#L905](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L905) | `AddUnschedulablePodIfNotPresent` に名前が変わる。引数は同じ（[#L1073](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1073)） |
| `(*PriorityQueue).Done(pod types.UID)` | A | 公開 | [scheduling_queue.go#L1051](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1051) | 同じ（[#L1341](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L1341)） |
| `DefaultBinder.Bind(ctx, state, p, nodeName)` | A、B、C | 公開 | [default_binder.go#L51](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/defaultbinder/default_binder.go?plain=1#L51) | 同じ（[#L52](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/framework/plugins/defaultbinder/default_binder.go?plain=1#L52)） |
| `(*Scheduler).scheduleOnePod(ctx, podInfo)` | B、C | 非公開 | [schedule_one.go#L99](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L99) | 同じ（[#L93](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/schedule_one.go?plain=1#L93)） |
| `(*Scheduler).schedulingCycle` | B、C | 非公開 | [schedule_one.go#L175](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L175) | 同じ（[#L169](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/schedule_one.go?plain=1#L169)） |
| `(*Scheduler).assume(logger, state, assumedPodInfo, host)` | B、C | 非公開 | [schedule_one.go#L1108](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L1108) | 同じ（[#L1060](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/schedule_one.go?plain=1#L1060)） |
| `(*Scheduler).handleSchedulingFailure` | B、C | 非公開 | [schedule_one.go#L1200](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L1200) | 同じ（[#L1152](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/schedule_one.go?plain=1#L1152)） |
| `(*Scheduler).runBindingCycle` | B、C | 非公開 | [schedule_one.go#L151](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L151) | 同じ（[#L145](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/schedule_one.go?plain=1#L145)） |
| `(*Scheduler).bindingCycle` | B、C | 非公開 | [schedule_one.go#L397](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L397) | 同じ（[#L399](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/schedule_one.go?plain=1#L399)） |
| `(*Scheduler).bind(ctx, schedFramework, assumed, targetNode, state)` | B、C | 非公開 | [schedule_one.go#L1148](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L1148) | 同じ（[#L1100](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/schedule_one.go?plain=1#L1100)） |

まとめると、v1.37.0 で変わる関数は案A で7つのうち3つ、案B で9つのうち0、案C で12のうち2つである。

関数の宣言のほかに、すべての案で次の1か所が変わる。`QueuedPodInfo` の `Attempts` は、v1.36.0 では `QueuedPodInfo` のフィールドで（[types.go#L562](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/types.go?plain=1#L562)）、v1.37.0 では埋め込みの `QueueingParams` に移る（[types.go#L698](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/framework/types.go?plain=1#L698)、[#L574](https://github.com/kubernetes/kubernetes/blob/v1.37.0/pkg/scheduler/framework/types.go?plain=1#L574)）。`pInfo.Attempts` の式が v1.37.0 でもそのまま読めるかは確かめていない。Pod の UID を読む式（`<引数>.PodInfo.Pod.ObjectMeta.UID`）は、`PodInfo` の埋め込みが変わらないので、案B の関数ではそのまま使える見込みである。

v1.37.0 で案A、案C のキューの関数を使うには、interface の引数 `entity` から Pod を読む必要がある。v1.36.0 のバイナリで、interface の引数を Delve 1.27.2 で読めるかを試した（[tracepoints/iface.json](../../experiments/scheduler-queue/tracepoints/iface.json)。式ごとの値と回数は `results/probe-iface/values.tsv`）。

- メソッドを持つ interface（`runBindingCycle` の `schedFramework framework.Framework`、`state fwk.CycleState`）は、33回のすべてで読め、Delve は具象型（`*runtime.frameworkImpl`、`*framework.CycleState`）を示した（`results/probe-iface/values.tsv` には、値の代わりに Delve が示した型を残した）。interface を通したフィールドの式 `schedFramework.profileName` も、33回のすべてで `default-scheduler` を返した。ただし Delve は式の名前を `data.profileName` として返したので、tracer は式の名前ではなく置いた順で値を結び付ける必要がある。
- 空の interface（`addPod` の `obj interface{}`）は、33回のうち31回で `error loading module data: read out of bounds` になり、2回だけ読めた（Issue #3 と同じ現象）。
- 型アサーションの式は、`obj.(*"k8s.io/api/core/v1".Pod)` が構文のエラー、`obj.(*v1.Pod)` が「no type entry found」で、どちらも読めなかった。

このことから、v1.37.0 の `entity` は、interface を通したフィールドの式（`entity.PodInfo.Pod.ObjectMeta.UID`）で読める見込みがある（推測。v1.37.0 のバイナリでは試していない）。`entity` の具象型が Pod のグループ（`QueuedPodGroupInfo`）のときはこの式が使えない。

## 選んだ案と理由

どの案も、受入条件の「名前だけを変えた Deployment を5回送信する」の行を、今の定義では満たさなかった（[名前だけを変えた送信の形](#名前だけを変えた送信の形)）。原因は kube-scheduler が Pod を並行に処理することで、どの案の観測でも同じである。このため、次の選択を、形の定義の変更（Issue #3 の提案に、Pod ごとに数える変更を加えたもの）と合わせて相談した。相談の結果、案B に決めた（2026-12-07）。形の定義は、Issue #3 の提案をもとに要件を変える（#65、PR #66）。要件の定義はステップの順序を比べないので、Pod どうしの順序の入れ替わりはこの定義で吸収される。

案B（スケジューリングの各段階の関数）を、kube-scheduler の観測する関数のデフォルトにする。キューの中の動きを見たいときは、案C で足した3つの関数（`moveToActiveQ`、`Update`、`AddUnschedulableIfNotPresent`）を、参照先のバージョンごとの追加の定義として足す。関連付けの規則はどの案でも同じで、Pod の UID で結び、受信では resourceVersion、binding cycle の中では goroutine の ID を根拠に添える。

比べた結果は次のとおり（値は2回の実験の中央値の範囲。詳しくは各案の「計測した値」）。

| 基準 | 案A（キュー） | 案B（各段階） | 案C（B にキューを足す） | 案D（ログ） |
| --- | --- | --- | --- | --- |
| 受信から binding の POST まで1本につながった Pod | 33/33 | 33/33 | 33/33 | 33/33 |
| 根拠の値 | UID、resourceVersion、ポインタ、goroutine | UID、resourceVersion、goroutine | UID、resourceVersion、goroutine | namespace/name |
| 名前だけを変えた5回で同じ形（受入条件の定義） | 満たさない（4〜5種類） | 満たさない（5種類） | 満たさない（4〜5種類） | 満たさない（5種類） |
| 同（提案の定義と要るステップの数） | 満たす | 満たす | 満たす | 満たす |
| 同（Pod ごとの並びの組） | 満たす | 満たす | 満たす | 満たさない（3〜5種類） |
| ログと試行の数が一致した Pod | 33/33 | 33/33 | 33/33 | （ログそのもの） |
| 関数の引数とスタックを見られる | 見られる | 見られる | 見られる | 見られない |
| ステップに並ぶもの | キューの出し入れ。scheduling cycle の中は並ばない | scheduling cycle と binding cycle の段階。キューの中は並ばない | 両方 | kube-scheduler のログのメッセージ |
| 1つの Pod あたりの tracepoint の到達回数 | 5 | 8 | 9 | 0 |
| kube-scheduler の中の時間（順に送ったとき） | 21.9〜23.5 ms | 23.3〜25.7 ms | 30.3〜31.9 ms | 1.1〜1.7 ms |
| kube-scheduler の中の時間（同時に15の Pod） | 99.4〜175.1 ms | 85.6〜134.4 ms | 221.8〜248.6 ms | 5.3〜19.4 ms |
| Delve の RSS | 353〜393 MiB | 397〜405 MiB | 399〜404 MiB | なし |
| 観測する関数の数 | 7 | 9 | 12 | 0 |
| v1.37.0 で変わる関数 | 3（2つは interface の引数になる） | 0 | 2 | なし（ログのメッセージは比べていない） |

理由:

- 要件を満たすか: 案A、案B、案C は、受信から binding の POST までを33/33でつなぎ、関連付けに使わなかったログとの比べでも33/33で一致した。名前だけを変えた送信は、受入条件の今の定義ではどの案も同じ形にならず、提案の定義ではどの案も同じ形になったので、この行では案を見分けられない。関係のない処理が混ざらないことは、この環境では確かめられなかった（[関連付けに使わなかった観測での確認](#関連付けに使わなかった観測での確認)）。案D は名前でしか結べず、Pod ごとの並びもそろわず、引数とスタックを見られないので、要件を満たさない。
- 計測した値: 案A、案B、案C の差は、Delve の停止の回数の差である。順に送ったときの kube-scheduler の中の時間は、案B が案A より 2.2 ms / 1.4 ms 長く、案C は案B より 4.6 ms / 8.6 ms 長い。追跡なしと比べると、どの案でも Pod 1つあたり約 20〜30 ms 増える。同時に送ったときは2回の実験の間のばらつきが大きく、案A と案B の順は入れ替わったが、案C はどちらの回でも最も長かった。Delve の RSS はどの案も約 400 MiB で、案による差は小さい。
- 実装と保守の手間: 案B の関数は v1.37.0 でも名前と引数が変わらない。案A は3つの関数が変わり、そのうち2つは Pod を interface の引数で受けるので、式の書き方も変わる（[v1.37.0 で観測する関数](#v1370-で観測する関数)）。要件の「参照先を v1.36.0 と v1.37.0 にして、それぞれで受入条件を実行する」行を満たすには、案B をデフォルトにするのが手間が少ない。
- 案B のステップは、kube-scheduler の scheduling cycle と binding cycle の区切りに合い、ソースを読む順にも合う。
- キューの中の動き（unschedulablePods に戻ったこと、キューにいる間の更新が次の取り出しにまとまったこと）は、案A と案C の関数でしか見えない。要件の受入条件には kube-scheduler のキューのまとまりを表示する行はない（workqueue のまとまりの行は、フェイクの追跡方式で確かめる）。そこでデフォルトには入れず、要件の「新しい観測箇所と関連付けのルールを定義だけで追加」の形で、バージョンごとの定義として足せるようにする。
- Issue #3 の結論（UID、resourceVersion、キーで関連付け、goroutine の ID は1回の呼び出しの中と子 goroutine の結び付けに使う）は、kube-scheduler でもそのまま成り立った。Pod の区別には UID が要り（ScheduleOne の goroutine と informer のハンドラの goroutine は全 Pod で1つ）、goroutine の ID は binding cycle の goroutine の中のステップをまとめるのと、`parentGoid` で ScheduleOne の goroutine の子であることを示すのに使える（案B、案C で各回 132/132 で一致）。

残る点:

- 追跡の負荷（要件の「[実装の前に確かめること](../requirements.md#実装の前に確かめること)」の項目）の計測で tracepoint の数を減らす必要が出たら、案B から `schedulingCycle` と `bindingCycle` を外す（それぞれ `scheduleOnePod`、`runBindingCycle` と同じ goroutine で直後に呼ばれ、新しい根拠の値を加えない）。
- v1.37.0 のバイナリでの確認（`Attempts` の式、interface の引数を通したフィールドの式）は、参照先に v1.37.0 を加えるときに行う。
- tracer は、Delve が返す式の名前ではなく、置いた式の順で値を結び付けるように直す（interface を通したフィールドの式で名前が変わるため）。

## 未実施の項目

次の項目は、クラスタでの測り直しが要るので、この実験では行っていない（レビューへの対応のとき、マシンのクラスタはほかの実験が使っていた）。

- 送信した Pod と同時に、ほかの Pod がスケジューリングされる送信で、トレースに関係のない処理が混ざらないかを確かめる。
- kube-scheduler を leader election ありで動かし、リースの更新が起きる中で送信する。
- 監査ログの時刻と Delve の時刻を合わせる方法（たとえば tracer が停止を受け取った時刻ではなく、kube-scheduler の中の時刻を読む）を試し、Pod の POST どうしの順序も受入条件の定義の並びに入れる。
- 同じ数のステップが2つの Pod の間で入れ替わるエラーを見つける別の観測（たとえば、ログの行の時刻と tracepoint の時刻を1つずつ突き合わせる）。
- interface の引数を読んだ値（`results/probe-iface/values.tsv`）は、Delve が示した型だけを残した。値そのものを残すには、tracer で値を読み直す。
