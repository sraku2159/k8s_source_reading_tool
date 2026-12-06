# 0002 goroutine による関連付けが Deployment と ReplicaSet の controller で成り立つか

- 関係する Issue: #3
- 状態: 下調べ済み（実機での試行待ち）
- 試した環境: 下調べはソースコードと公式ドキュメントを読むことだけで行った。Kubernetes は v1.36.0（コミット `ecf6dece`）、Go は v1.36.0 の `.go-version` にある 1.26.2、Delve は GitHub の master のドキュメント（2026-12-06 に参照）。実機での試行は未実施。

## 比べる基準

- 要件を満たすか: 「[データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)」のうち、次の行を満たせるかで判断する。
  - replicas: 3 の Deployment を送信すると、kube-controller-manager での受信と処理、ReplicaSet の POST、Pod の POST（3回）が1つのトレースにつながる。
  - 各関連付けに、根拠になった値の種類と値が表示される。
  - リースの更新などの関係のない処理がトレースに混ざらない。
  - 名前だけを変えた Deployment を5回送ると、5回とも同じ形のトレースになる。
  - workqueue で複数のイベントが1回の処理にまとまったことを表示できる。
- 計測した値: 関連付けられたステップの数と割合、誤って関連付けられたステップの数、追跡の有無での処理時間の差。
- 実装と保守の手間: 観測する関数の数、Kubernetes のバージョンが変わったときに直す箇所の数、eBPF に切り替えたときにも同じ方法が使えるか。

## Deployment を1つ作ったときの goroutine の流れ

以下の permalink の行番号は、手元の v1.36.0 のリポジトリで `grep -n` と目視で確かめた。

### 前提になる構成

- kube-controller-manager の controller は、共有の informer factory から informer を受け取る。ReplicaSet の informer は Deployment controller と ReplicaSet controller の両方が使う（[apps.go#L110](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/apps.go?plain=1#L110)、[apps.go#L137](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/apps.go?plain=1#L137)）。
- informer は factory が goroutine を1つ起こして動かす（[informers/factory.go#L176-L177](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/informers/factory.go?plain=1#L176-L177)、[controllermanager.go#L284](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L284)）。
- v1.36.0 の informer は DeltaFIFO ではなく RealFIFO を使う。client-go の feature gate の `InOrderInformers` が v1.36 で GA になり、既定で有効に固定されているためである（[features/known_features.go#L127-L130](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/features/known_features.go?plain=1#L127-L130)、[tools/cache/controller.go#L847-L866](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L847-L866)）。`InOrderInformersBatchProcess` も既定で有効なので、取り出しは `PopBatch` を通る（[known_features.go#L131-L133](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/features/known_features.go?plain=1#L131-L133)、[controller.go#L236-L249](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L236-L249)）。
- worker の数は、Deployment controller と ReplicaSet controller のどちらも既定で5つ（[deployment/config/v1alpha1/defaults.go#L33-L34](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/config/v1alpha1/defaults.go?plain=1#L33-L34)、[replicaset/config/v1alpha1/defaults.go#L33-L34](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/config/v1alpha1/defaults.go?plain=1#L33-L34)）。
- 下の流れに出てくる goroutine は、slowStartBatch の子 goroutine と HTTP/2 の書き込みの goroutine を除いて、どれも長く生きる。1つの goroutine が多くのイベントやキーを順に処理する。

### Deployment controller での流れ

1. watch のデコード（goroutine: `StreamWatcher.receive`。watch を張り直すたびに作られる）。kube-apiserver から届いた Deployment の ADDED を decode し、channel に送る（[apimachinery/pkg/watch/streamwatcher.go#L85](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/watch/streamwatcher.go?plain=1#L85)、[#L109-L114](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/watch/streamwatcher.go?plain=1#L109-L114)、[#L139-L142](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/watch/streamwatcher.go?plain=1#L139-L142)）。
2. Reflector（goroutine: Reflector。informer ごとに1つ。[controller.go#L205](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L205) で起動）。`handleAnyWatch` が `ResultChan` からイベントを受け取り、resourceVersion を読み、RealFIFO に `Add` する（[reflector.go#L1006](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/reflector.go?plain=1#L1006)、[#L1036-L1039](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/reflector.go?plain=1#L1036-L1039)、[the_real_fifo.go#L337](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/the_real_fifo.go?plain=1#L337)）。
3. informer の本体（goroutine: factory が起こした informer の goroutine。[shared_informer.go#L782](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L782) から [controller.go#L207](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L207) の `processLoop` に入る）。`PopBatch` で取り出し（[the_real_fifo.go#L486-L498](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/the_real_fifo.go?plain=1#L486-L498)）、`processDeltas` か `processDeltasInBatch` が indexer を更新して `sharedIndexInformer.OnAdd` を呼ぶ（[controller.go#L649](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L649)、[#L722](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L722)、[#L749-L751](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L749-L751)、[shared_informer.go#L961-L965](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L961-L965)）。`distribute` が登録された listener ごとに `add` を呼び、通知を `addCh` に送る（[shared_informer.go#L1094-L1117](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1094-L1117)、[#L1289-L1293](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1289-L1293)）。
4. 通知の受け渡し（goroutine: `processorListener.pop`。handler の登録ごとに1つ。[shared_informer.go#L1134-L1136](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1134-L1136) で起動）。`addCh` から受け取り、溜まった通知を順に `nextCh` に渡す（[shared_informer.go#L1296-L1327](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1296-L1327)）。
5. ハンドラと enqueue（goroutine: `processorListener.run`。handler の登録ごとに1つ）。`handler.OnAdd` から、`NewDeploymentController` で登録した AddFunc を経て `addDeployment` が呼ばれる。`enqueue` が `controller.KeyFunc` で `namespace/name` のキーを作り、`queue.Add` する（[shared_informer.go#L1356-L1360](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1356-L1360)、[deployment_controller.go#L123-L126](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L123-L126)、[#L201-L204](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L201-L204)、[#L414-L421](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L414-L421)、[controller_utils.go#L110](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L110)）。workqueue は、まだ取り出されていない同じキーの `Add` を1つにまとめる（[workqueue/queue.go#L227-L250](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L227-L250)）。
6. worker の取り出しと sync（goroutine: Deployment controller の worker。既定で5つ。[deployment_controller.go#L193-L197](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L193-L197) で起動）。`processNextWorkItem` が `queue.Get` でキーを取り出し、`syncDeployment(ctx, key)` を呼ぶ（[deployment_controller.go#L496-L508](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L496-L508)、[queue.go#L265-L282](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L265-L282)）。`syncDeployment` はイベントのオブジェクトを受け取らず、キーで lister から最新の Deployment を読む（[deployment_controller.go#L589](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L589)、[#L603](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L603)、[#L614](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L614)）。
7. ReplicaSet の POST（goroutine: 6 と同じ worker）。新しい Deployment では `rolloutRolling` から `getAllReplicaSetsAndSyncRevision(ctx, d, rsList, true)` を経て `getNewReplicaSet` に入る（[deployment_controller.go#L676](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L676)、[rolling.go#L31-L32](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/rolling.go?plain=1#L31-L32)、[sync.go#L128](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L128)）。OwnerReferences に Deployment を入れた ReplicaSet を組み立て、`ReplicaSets(d.Namespace).Create(ctx, &newRS, ...)` で POST する（[sync.go#L204-L209](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L204-L209)、[sync.go#L232](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L232)）。続けて Deployment の status を更新する（[sync.go#L297](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L297)）。HTTP のリクエストは型付きのクライアントから `rest.Request.Do` を経て `client.Do` まで worker の goroutine で進む（[gentype/type.go#L205-L207](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/gentype/type.go?plain=1#L205-L207)、[rest/request.go#L1129-L1137](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/rest/request.go?plain=1#L1129-L1137)、[rest/request.go#L1088](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/rest/request.go?plain=1#L1088)）。その下の HTTP/2 の層では、リクエストの書き込みが別の goroutine に移る（[vendor/golang.org/x/net/http2/transport.go#L1333](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/golang.org/x/net/http2/transport.go?plain=1#L1333)）。
8. sync の終わり（goroutine: 6 と同じ worker）。`processNextWorkItem` が `queue.Done` を呼ぶ。処理中に同じキーが `Add` されていれば、`Done` がこの worker の goroutine でキーを積み直す（[deployment_controller.go#L506](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L506)、[queue.go#L289-L298](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L289-L298)）。
9. 作った ReplicaSet の ADDED と、status の更新による Deployment の MODIFIED が、それぞれ 1〜5 と同じ経路で戻ってくる。ReplicaSet の ADDED は Deployment controller 側では `addReplicaSet` が受け、OwnerReferences から Deployment を引いてそのキーを enqueue する（[deployment_controller.go#L233-L249](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L233-L249)、[#L476-L491](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L476-L491)）。このため同じ Deployment の `syncDeployment` は1回の送信で複数回走る。

### ReplicaSet controller での流れ

1. ReplicaSet の ADDED は、Deployment の場合の 1〜4 と同じ goroutine の構成で届く。ReplicaSet の informer は2つの controller が共有しているので、3 の `distribute` で Deployment controller 用と ReplicaSet controller 用の listener に分かれる。
2. ハンドラと enqueue（goroutine: ReplicaSet controller 用の `processorListener.run`）。`addRS` から `enqueueRS` がキーを作って `queue.Add` する（[replica_set.go#L223-L226](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L223-L226)、[#L387-L390](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L387-L390)、[#L367-L374](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L367-L374)）。
3. worker の取り出しと sync（goroutine: ReplicaSet controller の worker。既定で5つ。[replica_set.go#L298-L302](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L298-L302) で起動）。`processNextWorkItem` が `syncReplicaSet(ctx, key)` を呼ぶ（[replica_set.go#L627-L634](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L627-L634)、[#L755](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L755)）。lister から ReplicaSet を読み、expectations を確かめ、`manageReplicas` に入る（[replica_set.go#L778](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L778)、[#L789](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L789)、[#L819](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L819)）。`ExpectCreations` で作る数を記録し、`slowStartBatch` を呼ぶ（[replica_set.go#L667](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L667)、[#L677-L678](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L677-L678)）。
4. Pod の POST（goroutine: `slowStartBatch` が Pod 1つにつき1つ起こす子 goroutine）。`slowStartBatch` はバッチの大きさを1から倍にしていき、バッチの中の呼び出しを `go func()` で並行に走らせる（[replica_set.go#L887-L911](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L887-L911)、[controller_utils.go#L87](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L87)）。replicas: 3 なら、子 goroutine が1つ、続いて2つ作られる。子 goroutine は `CreatePods` から `GetPodFromTemplate` で GenerateName と OwnerReferences（ReplicaSet）を付けた Pod を組み立て、`createPods` で `Pods(namespace).Create(ctx, pod, ...)` を呼ぶ（[controller_utils.go#L540-L555](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L540-L555)、[#L575-L586](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L575-L586)、[#L596](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L596)）。POST が成功すると、同じ子 goroutine で `OnWrite` が呼ばれ、ReplicaSet の名前と UID、作られた Pod の resourceVersion が `consistencyStore.WroteAt` に渡る（[controller_utils.go#L605-L606](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L605-L606)、[replica_set.go#L169-L181](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L169-L181)）。`OnWrite` が設定されるのは feature gate の `StaleControllerConsistencyReplicaSet` が有効なときで、v1.36 では既定で有効になっている（[pkg/features/kube_features.go#L2007-L2008](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L2007-L2008)、[replica_set.go#L164-L169](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L164-L169)）。
5. sync の終わり（goroutine: 3 と同じ worker）。worker は `wg.Wait` で子 goroutine の終わりを待ち、ReplicaSet の status を更新してから `queue.Done` を呼ぶ（[replica_set.go#L902](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L902)、[#L827-L838](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L827-L838)、[#L632](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L632)）。
6. 作った Pod の ADDED が Pod の informer から ReplicaSet controller 用の listener に届き、`addPod` が `CreationObserved` を呼んで ReplicaSet のキーを `queue.Add` する（[replica_set.go#L251-L253](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L251-L253)、[#L463-L485](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L463-L485)）。このキーで `syncReplicaSet` がもう一度走る。

### worker に渡る ctx と、リクエストに付く値

- worker に渡る ctx は、`RunControllers` が全 controller に渡す1つの ctx である。`controller.Run(ctx)` から `dc.Run(ctx, workers)`、`wait.UntilWithContext(ctx, dc.worker, ...)` を経て、同じ ctx がそのまま `processNextWorkItem`、`syncDeployment`、`Create` に渡る（[controllermanager.go#L757](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L757)、[#L777](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L777)、[apps.go#L145-L146](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/apps.go?plain=1#L145-L146)、[deployment_controller.go#L194-L196](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L194-L196)、[apimachinery/pkg/util/wait/backoff.go#L255](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/util/wait/backoff.go?plain=1#L255)、[deployment_controller.go#L508](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L508)、[sync.go#L232](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L232)）。Pod の POST も、`manageReplicas` が受け取った worker の ctx を子 goroutine の関数が捕まえて使う（[replica_set.go#L678](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L678)）。`context.TODO` は使っていない。
- Audit-ID は kube-apiserver がリクエストごとに作る。リクエストのヘッダに Audit-ID がなければ新しく作り、レスポンスのヘッダで返す（[apiserver/pkg/endpoints/filters/audit_init.go#L44-L47](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/endpoints/filters/audit_init.go?plain=1#L44-L47)、[#L59-L60](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/endpoints/filters/audit_init.go?plain=1#L59-L60)）。client-go の `rest` と `transport` のパッケージを `grep` で "Audit" を探したところ、該当はなかった。つまり、kubectl の POST の Audit-ID が kube-controller-manager の POST に引き継がれることはなく、kube-controller-manager の POST はそれぞれ別の Audit-ID を受け取る。
- `cmd/kube-controller-manager` を `grep` で "tracing"、"otel" を探したところ、該当はなかった。kube-controller-manager のクライアントは W3C の trace のヘッダを付けないと見ている（推測。実機でリクエストのヘッダを見て確かめる）。
- リクエストに付く User-Agent には controller の名前が入る（[apps.go#L129](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/apps.go?plain=1#L129)、[controller-manager/pkg/clientbuilder/client_builder.go#L45-L47](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/controller-manager/pkg/clientbuilder/client_builder.go?plain=1#L45-L47)、[rest/config.go#L626-L628](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/rest/config.go?plain=1#L626-L628)）。kube-apiserver 側で、どの controller の POST かを見分けるのに使える。

## goroutine が切り替わる箇所と越えて使える値

| 切り替わる箇所 | 送る側の goroutine | 受ける側の goroutine | 受け渡しの手段 | 越えて使える値 | 根拠 |
| --- | --- | --- | --- | --- | --- |
| kube-apiserver から kube-controller-manager へ | kube-apiserver の watch の処理 | `StreamWatcher.receive` | HTTP/2 の watch のストリーム | オブジェクトの UID、resourceVersion、namespace と名前 | [streamwatcher.go#L109-L114](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/watch/streamwatcher.go?plain=1#L109-L114) |
| watch のデコードから Reflector へ | `StreamWatcher.receive` | Reflector | channel（`sw.result`） | 同じオブジェクトのポインタ、resourceVersion、UID | [streamwatcher.go#L139-L142](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/watch/streamwatcher.go?plain=1#L139-L142)、[reflector.go#L1006](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/reflector.go?plain=1#L1006) |
| Reflector から informer の本体へ | Reflector | informer の本体（`processLoop`） | RealFIFO（ロックと条件変数） | 同じオブジェクトのポインタ、キー、resourceVersion、UID | [the_real_fifo.go#L337](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/the_real_fifo.go?plain=1#L337)、[#L486-L498](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/the_real_fifo.go?plain=1#L486-L498) |
| informer の本体から listener へ | informer の本体 | `processorListener.pop`、続いて `processorListener.run` | channel（`addCh`、`nextCh`）。listener ごとに分かれる | 同じオブジェクトのポインタ、resourceVersion、UID | [shared_informer.go#L1106-L1117](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1106-L1117)、[#L1296-L1327](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1296-L1327) |
| ハンドラから worker へ | `processorListener.run` | worker | workqueue | キー（`namespace/name`）だけ。worker は lister から読み直すので、オブジェクトと resourceVersion は受け渡されない | [deployment_controller.go#L414-L421](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L414-L421)、[#L603](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L603)、[queue.go#L227-L282](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L227-L282) |
| 遅らせた enqueue とリトライ | `AddAfter`、`AddRateLimited` を呼んだ goroutine | workqueue の `waitingLoop` が `Add` する | 遅延キューのヒープ | キー | [delaying_queue.go#L157](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/delaying_queue.go?plain=1#L157)、[#L249-L259](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/delaying_queue.go?plain=1#L249-L259)、[#L305](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/delaying_queue.go?plain=1#L305) |
| 処理中に足されたキーの積み直し | worker（`Done`） | worker（次の `Get`。別の worker のこともある） | workqueue | キー | [queue.go#L289-L298](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L289-L298) |
| ReplicaSet controller の worker から Pod の POST へ | ReplicaSet controller の worker | `slowStartBatch` の子 goroutine | `go` 文。関数が `rs` と `ctx` を捕まえる | 子 goroutine の親の goroutine の ID（runtime の `g.parentGoid`）、ReplicaSet の UID（Pod の OwnerReferences） | [replica_set.go#L677-L678](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L677-L678)、[#L895](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L895)、[controller_utils.go#L585-L587](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L585-L587) |
| HTTP のリクエストの書き込み | POST を呼んだ goroutine | HTTP/2 の `cs.doRequest` | `go` 文 | `rest.Request` の層で観測すれば、この切り替わりを越える必要はない | [vendor/golang.org/x/net/http2/transport.go#L1333](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/golang.org/x/net/http2/transport.go?plain=1#L1333) |
| kube-controller-manager から kube-apiserver へ（POST） | worker か子 goroutine | kube-apiserver のリクエストの処理 | HTTP/2 のリクエスト | 作るオブジェクトの OwnerReferences の UID、レスポンスで返る UID と resourceVersion、レスポンスの Audit-ID、User-Agent | [sync.go#L209](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L209)、[audit_init.go#L59-L60](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/endpoints/filters/audit_init.go?plain=1#L59-L60) |

goroutine が切り替わらずに続くのは、次のあいだである。

- `processorListener.run` の中の、1回の `OnAdd`（または `OnUpdate`）の呼び出しから `queue.Add` まで。
- worker の中の、`queue.Get` が返ってから `syncDeployment`（または `syncReplicaSet`）が戻り、`queue.Done` を呼ぶまで。ReplicaSet の POST はこの中に入る。
- `slowStartBatch` の子 goroutine の中の、`CreatePods` から `OnWrite` まで。Pod の POST はこの中に入る。

## 案A: goroutine の ID で関連付ける

### 案A の仕組み

- Delve の tracepoint が止まると、止まったスレッドが動かしている goroutine の ID が `Thread.GoroutineID` で返る。`Breakpoint.Goroutine` を true にすると、`BreakpointInfo.Goroutine` に goroutine の情報が入る。その中には、goroutine を起こした `go` 文の位置の `GoStatementLoc` と、goroutine の最初の関数の位置の `StartLoc` がある（[Delve の service/api/types.go](https://github.com/go-delve/delve/blob/master/service/api/types.go)）。
- `dlv trace` の出力も、各行の先頭に `goroutine(ID):` を付ける（[Delve の pkg/terminal/command.go](https://github.com/go-delve/delve/blob/master/pkg/terminal/command.go) の `printTracepoint`）。
- Delve の式では `runtime.curg` が今の goroutine の `g` 構造体を表す（[Delve の Documentation/cli/expr.md](https://github.com/go-delve/delve/blob/master/Documentation/cli/expr.md)）。Go の runtime の `g` には、その goroutine を作った goroutine の ID を持つ `parentGoid` がある（[runtime/runtime2.go](https://go.dev/src/runtime/runtime2.go)）。`Breakpoint.Variables` に `runtime.curg.parentGoid` を入れれば、tracepoint ごとに親の goroutine の ID を読める見込みである（推測。Delve の API の `Goroutine` には親の ID の項目がないので、式で読む）。
- Go の runtime は goroutine を作るたびに新しい ID を割り当て、`g` の構造体を使い回すときも ID は新しくする（[runtime/proc.go](https://go.dev/src/runtime/proc.go) の `newproc1`）。このため、同じ ID は1つの goroutine だけを指す。
- Delve の eBPF のバックエンドも、イベントごとに goroutine の ID を記録する（[Delve の pkg/proc/internal/ebpf/bpf/trace.bpf.c](https://github.com/go-delve/delve/blob/master/pkg/proc/internal/ebpf/bpf/trace.bpf.c)）。フェーズ2で eBPF に切り替えても、goroutine の ID は同じように取れる。

### 案A で要件を満たす見込み

goroutine の ID だけでは、受入条件の「replicas: 3 の Deployment を送信する」を満たさない見込みである。理由は次のとおり。

- 上の表のとおり、kube-controller-manager の中だけで、watch のデコード、Reflector、informer の本体、listener、worker と、goroutine が5回切り替わる。切り替わりの先は別の goroutine なので、ID が一致しない。
- informer と listener と worker の goroutine は長く生き、多くのオブジェクトを順に処理する。同じ goroutine の ID が付いていても、同じ送信に関係するとは限らない。1回の処理の範囲を、`syncDeployment` の入口と戻りのような観測で区切る必要がある。

一方で、次のことには goroutine の ID がよく効く。

- worker の中の `syncDeployment` から ReplicaSet の POST まで、`syncReplicaSet` から status の更新までを、ほかの worker の処理と混ぜずにまとめられる。worker は既定で5つ並行に動くので、時刻だけでは分けられない処理を goroutine の ID で分けられる。
- `slowStartBatch` の子 goroutine の Pod の POST を、`parentGoid` で ReplicaSet controller の worker の1回の処理に結び付けられる。`GoStatementLoc` が [replica_set.go#L895](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L895) を指すことでも、子 goroutine だと分かる。
- `StartLoc` で、その goroutine が listener の `run` か、worker か、`slowStartBatch` の子かを見分けられる。トレースのステップの種類の表示に使える。

### 案A で観測する関数と取り出す引数

関数名は Delve の表記にする。どの tracepoint でも `Goroutine` を true にし、`Variables` に `runtime.curg.parentGoid` を入れる。

| 関数 | 動く goroutine | 取り出す値 | 使い道 |
| --- | --- | --- | --- |
| `k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).addDeployment` | listener の `run` | goroutine の ID、`obj` | ハンドラの呼び出しの始まり |
| `k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).enqueue` | listener の `run` | goroutine の ID、`deployment` | 同じ goroutine で enqueue まで続くことを確かめる |
| `k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment`（入口と戻り） | worker | goroutine の ID、`key`、戻り値 | worker の1回の処理の範囲を区切る |
| `k8s.io/client-go/rest.(*Request).Do` | worker か子 goroutine | goroutine の ID、`r.verb`、`r.resource`、`r.namespace` | POST が worker の処理の中にあることを確かめる |
| `k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet`（入口と戻り） | worker | goroutine の ID、`key`、戻り値 | worker の1回の処理の範囲を区切る |
| `k8s.io/kubernetes/pkg/controller/replicaset.slowStartBatch.func1`（子 goroutine の関数。名前は Delve の `funcs` で確かめる） | 子 goroutine | goroutine の ID、`runtime.curg.parentGoid`、`GoStatementLoc` | Pod の POST を worker に結び付ける |
| `k8s.io/kubernetes/pkg/controller.RealPodControl.createPods` | 子 goroutine | goroutine の ID、`pod` | Pod の POST の始まり |

### 案A を実機で試す手順

1. `DBG=1` で kube-controller-manager をビルドし、最適化とインライン化を無効にする（[hack/lib/golang.sh#L941-L943](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L941-L943)）。
2. etcd、kube-apiserver、kube-controller-manager を起動する。Pod の POST までを見るので、kube-scheduler と Node は要らない。
3. `dlv attach <kube-controller-manager の PID> --headless --listen=127.0.0.1:<ポート> --api-version=2 --accept-multiclient` で取り付ける。
4. Delve の `funcs` で、上の表の関数名が実際の名前と一致することを確かめる（`slowStartBatch` の中の関数の名前を含む）。
5. JSON-RPC の `CreateBreakpoint` で、上の表の関数に `Tracepoint: true`、`Goroutine: true`、`Variables: ["runtime.curg.parentGoid"]`、`LoadArgs` を付けた tracepoint を置き、`continue` する。手早く確かめるときは `dlv trace -p <PID> '<関数名の正規表現>'` でも goroutine の ID と引数を見られる。
6. replicas: 3 の Deployment を `kubectl create` で送り、tracepoint の通知を時刻とともに JSON Lines で保存する。
7. 名前だけを変えて5回送る。

### 案A で計測する値

- goroutine の ID だけで1つにまとまったステップの数と、受入条件のステップの数に対する割合。
- 子 goroutine の `runtime.curg.parentGoid` が ReplicaSet controller の worker の goroutine の ID と一致した数（期待は3つの Pod の POST のすべて）。
- `runtime.curg.parentGoid` を Delve の式で読めたか。読めたときの1回の tracepoint の停止時間。
- listener の `run` と worker の goroutine の ID が、5回の送信のあいだで同じままか（長く生きることの確認）。
- 追跡を有効にした状態と無効にした状態で、送信から3つ目の Pod の POST までの時間。

### 案A の結果

未実施。

### 案A で計測した値

未実施。

## 案B: ctx をたどる

### 案B の仕組み

- worker の ctx は `RunControllers` が作った1つの ctx で、どの worker、どのキーの処理にも同じ値が渡る（[worker に渡る ctx と、リクエストに付く値](#worker-に渡る-ctx-とリクエストに付く値)）。処理ごとの値（キー、UID、trace の ID など）を ctx に入れるコードは、`processNextWorkItem` から `Create` までの経路にない。
- kube-controller-manager は POST に Audit-ID や trace のヘッダを付けない。kube-apiserver は POST ごとに新しい Audit-ID を作り、レスポンスのヘッダで返す（[audit_init.go#L44-L47](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/endpoints/filters/audit_init.go?plain=1#L44-L47)、[#L59-L60](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/endpoints/filters/audit_init.go?plain=1#L59-L60)）。
- このため ctx をたどってできるのは、次の1つに絞られる。kube-controller-manager の `rest.Request.transformResponse` でレスポンスのヘッダから Audit-ID を読み、kube-apiserver 側で同じ Audit-ID を持つリクエストの処理と結び付けること（[rest/request.go#L1173](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/rest/request.go?plain=1#L1173)）。これは1つの HTTP のリクエストの両端を結ぶもので、厳密には ctx ではなくレスポンスのヘッダを使う。

### 案B で要件を満たす見込み

ctx だけでは、受入条件の関連付けを満たさない見込みである。ctx は処理ごとに作られる値だと考えがちだが、kube-controller-manager の controller では全 worker で同じ値を使い回すので、どの送信の処理かを見分ける手がかりにならない。kubectl の POST の Audit-ID も kube-controller-manager の POST には引き継がれない。

残る使い道は、レスポンスの Audit-ID による、kube-controller-manager の POST と kube-apiserver でのその POST の処理との対応付けである。これは受入条件の「各関連付けに、根拠になった値の種類と値（Audit-ID など）が表示される」の Audit-ID の行に使える。ただし同じ対応は、レスポンスの UID と resourceVersion でも取れる。

### 案B で観測する関数と取り出す引数

| 関数 | 動く goroutine | 取り出す値 | 使い道 |
| --- | --- | --- | --- |
| `k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment` | worker | `ctx`（インターフェースの具象型とポインタの値）、`key` | ctx が処理ごとに変わるかを確かめる |
| `k8s.io/kubernetes/pkg/controller.RealPodControl.createPods` | 子 goroutine | `ctx`、`pod` | 子 goroutine に渡る ctx が worker と同じかを確かめる |
| `k8s.io/client-go/rest.(*Request).transformResponse` | POST を呼んだ goroutine | `resp.Header` の `Audit-Id`、`req.Method`、`req.URL.Path`、`req.Header` | レスポンスの Audit-ID を読む。リクエストに trace のヘッダがないことを確かめる |

### 案B を実機で試す手順

1. 案A の手順の 1〜3 と同じように用意する。
2. 上の表の関数に tracepoint を置く。`transformResponse` は `LoadArgs` の `MaxArrayValues` と `MaxVariableRecurse` を、`http.Header` の map の中身まで読める値にする。
3. replicas: 3 の Deployment を送り、`syncDeployment` と `createPods` の `ctx` の値を、キーごと、worker ごとに比べる。
4. `transformResponse` で読んだ Audit-ID を、kube-apiserver の audit log（`--audit-log-path` を付けて起動する）の `auditID` と突き合わせる。

### 案B で計測する値

- 5回の送信を通して観測した `ctx` のポインタの値の種類の数（期待は1種類）。
- POST のうち、レスポンスの Audit-ID を読めた数と、audit log の `auditID` と一致した数。
- リクエストのヘッダに `traceparent` があった数（期待は0）。
- `transformResponse` の tracepoint 1回の停止時間（ヘッダの map を読む分の負荷）。

### 案B の結果

未実施。

### 案B で計測した値

未実施。

## 案C: オブジェクトの UID と resourceVersion（と workqueue のキー）で関連付ける

### 案C の仕組み

goroutine をまたぐたびに、上の表の「越えて使える値」で次のステップに結び付ける。

- kube-apiserver から kube-controller-manager へ: kubectl の POST のレスポンスと、watch の ADDED のオブジェクトは、同じ UID と resourceVersion を持つ（推測。etcd への書き込みの revision が resourceVersion になるので一致するはずだが、実機で確かめる）。
- informer の中: Reflector からハンドラまでは同じオブジェクトのポインタが渡るので、ハンドラの引数の `obj` の UID と resourceVersion で結び付けられる（[reflector.go#L1036-L1039](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/reflector.go?plain=1#L1036-L1039)、[controller.go#L649](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L649)、[shared_informer.go#L1360](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1360)）。
- ハンドラから worker へ: 渡るのはキーだけなので、「キーが一致し、`Add` のあとで最初の `Get`」という規則で結び付ける。workqueue は同じキーを同時に2つの worker に渡さない（[workqueue/doc.go#L17-L30](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/doc.go?plain=1#L17-L30)、[deployment_controller.go#L494-L495](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L494-L495)）ので、この規則で一意に決まる。
- worker が処理したオブジェクトの版: `syncDeployment` が lister から読んだ Deployment の resourceVersion を、[deployment_controller.go#L614](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L614) の行に置いた tracepoint でローカル変数 `deployment` から読む。2つ以上のイベントの `Add` が1回の `Get` にまとまったときは、処理した resourceVersion がまとまったイベントのうち最後のものになる。これで受入条件の「workqueue で複数のイベントが1回の処理にまとまったことを表示」を満たせる。
- Deployment から ReplicaSet へ: ReplicaSet の OwnerReferences に Deployment の UID が入る（[sync.go#L209](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L209)）。POST のあとの `createdRS` に ReplicaSet の UID と resourceVersion が入る（[sync.go#L232](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L232)）。これが ReplicaSet の ADDED の UID と resourceVersion に一致する。
- ReplicaSet から Pod へ: Pod の OwnerReferences に ReplicaSet の UID が入る（[controller_utils.go#L585-L587](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L585-L587)）。POST のあとの `WroteAt` に、ReplicaSet の UID と作られた Pod の resourceVersion が渡る（[replica_set.go#L173-L180](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L173-L180)、[consistency/consistency.go#L105](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/util/consistency/consistency.go?plain=1#L105)）。Pod の名前は GenerateName から kube-apiserver が決めるので、POST の前には分からない。POST のあとは resourceVersion で、Pod の ADDED（ReplicaSet controller の `addPod`、のちに kube-scheduler の受信）と結び付ける。
- 送信したデータに関係する処理だけを残す: Deployment の UID から OwnerReferences をたどって届く UID の集合に入るステップだけをトレースに並べる。リースの更新は別の UID のオブジェクトなので、この集合に入らない。

### 案C で要件を満たす見込み

受入条件の関連付けの行を満たす見込みが、3つの案の中で一番高い。

- kube-controller-manager の中で goroutine が切り替わるすべての箇所と、kube-apiserver との往復の箇所に、使える値（UID、resourceVersion、キー）が少なくとも1つある。
- 関連付けの根拠を「UID」「resourceVersion」「キー」という値の種類と値で示せるので、「各関連付けに、根拠になった値の種類と値が表示される」をそのまま満たせる。
- UID の集合で絞り込むので、リースの更新などをトレースから外せる。
- 名前を変えて5回送っても、たどる経路はオブジェクトの名前に依らないので、同じ形になる見込みである。

確かめる必要がある点は次のとおり。

- ハンドラから worker への結び付けは、`Add` と `Get` の前後関係に頼る。Delve の tracepoint は止まった順に通知されるので、前後関係は通知の順で取れる見込みである（推測）。eBPF に切り替えたときは、イベントの時刻の精度を確かめ直す。
- workqueue の `Add`、`Get`、`Done` はジェネリクスの型 `Typed[T]` のメソッドで、Delve での関数名が `(*Typed[go.shape.string]).Add` のような形になる見込みである（推測）。名前は Delve の `funcs` で確かめる。読めない場合は、controller の `enqueue`、`enqueueRS`、`addPod`（`queue.Add` を直接呼ぶ。[replica_set.go#L485](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L485)）と `syncDeployment`、`syncReplicaSet` の入口で代える。ただし `Done` による積み直しと `waitingLoop` からの `Add` は、workqueue の関数を観測しないと見えない。
- ハンドラの引数 `obj` は `interface{}` なので、Delve で具象型の中の `ObjectMeta` まで読めるだけの `LoadArgs` が要る。eBPF では、ポインタの先の構造体のフィールドを読むのに手間がかかる見込みである（推測）。eBPF に切り替えるときは、`syncDeployment(ctx, key)` や `WroteAt(owner, ownerUID, resource, rv)` のように文字列の引数で値を受け取る関数を優先する。

### 案C で観測する関数と取り出す引数

| 関数（または行） | 動く goroutine | 取り出す値 | 使い道 |
| --- | --- | --- | --- |
| `k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).addDeployment` | listener の `run` | `obj` の `ObjectMeta.Namespace`、`Name`、`UID`、`ResourceVersion` | watch の受信とハンドラを UID と resourceVersion で結ぶ |
| `k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).updateDeployment` | listener の `run` | `old` と `cur` の `ResourceVersion` | status の更新による再 enqueue を見分ける |
| `k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).addReplicaSet` | listener の `run` | `obj` の `Name`、`UID`、`ResourceVersion`、`OwnerReferences[0].UID` | ReplicaSet の ADDED を Deployment に結ぶ |
| `k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).enqueue` | listener の `run` | `deployment` の `Namespace`、`Name`、`UID`、`ResourceVersion` | enqueue したキーと版 |
| `k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment` | worker | `key` | キーで enqueue と結ぶ |
| [deployment_controller.go#L614](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L614) の行 | worker | ローカル変数 `deployment` の `UID`、`ResourceVersion` | 処理した版。まとまりの検出 |
| [sync.go#L233](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L233) の行 | worker | ローカル変数 `newRS` の `Name`、`OwnerReferences[0].UID`、`createdRS` の `UID`、`ResourceVersion`、`err` | ReplicaSet の POST と、その結果の UID と版 |
| `k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).addRS` | listener の `run` | `obj` の `Name`、`UID`、`ResourceVersion` | ReplicaSet の ADDED を POST の結果と結ぶ |
| `k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).enqueueRS` | listener の `run` | `rs` の `Namespace`、`Name`、`ResourceVersion` | enqueue したキーと版 |
| `k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).addPod` | listener の `run` | `obj` の `Name`、`UID`、`ResourceVersion`、`OwnerReferences[0].UID` | Pod の ADDED を POST の結果と結ぶ |
| `k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet` | worker | `key` | キーで enqueue と結ぶ |
| [replica_set.go#L789](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L789) の行 | worker | ローカル変数 `rs` の `UID`、`ResourceVersion` | 処理した版 |
| `k8s.io/kubernetes/pkg/controller.RealPodControl.createPods` | 子 goroutine | `namespace`、`pod` の `GenerateName`、`OwnerReferences[0].UID` | Pod の POST を ReplicaSet に結ぶ |
| `k8s.io/kubernetes/pkg/controller/util/consistency.(*RealConsistencyStore).WroteAt` | 子 goroutine か worker | `owner`、`ownerUID`、`resource`、`rv` | 作った Pod の resourceVersion（`resource` が pods のとき）と、ReplicaSet の status の更新の版 |
| `k8s.io/client-go/util/workqueue.(*Typed[...]).Add`、`Get`（戻り値）、`Done` | 呼んだ goroutine | `item`、戻り値の `item` | まとまりと積み直しの検出。関数名は Delve で確かめる |

### 案C を実機で試す手順

1. 案A の手順の 1〜4 と同じように用意する。
2. 上の表の関数と行に tracepoint を置く。行の tracepoint には `LoadLocals` を付ける。`LoadArgs` と `LoadLocals` は `ObjectMeta` と `OwnerReferences` まで読める深さにし、それ以外のフィールドは読まない設定を探る。
3. replicas: 3 の Deployment を `kubectl create` で送り、レスポンスの UID と resourceVersion を控える。
4. 通知を時刻とともに保存し、オフラインのスクリプトで、上の規則（UID、resourceVersion、キーと前後関係、OwnerReferences）に従ってトレースを組み立てる。
5. 組み立てたトレースが、受入条件のステップ（kube-controller-manager での受信と処理、ReplicaSet の POST、Pod の POST を3回）をすべて含むかを確かめる。
6. 送信の前後に Deployment を `kubectl scale` で2回続けて変え、同じキーの `Add` が2回、`Get` が1回になる場面を作り、まとまりを検出できるかを確かめる。
7. 名前だけを変えて5回送り、5つのトレースの形を比べる。

### 案C で計測する値

- 受入条件のステップのうち、1つのトレースにつながった数と割合（期待はすべて）。
- 送信したデータに関係のないステップがトレースに混ざった数（期待は0）。リースの更新などの通知の数も合わせて数える。
- キーと前後関係で結び付けたステップのうち、UID や resourceVersion の照合と食い違った数。
- まとまりを検出した数と、手順6で起こしたまとまりの数。
- 5回の送信のトレースの形が一致した数。
- tracepoint 1回あたりの停止時間（`LoadArgs` の深さごと）。追跡を有効にした状態と無効にした状態で、送信から3つ目の Pod の POST までの時間。

### 案C の結果

未実施。

### 案C で計測した値

未実施。

## 選んだ案と理由

下調べの時点での見立てを書く。実機で試した結果で見直す。

案C を関連付けの主な方法にし、案A を補助として組み合わせる見立てである。

- goroutine の ID だけで関連付けられるのは、listener の1回のハンドラの呼び出しの中、worker の1回の sync の中（ReplicaSet の POST を含む）、`slowStartBatch` の子 goroutine の中（Pod の POST を含む）である。子 goroutine は `parentGoid` で ReplicaSet controller の worker に結び付けられる見込みである。
- goroutine の ID が切れるのは、kube-controller-manager の中では watch のデコードから Reflector、Reflector から informer の本体、informer の本体から listener（`pop` と `run`）、ハンドラから worker（workqueue）の各箇所と、workqueue の遅延と積み直しの箇所である。プロセスをまたぐ kube-apiserver との往復でも切れる。
- これらの箇所はどれも、UID、resourceVersion、キーのどれかで越えられる。案C で goroutine をまたぎ、案A で goroutine の中の処理をまとめ、並行に動く worker の処理を分ける。
- 案B の ctx は、全 worker で同じ値なので関連付けには使わない。レスポンスの Audit-ID は、kube-controller-manager の POST と kube-apiserver でのその処理を結ぶ根拠の1つとして、案C の UID と resourceVersion と合わせて表示に使う。
- 要件の「goroutine による関連付け」は、Deployment と ReplicaSet の controller では「goroutine の中と、goroutine の生成元をたどる範囲で成り立つ」と見ている。kube-controller-manager の中のステップを1つのトレースにまとめるには、UID、resourceVersion、キーとの組み合わせが要る。

実機で試す順は、案C、案A、案B とする。案C で受入条件のステップがつながるかを先に確かめ、案A で `parentGoid` を読めるかと worker の処理の分け方を確かめ、案B は ctx が1種類であることと Audit-ID を読めることの確認にとどめる。
