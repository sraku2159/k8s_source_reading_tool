# 0002 goroutine による関連付けが Deployment と ReplicaSet の controller で成り立つか

- 関係する Issue: #3
- 状態: 実機で試した（2026-12-06）。どの案も受入条件のすべては満たさなかったので相談し、案C に決めた（2026-12-07）。「同じ形」の定義は、[形の定義の提案](#形の定義の提案)をもとに要件を変える（#65、PR #66）
- 試した環境:
  - 下調べ: ソースコードと公式ドキュメントを読んで行った。Kubernetes は v1.36.0（コミット `ecf6dece`）、Go は v1.36.0 の `.go-version` にある 1.26.2、Delve は GitHub の master のドキュメント（2026-12-06 に参照）。
  - 実機: Mac の OrbStack のマシン `kaidoku-exp`（Ubuntu 26.04.1 LTS、aarch64、11 CPU、メモリ 16 GB、カーネル 7.2.12-orbstack）。Kubernetes v1.36.0（`ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）を `DBG=1` でビルドしたバイナリ、etcd 3.6.8、Go 1.26.2、Delve 1.27.2（`360e7b2181d3da54115aaee4f569954bca95cfe3`。`go install github.com/go-delve/delve/cmd/dlv@latest` で入れ、v1.27.2 に解決された。同じバージョンを入れ直すときは `@v1.27.2` を指定する）。コントロールプレーンは `hack/local-up-cluster.sh -O` を `START_MODE=nokubelet,nokubeproxy` で起動した。この起動では kube-controller-manager は `--leader-elect=false` と `--use-service-account-credentials` で動く（[hack/local-up-cluster.sh#L102](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L102)、[#L792-L794](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L792-L794)）。Node は起動していない。Pod の POST までを見るので要らない。
  - 試したコードと手順: [experiments/goroutine-corr/](../../experiments/goroutine-corr/README.md)。結果の生の数は `experiments/goroutine-corr/results/` にある。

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
- v1.36.0 の informer は DeltaFIFO ではなく RealFIFO を使う。client-go の feature gate の `InOrderInformers` が v1.36 で GA になり、デフォルトで有効に固定されているためである（[features/known_features.go#L127-L130](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/features/known_features.go?plain=1#L127-L130)、[tools/cache/controller.go#L847-L866](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L847-L866)）。`InOrderInformersBatchProcess` もデフォルトで有効なので、取り出しは `PopBatch` を通る（[known_features.go#L131-L133](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/features/known_features.go?plain=1#L131-L133)、[controller.go#L236-L249](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L236-L249)）。
- worker の数は、Deployment controller と ReplicaSet controller のどちらもデフォルトで5つ（[deployment/config/v1alpha1/defaults.go#L33-L34](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/config/v1alpha1/defaults.go?plain=1#L33-L34)、[replicaset/config/v1alpha1/defaults.go#L33-L34](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/config/v1alpha1/defaults.go?plain=1#L33-L34)）。
- 下の流れに出てくる goroutine は、slowStartBatch の子 goroutine と HTTP/2 の書き込みの goroutine を除いて、どれも長く生きる。1つの goroutine が多くのイベントやキーを順に処理する。

### Deployment controller での流れ

1. watch のデコード（goroutine: `StreamWatcher.receive`。watch を張り直すたびに作られる）。kube-apiserver から届いた Deployment の ADDED を decode し、channel に送る（[apimachinery/pkg/watch/streamwatcher.go#L85](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/watch/streamwatcher.go?plain=1#L85)、[#L109-L114](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/watch/streamwatcher.go?plain=1#L109-L114)、[#L139-L142](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/watch/streamwatcher.go?plain=1#L139-L142)）。
2. Reflector（goroutine: Reflector。informer ごとに1つ。[controller.go#L205](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L205) で起動）。`handleAnyWatch` が `ResultChan` からイベントを受け取り、resourceVersion を読み、RealFIFO に `Add` する（[reflector.go#L1006](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/reflector.go?plain=1#L1006)、[#L1036-L1039](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/reflector.go?plain=1#L1036-L1039)、[the_real_fifo.go#L337](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/the_real_fifo.go?plain=1#L337)）。
3. informer の本体（goroutine: factory が起こした informer の goroutine。[shared_informer.go#L782](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L782) から [controller.go#L207](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L207) の `processLoop` に入る）。`PopBatch` で取り出し（[the_real_fifo.go#L486-L498](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/the_real_fifo.go?plain=1#L486-L498)）、`processDeltas` か `processDeltasInBatch` が indexer を更新して `sharedIndexInformer.OnAdd` を呼ぶ（[controller.go#L649](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L649)、[#L722](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L722)、[#L749-L751](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L749-L751)、[shared_informer.go#L961-L965](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L961-L965)）。`distribute` が登録された listener ごとに `add` を呼び、通知を `addCh` に送る（[shared_informer.go#L1094-L1117](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1094-L1117)、[#L1289-L1293](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1289-L1293)）。
4. 通知の受け渡し（goroutine: `processorListener.pop`。handler の登録ごとに1つ。[shared_informer.go#L1134-L1136](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1134-L1136) で起動）。`addCh` から受け取り、溜まった通知を順に `nextCh` に渡す（[shared_informer.go#L1296-L1327](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1296-L1327)）。
5. ハンドラと enqueue（goroutine: `processorListener.run`。handler の登録ごとに1つ）。`handler.OnAdd` から、`NewDeploymentController` で登録した AddFunc を経て `addDeployment` が呼ばれる。`enqueue` が `controller.KeyFunc` で `namespace/name` のキーを作り、`queue.Add` する（[shared_informer.go#L1356-L1360](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1356-L1360)、[deployment_controller.go#L123-L126](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L123-L126)、[#L201-L204](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L201-L204)、[#L414-L421](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L414-L421)、[controller_utils.go#L110](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L110)）。workqueue は、まだ取り出されていない同じキーの `Add` を1つにまとめる（[workqueue/queue.go#L227-L250](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L227-L250)）。
6. worker の取り出しと sync（goroutine: Deployment controller の worker。デフォルトで5つ。[deployment_controller.go#L193-L197](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L193-L197) で起動）。`processNextWorkItem` が `queue.Get` でキーを取り出し、`syncDeployment(ctx, key)` を呼ぶ（[deployment_controller.go#L496-L508](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L496-L508)、[queue.go#L265-L282](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L265-L282)）。`syncDeployment` はイベントのオブジェクトを受け取らず、キーで lister から最新の Deployment を読む（[deployment_controller.go#L589](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L589)、[#L603](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L603)、[#L614](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L614)）。
7. ReplicaSet の POST（goroutine: 6 と同じ worker）。新しい Deployment では `rolloutRolling` から `getAllReplicaSetsAndSyncRevision(ctx, d, rsList, true)` を経て `getNewReplicaSet` に入る（[deployment_controller.go#L676](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L676)、[rolling.go#L31-L32](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/rolling.go?plain=1#L31-L32)、[sync.go#L128](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L128)）。OwnerReferences に Deployment を入れた ReplicaSet を組み立て、`ReplicaSets(d.Namespace).Create(ctx, &newRS, ...)` で POST する（[sync.go#L204-L209](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L204-L209)、[sync.go#L232](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L232)）。続けて Deployment の status を更新する（[sync.go#L297](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L297)）。HTTP のリクエストは型付きのクライアントから `rest.Request.Do` を経て `client.Do` まで worker の goroutine で進む（[gentype/type.go#L205-L207](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/gentype/type.go?plain=1#L205-L207)、[rest/request.go#L1129-L1137](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/rest/request.go?plain=1#L1129-L1137)、[rest/request.go#L1088](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/rest/request.go?plain=1#L1088)）。その下の HTTP/2 のレイヤーでは、リクエストの書き込みが別の goroutine に移る（[vendor/golang.org/x/net/http2/transport.go#L1333](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/golang.org/x/net/http2/transport.go?plain=1#L1333)）。
8. sync の終わり（goroutine: 6 と同じ worker）。`processNextWorkItem` が `queue.Done` を呼ぶ。処理中に同じキーが `Add` されていれば、`Done` がこの worker の goroutine でキーを積み直す（[deployment_controller.go#L506](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L506)、[queue.go#L289-L298](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L289-L298)）。
9. 作った ReplicaSet の ADDED と、status の更新による Deployment の MODIFIED が、それぞれ 1〜5 と同じ経路で戻ってくる。ReplicaSet の ADDED は Deployment controller 側では `addReplicaSet` が受け、OwnerReferences から Deployment を引いてそのキーを enqueue する（[deployment_controller.go#L233-L249](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L233-L249)、[#L476-L491](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L476-L491)）。このため同じ Deployment の `syncDeployment` は1回の送信で複数回走る。

### ReplicaSet controller での流れ

1. ReplicaSet の ADDED は、Deployment の場合の 1〜4 と同じ goroutine の構成で届く。ReplicaSet の informer は2つの controller が共有しているので、3 の `distribute` で Deployment controller 用と ReplicaSet controller 用の listener に分かれる。
2. ハンドラと enqueue（goroutine: ReplicaSet controller 用の `processorListener.run`）。`addRS` から `enqueueRS` がキーを作って `queue.Add` する（[replica_set.go#L223-L226](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L223-L226)、[#L387-L390](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L387-L390)、[#L367-L374](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L367-L374)）。
3. worker の取り出しと sync（goroutine: ReplicaSet controller の worker。デフォルトで5つ。[replica_set.go#L298-L302](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L298-L302) で起動）。`processNextWorkItem` が `syncReplicaSet(ctx, key)` を呼ぶ（[replica_set.go#L627-L634](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L627-L634)、[#L755](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L755)）。lister から ReplicaSet を読み、expectations を確かめ、`manageReplicas` に入る（[replica_set.go#L778](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L778)、[#L789](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L789)、[#L819](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L819)）。`ExpectCreations` で作る数を記録し、`slowStartBatch` を呼ぶ（[replica_set.go#L667](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L667)、[#L677-L678](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L677-L678)）。
4. Pod の POST（goroutine: `slowStartBatch` が Pod 1つにつき1つ起こす子 goroutine）。`slowStartBatch` はバッチの大きさを1から倍にしていき、バッチの中の呼び出しを `go func()` で並行に走らせる（[replica_set.go#L887-L911](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L887-L911)、[controller_utils.go#L87](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L87)）。replicas: 3 なら、子 goroutine が1つ、続いて2つ作られる。子 goroutine は `CreatePods` から `GetPodFromTemplate` で GenerateName と OwnerReferences（ReplicaSet）を付けた Pod を組み立て、`createPods` で `Pods(namespace).Create(ctx, pod, ...)` を呼ぶ（[controller_utils.go#L540-L555](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L540-L555)、[#L575-L586](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L575-L586)、[#L596](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L596)）。POST が成功すると、同じ子 goroutine で `OnWrite` が呼ばれ、ReplicaSet の名前と UID、作られた Pod の resourceVersion が `consistencyStore.WroteAt` に渡る（[controller_utils.go#L605-L606](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L605-L606)、[replica_set.go#L169-L181](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L169-L181)）。`OnWrite` が設定されるのは feature gate の `StaleControllerConsistencyReplicaSet` が有効なときで、v1.36 ではデフォルトで有効になっている（[pkg/features/kube_features.go#L2007-L2008](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L2007-L2008)、[replica_set.go#L164-L169](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L164-L169)）。
5. sync の終わり（goroutine: 3 と同じ worker）。worker は `wg.Wait` で子 goroutine の終わりを待ち、ReplicaSet の status を更新してから `queue.Done` を呼ぶ（[replica_set.go#L902](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L902)、[#L827-L838](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L827-L838)、[#L632](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L632)）。
6. 作った Pod の ADDED が Pod の informer から ReplicaSet controller 用の listener に届き、`addPod` が `CreationObserved` を呼んで ReplicaSet のキーを `queue.Add` する（[replica_set.go#L251-L253](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L251-L253)、[#L463-L485](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L463-L485)）。このキーで `syncReplicaSet` がもう一度走る。

### worker に渡る ctx と、リクエストに付く値

- worker に渡る ctx は、`RunControllers` が全 controller に渡す1つの ctx である。`controller.Run(ctx)` から `dc.Run(ctx, workers)`、`wait.UntilWithContext(ctx, dc.worker, ...)` を経て、同じ ctx がそのまま `processNextWorkItem`、`syncDeployment`、`Create` に渡る（[controllermanager.go#L757](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L757)、[#L777](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L777)、[apps.go#L145-L146](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/apps.go?plain=1#L145-L146)、[deployment_controller.go#L194-L196](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L194-L196)、[apimachinery/pkg/util/wait/backoff.go#L255](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/util/wait/backoff.go?plain=1#L255)、[deployment_controller.go#L508](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L508)、[sync.go#L232](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L232)）。Pod の POST も、`manageReplicas` が受け取った worker の ctx を子 goroutine の関数が捕まえて使う（[replica_set.go#L678](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L678)）。`context.TODO` は使っていない。実機では、この ctx は Delve の表示で `context.backgroundCtx` だった（[下調べと実機で食い違った点](#下調べと実機で食い違った点)）。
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
| HTTP のリクエストの書き込み | POST を呼んだ goroutine | HTTP/2 の `cs.doRequest` | `go` 文 | `rest.Request` の所で観測すれば、この切り替わりを越える必要はない | [vendor/golang.org/x/net/http2/transport.go#L1333](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/golang.org/x/net/http2/transport.go?plain=1#L1333) |
| kube-controller-manager から kube-apiserver へ（POST） | worker か子 goroutine | kube-apiserver のリクエストの処理 | HTTP/2 のリクエスト | 作るオブジェクトの OwnerReferences の UID、レスポンスで返る UID と resourceVersion、レスポンスの Audit-ID、User-Agent | [sync.go#L209](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L209)、[audit_init.go#L59-L60](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/endpoints/filters/audit_init.go?plain=1#L59-L60) |

goroutine が切り替わらずに続くのは、次のあいだである。

- `processorListener.run` の中の、1回の `OnAdd`（または `OnUpdate`）の呼び出しから `queue.Add` まで。
- worker の中の、`queue.Get` が返ってから `syncDeployment`（または `syncReplicaSet`）が戻り、`queue.Done` を呼ぶまで。ReplicaSet の POST はこの中に入る。
- `slowStartBatch` の子 goroutine の中の、`CreatePods` から `OnWrite` まで。Pod の POST はこの中に入る。

## 実機で試した方法

3つの案に共通する方法を書く。

- 追跡: `dlv attach <kube-controller-manager の PID> --headless --listen=127.0.0.1:2345 --api-version=2 --accept-multiclient` でアタッチし、自作の tracer（Delve の Go のパッケージ `service/rpc2` を使う JSON-RPC のクライアント）で tracepoint を置いた。tracepoint には `Goroutine: true` を付け、取り出す値は `Variables` の式で読んだ。止まるたびに、止まった回の番号、goroutine の ID、goroutine を起こした `go` 文の位置、goroutine の最初の関数、式の値を JSON Lines に書いた。
- 送信: 案ごとに、replicas: 3 の Deployment を5つ1つずつ順に送り（前の送信の Pod が3つそろってから2秒待つ）、続けて5つを同時に送った。案C ではさらに1つ送り、replicas を2回続けて変えた。Delve をアタッチしない状態でも同じように送り、所要時間の基準にした。
- 所要時間: kube-apiserver の監査ログから、Deployment の POST を受けた時刻（`requestReceivedTimestamp`）から、その Deployment の3つ目の Pod の POST の応答を返した時刻（`stageTimestamp`）までを測った。監査ログは、Deployment、ReplicaSet、Pod の作成だけを RequestResponse にした。
- 採点: トレースに入ったステップが正しい送信のものかは、変数に入った名前、キー、名前空間で判定した（送信の名前は、ReplicaSet と Pod の名前の先頭に入る）。名前は関連付けには使わず、採点にだけ使った。
- 実験の全体（Delve のアタッチから結果の集計まで）は2回行い、値は「1回目 / 2回目」の形で書く（`results/run4`、`results/run5`）。案A は、起動したばかりのクラスタでもう1回試した（`results/run3`）。
- 測る順序: どちらの実験でも、クラスタを起動した直後に Delve なしの状態を測り、続けて案A、案B、案C の順に測った（[run.sh](../../experiments/goroutine-corr/run.sh) の `MODES`）。順序を入れ替えた測定はしていない。このため、起動したばかりのクラスタで初めて起こる処理（ServiceAccount のトークンの取得など。[下調べと実機で食い違った点](#下調べと実機で食い違った点)）は、Delve なしの測定に入る。Delve なしの所要時間は、この処理の分だけ大きく出て、Delve による遅れを小さく見積もっている見込みである（推測）。kube-controller-manager の RSS の増え方も同じ影響を受ける（[案の比較](#案の比較)の表の下に書く）。
- 集計し直し: 結果の `analyze-*.txt` は、記録（`events-*.jsonl.gz`）、送信の一覧（`sent-*.tsv`）、マシンに残した監査ログから、レビューのあとで集計し直した。監査ログはリポジトリに入れていないので、`-audit` を省くと監査ログを使わない集計だけを作り直せる。

### 下調べと実機で食い違った点

tracepoint の置き方を決めるための試行の記録は `experiments/goroutine-corr/results/explore/` に置いた（`tracer-*.log` は置いた tracepoint の位置、`*.jsonl.gz` は止まったときの記録）。ほかは `experiments/goroutine-corr/results/` の各実験の記録で確かめられる。

- `addDeployment` の入口（Delve が関数名から置いた位置は [deployment_controller.go#L201](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L201)）で引数の `obj`（`interface{}`）を評価すると、`error loading module data: read out of bounds` になった。型アサーションの式は、`obj.(*"k8s.io/api/apps/v1".Deployment)` が構文のエラー、`obj.(*v1.Deployment)` が型が見つからないというエラーになった（`results/explore/explore2.jsonl.gz`）。一方で、同じバイナリのほかの位置では、インターフェースの値を具象型まで読めた。workqueue の `Add` の `item` に入った garbage collector の要素の `obj: interface {}(*k8s.io/api/apps/v1.Deployment)`（`results/run4/events-c.jsonl.gz`）や、`syncDeployment` の `ctx` の `context.Context(context.backgroundCtx)`（`results/run4/events-b.jsonl.gz`）である。読めなかったのは関数の入口の `obj` だけで、原因は確かめていない。代わりに、ハンドラの型アサーションの次の行に tracepoint を置き、型の付いたローカル変数（`d`、`rs`、`pod`）を読んだ（[deployment_controller.go#L202-L203](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L202-L203)、[replica_set.go#L388-L389](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L388-L389)、[#L465-L466](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L465-L466)）。関数の入口の `obj` をほかの式や `LoadArgs` の設定で読み直す試行は、クラスタが要るので未実施である。
- workqueue の `Add` は、Delve の関数名 `k8s.io/client-go/util/workqueue.(*Typed[string]).Add` で止まった（`results/explore/` の `qAddString`。[queue.go#L227](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L227) に置かれ、19回止まった）。下調べで見込んだ `(*Typed[go.shape.string]).Add` に置いた tracepoint（`qAddShape`）は、位置が `:0` と表示され、同じ試行で一度も止まらなかった（`results/explore/tracer-explore2.log`、`explore2.jsonl.gz`）。`Add` の中の行に置いた tracepoint は、すべての型の具体化に置かれる。
- worker の goroutine の最初の関数は `sync.(*WaitGroup).Go.func1` で、`go` 文の位置は Go の標準ライブラリの `waitgroup.go` だった。v1.36.0 の Deployment controller は `wg.Go` で worker を起こすためである（[deployment_controller.go#L193-L197](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L193-L197)）。listener の goroutine の最初の関数も `wait.(*Group).Start.func1` だった。下調べで見込んだ「`StartLoc` で listener か worker かを見分ける」はできない。`slowStartBatch` の子 goroutine だけは、`go` 文の位置が [replica_set.go#L895](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L895) を指し、見分けられた。
- `syncDeployment`、`syncReplicaSet`、`createPods` の `ctx` は、Delve の表示で `context.backgroundCtx` だった。インターフェースの2つの語（`*(*[2]uint64)(uintptr(&ctx))`）も、114回の観測ですべて同じ値（データのポインタは実行ファイルの静的な領域を指す）だった。下調べでは `Run` が `context.WithCancel` で作った ctx が渡ると見込んだ（[controllermanager.go#L374](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L374)）。ソースコードを読み直すと、`--leader-elect=false` の起動では次のとおり `context.Background()` がそのまま渡る。
  - `Run` に渡す ctx は `context.Background()` で作る（[controllermanager.go#L147](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L147)）。feature gate の `ControllerManagerReleaseLeaderElectionLockOnExit` が有効なときだけ、シグナルで終わる ctx に差し替える（[#L159-L161](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L159-L161)）。この feature gate は v1.36 で Alpha、デフォルトは無効で（[staging/src/k8s.io/controller-manager/pkg/features/kube_features.go#L63-L65](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/controller-manager/pkg/features/kube_features.go?plain=1#L63-L65)）、この実験では feature gate を指定していない。
  - リーダー選出を使わないときは、`run(ctx, ...)` をそのまま呼んで戻る（[controllermanager.go#L301-L304](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L301-L304)）。#L374 の `context.WithCancel` は、その後ろのリーダー選出を使う経路にあり、通らない。

  `context.Background()` の値は大きさ0の構造体なので（Go 1.26.2 の [context/context.go#L199](https://github.com/golang/go/blob/go1.26.2/src/context/context.go#L199) の `backgroundCtx` と [#L215-L216](https://github.com/golang/go/blob/go1.26.2/src/context/context.go#L215-L216) の `Background`。`emptyCtx` は [#L181](https://github.com/golang/go/blob/go1.26.2/src/context/context.go#L181) の空の構造体）、インターフェースのデータのポインタが実行ファイルの静的な領域を指すことと合う。リーダー選出を使う起動では #L374 の ctx が渡るが、それも1つの ctx をすべての worker で使い回すので、ctx がどの処理でも同じ値であることは変わらない見込みである（推測。リーダー選出を有効にした実機では確かめていない）。
- ReplicationController の controller は ReplicaSet controller のコードを使い回す（[replication_controller.go#L49-L58](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replication/replication_controller.go?plain=1#L49-L58)）。このため `(*ReplicaSetController).addPod` の tracepoint は、Pod 1つにつき2回止まった。埋め込まれた `rsc.GroupVersionKind.Kind`（[replica_set.go#L101](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L101)）を読み、ReplicaSet のものだけを使った。
- `--use-service-account-credentials` で動く kube-controller-manager は、controller ごとのクライアントが初めてリクエストを送るときに、ServiceAccount の GET とトークンの POST を同じ goroutine で行う（[client_builder_dynamic.go#L201](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/controller-manager/pkg/clientbuilder/client_builder_dynamic.go?plain=1#L201)、[#L248](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/controller-manager/pkg/clientbuilder/client_builder_dynamic.go?plain=1#L248)）。起動したばかりのクラスタでは、最初の送信の `syncDeployment` の worker と、最初の Pod の POST の子 goroutine でこのリクエストが走った。
- `Add` の中の `return` の行（[queue.go#L246](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L246)）に置いた tracepoint（`qDeferred`）は、位置が `:0` と表示され、一度も止まらなかった（`results/explore/tracer-smoke-c.log`）。同じ試行で、`Done` による積み直し（[#L297](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L297)）は7回止まった（`results/explore/smoke-c.jsonl.gz`）。ソースコードでは、`Get` が要素を dirty から外し（[#L281](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L281)）、処理中の要素への最初の `Add` は #L244 で dirty に入れて #L246 で戻り（2回目からは #L233-L239 で戻る）、`Done` は dirty にある要素だけを積み直す（[#L296-L297](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L296-L297)）。このため7回の積み直しの前に、少なくとも7回は #L246 を通ったはずである。止まらなかった原因は確かめていない。代わりに [queue.go#L244](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L244) に置いた。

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

- worker の中の `syncDeployment` から ReplicaSet の POST まで、`syncReplicaSet` から status の更新までを、ほかの worker の処理と混ぜずにまとめられる。worker はデフォルトで5つ並行に動くので、時刻だけでは分けられない処理を goroutine の ID で分けられる。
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
3. `dlv attach <kube-controller-manager の PID> --headless --listen=127.0.0.1:<ポート> --api-version=2 --accept-multiclient` でアタッチする。
4. Delve の `funcs` で、上の表の関数名が実際の名前と一致することを確かめる（`slowStartBatch` の中の関数の名前を含む）。
5. JSON-RPC の `CreateBreakpoint` で、上の表の関数に `Tracepoint: true`、`Goroutine: true`、`Variables: ["runtime.curg.parentGoid"]`、`LoadArgs` を付けた tracepoint を置き、`continue` する。手早く確かめるときは `dlv trace -p <PID> '<関数名の正規表現>'` でも goroutine の ID と引数を見られる。
6. replicas: 3 の Deployment を `kubectl create` で送り、tracepoint の通知を時刻とともに JSON Lines で保存する。
7. 名前だけを変えて5回送る。

### 案A で計測する値

- goroutine の ID だけで1つにまとまったステップの数と、受入条件のステップの数に対する割合。
- 子 goroutine の `runtime.curg.parentGoid` が ReplicaSet controller の worker の goroutine の ID と一致した数（期待は3つの Pod の POST のすべて）。
- `runtime.curg.parentGoid` を Delve の式で読めたか。読めたときの1回の tracepoint の停止時間（停止時間は未実施。[未実施の項目](#未実施の項目)）。
- listener の `run` と worker の goroutine の ID が、5回の送信のあいだで同じままか（長く生きることの確認）。
- 追跡を有効にした状態と無効にした状態で、送信から3つ目の Pod の POST までの時間。

### 案A の結果

試した内容: [tracepoints/a.json](../../experiments/goroutine-corr/tracepoints/a.json) の10個の関数に tracepoint を置いた（`syncDeployment` と `syncReplicaSet` は戻りにも置いたので、アドレスは62個）。どの tracepoint でも `runtime.curg.parentGoid` を読んだ。戻りの位置は Delve の `FunctionReturnLocations` で求めた。この関数は `ret` 命令に加えて `deferreturn` の呼び出しの位置も返す（[Delve v1.27.2 の service/debugger/debugger.go#L450-L455](https://github.com/go-delve/delve/blob/v1.27.2/service/debugger/debugger.go#L450-L455)）ので、1回の呼び出しで戻りの tracepoint が2回止まった（1回目の実験で、`syncDeployment` の入口60回に対して戻り120回、`syncReplicaSet` の入口30回に対して戻り60回）。まとめる規則は、goroutine ごとの最初の戻りで範囲を閉じるので、この重複の影響を受けない。まとめる規則は次の2つにした（[internal/correlate/a.go](../../experiments/goroutine-corr/internal/correlate/a.go)）。

- worker の goroutine の、sync の入口から戻りまでのステップを1つのまとまりにする。その範囲で起こされた子 goroutine（`parentGoid` が worker の ID）のステップも入れる。
- ハンドラの goroutine の、`addDeployment` と続く `enqueue` を1つのまとまりにする。

結果:

- 要件を満たさない。要るステップ6つ（受信、処理、ReplicaSet の POST、Pod の POST 3つ）を集めるには、どの送信でも3つのまとまりが要った（ハンドラのまとまり、最初の Deployment controller の sync のまとまり、ReplicaSet controller の sync のまとまり。2回の実験の20回の送信のすべて）。1つのまとまりに入った要るステップは最大で3つ（ReplicaSet controller の sync の子 goroutine の Pod の POST 3つ）だった。受信はハンドラのまとまり、処理と ReplicaSet の POST は最初の Deployment controller の sync のまとまりに入り、どちらとも goroutine の ID ではつながらない。kubectl の POST とまとまりを結ぶ値もない。
- 要るステップの種類（処理など）を1つでも含むまとまりは、送信ごとに 7〜9 / 6〜8 あった。status の更新のたびに繰り返す Deployment controller の sync が、1回ごとに別のまとまりになるためである。
- goroutine の ID が効く範囲では正しくまとまった。子 goroutine の Pod の作成30回のすべてで、`parentGoid` が ReplicaSet controller の worker の goroutine の ID と一致した。`runtime.curg.parentGoid` は、すべての tracepoint で読めた。
- 関係のない処理が混ざることがある。起動したばかりのクラスタでは、最初の送信の Deployment controller の sync と Pod の POST の子 goroutine に、ServiceAccount の GET とトークンの POST が入り、関係のないステップが4つ混ざった（`results/run3`）。2回目以降の送信では混ざらなかった。
- 名前だけを変えた10回の送信は、受入条件の定義（ステップの種類の並び）では同じ形にならなかった。並びが一致した送信は最大で 1/10 / 2/10、順序を除いて種類ごとの数を比べても最大で 5/10 / 5/10 だった。トレースに入った Deployment controller の sync の回数が、送信ごとに4〜7回と変わったためである。[形の定義の提案](#形の定義の提案)の定義では、10回とも一致した（10/10 / 10/10）。ただし案A の送信ごとのトレースは、採点用の正解（名前）で選んだまとまりを集めたもので、つながってはいない。起動したばかりのクラスタの `results/run3` では、トークンの取得が混ざった最初の送信だけ形が変わり、9/10 だった。

### 案A で計測した値

| 値 | 1回目 / 2回目 |
| --- | --- |
| 要るステップ6つのうち、1つのまとまりに入った最大の数 | 3 / 3（10回の送信のすべてで） |
| 要るステップ6つを集めるのに要ったまとまりの数 | 3 / 3（10回の送信のすべてで） |
| 要るステップの種類を含むまとまりの数（繰り返しの sync を含む） | 7〜9 / 6〜8 |
| 名前だけを変えた送信のうち、受入条件の定義で同じ形になった数の最大（並び / 種類ごとの数） | 1/10、5/10 / 2/10、5/10 |
| 名前だけを変えた送信のうち、提案の定義で同じ形になった数の最大 | 10/10 / 10/10（`results/run3` は 9/10） |
| 子 goroutine の Pod の作成のうち、`parentGoid` が worker と一致した数 | 30/30 / 30/30 |
| `runtime.curg.parentGoid` を読めた tracepoint の停止 | 595/595 / 576/576 |
| 混ざった関係のないステップ（起動したばかりのクラスタの最初の送信） | 4（`results/run3`） |
| tracepoint を置くのにかかった時間 | 1.02 秒 / 0.66 秒 |
| Delve をアタッチしていたあいだに止まった回数と、記録したイベントの数 | 295回、595 / 295回、576（戻りの重複を含む。下に書く） |
| 所要時間の中央値（順に送ったとき） | 31.4 ms / 41.1 ms（Delve なしは 18.5 ms / 17.6 ms） |
| 所要時間の中央値（5つ同時に送ったとき） | 78.0 ms / 91.6 ms（Delve なしは 36.8 ms / 13.6 ms） |
| Delve（`dlv`）の RSS | 525 MiB / 510 MiB |

Delve をアタッチしていたのは約15秒で、そのあいだに10回送信した（順に5つ、同時に5つ）。Delve のアタッチにかかった時間は、どの案でも 0.505〜0.515 秒だった。アタッチの完了は 0.5 秒ごとに確かめた（[lib.sh](../../experiments/goroutine-corr/lib.sh) の `dlv_attach`）ので、実際の時間はこれより短いことがある。

戻りの tracepoint の重複のため、案A の停止回数、記録したイベントの数、所要時間は、重複がない場合より大きく出ている。重複した戻りのイベントは 90 / 84 だった。戻りのイベントだけを含む停止は 62 / 59 回あり、重複をなくしたときに減る停止はこの数が上限である。重複をなくして測り直すことは、クラスタが要るので未実施である。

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
- `transformResponse` の tracepoint 1回の停止時間（ヘッダの map を読む分の負荷。未実施）。

### 案B の結果

試した内容: [tracepoints/b.json](../../experiments/goroutine-corr/tracepoints/b.json) の4つの関数に tracepoint を置いた。`syncDeployment`、`syncReplicaSet`、`createPods` では `ctx` を読み、`transformResponse` ではリクエストの動詞、パス、`Traceparent` のヘッダと、レスポンスの `Audit-Id` のヘッダを読んだ。`ctx` が同じイベントを1つのトレースにまとめる規則にした（[internal/correlate/b.go](../../experiments/goroutine-corr/internal/correlate/b.go)）。読んだ Audit-ID は監査ログの `auditID` と突き合わせた。

結果:

- ctx だけでは要件を満たさない。観測した ctx はすべて同じ値だった（[下調べと実機で食い違った点](#下調べと実機で食い違った点)）。ctx でまとめると、10回の送信のすべてが1つのトレースに入り、送信ごとのトレースに、ほかの送信のステップが105〜110混ざった。
- 送信ごとのトレースは、10回とも同じ1つのトレース（全送信の sync と Pod の作成）になった。このため、受入条件の定義でも提案の定義でも、形は 10/10 で一致した。一方で、トレースに入った Pod の作成は30で、送信で決まる数（3）と一致した送信は 0/10 だった。形の一致だけでは、全送信が混ざったトレースを見分けられない。
- ただし、この 0/10 は混ざり方を測った値ではない。案B の tracepoint は受信と ReplicaSet の POST を観測せず、規則も sync と Pod の作成の2種類しか要るステップに数えない（[internal/correlate/b.go#L60-L67](../../experiments/goroutine-corr/internal/correlate/b.go#L60-L67)）。このため、混ざっていなくても受信と ReplicaSet の POST が 0 で、一致する送信は構造上いつも 0 になる。混ざったことの根拠は、トレースに入った Pod の作成が30だったことと、ほかの送信の Pod の POST が混ざったトレースを一致しないと数える単体テスト（`TestRequiredExactCountsAllSteps`）である。
- kube-controller-manager のリクエストに `Traceparent` のヘッダはなかった（140回ほどのレスポンスのすべて）。
- レスポンスの Audit-ID は、送信用の名前空間への POST（ReplicaSet、Pod、Event）80回のすべてで読め、80回のすべてが監査ログの `auditID`、動詞、パスと一致した。kube-controller-manager の POST と、kube-apiserver でのその処理を、Audit-ID で結べる。
- ServiceAccount のトークンの取得は `context.TODO()` の ctx で行う（[client_builder_dynamic.go#L201](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/controller-manager/pkg/clientbuilder/client_builder_dynamic.go?plain=1#L201)）。`transformResponse` で見た ctx のうち24回は `context.todoCtx` だった（`results/ctxprobe`）。

### 案B で計測した値

| 値 | 1回目 / 2回目 |
| --- | --- |
| sync と Pod の作成で観測した ctx の値の種類 | 1 / 1（121回 / 118回の観測） |
| ctx のインターフェースの2つの語の種類 | 1（114回の観測。`results/ctxprobe`） |
| ctx でまとめたとき、送信ごとのトレースに混ざったほかの送信のステップ | 107〜110 / 105〜107 |
| `Traceparent` のヘッダがあったリクエスト | 0/141 / 0/140 |
| 送信用の名前空間への POST のうち、Audit-ID を読めた数と、監査ログと一致した数 | 80/80、80/80 / 80/80、80/80 |
| tracepoint を置くのにかかった時間 | 0.47 秒 / 0.53 秒 |
| Delve をアタッチしていたあいだに止まった回数と、記録したイベントの数 | 181回、262 / 169回、258 |
| 所要時間の中央値（順に送ったとき） | 28.9 ms / 31.2 ms（Delve なしは 18.5 ms / 17.6 ms） |
| 所要時間の中央値（5つ同時に送ったとき） | 68.0 ms / 55.3 ms（Delve なしは 36.8 ms / 13.6 ms） |
| Delve（`dlv`）の RSS | 513 MiB / 496 MiB |
| 名前だけを変えた送信のうち、同じ形になった数の最大（受入条件の定義 / 提案の定義） | 10/10、10/10 / 10/10、10/10（全送信が同じ1つのトレースのため） |
| 要るステップの数が送信で決まる数と一致した送信 | 0/10 / 0/10（受信と ReplicaSet の POST を観測しないので、構造上いつも 0。混ざった根拠は Pod の作成が30） |

## 案C: オブジェクトの UID と resourceVersion（と workqueue のキー）で関連付ける

### 案C の仕組み

goroutine をまたぐたびに、上の表の「越えて使える値」で次のステップに結び付ける。

- kube-apiserver から kube-controller-manager へ: kubectl の POST のレスポンスと、watch の ADDED のオブジェクトは、同じ UID と resourceVersion を持つ（推測。etcd への書き込みの revision が resourceVersion になるので一致するはずだが、実機で確かめる）。
- informer の中: Reflector からハンドラまでは同じオブジェクトのポインタが渡るので、ハンドラの引数の `obj` の UID と resourceVersion で結び付けられる（[reflector.go#L1036-L1039](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/reflector.go?plain=1#L1036-L1039)、[controller.go#L649](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L649)、[shared_informer.go#L1360](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/shared_informer.go?plain=1#L1360)）。
- ハンドラから worker へ: 渡るのはキーだけなので、「キーが一致し、`Add` のあとで最初の `Get`」という規則で結び付ける。workqueue は同じキーを同時に2つの worker に渡さない（[workqueue/doc.go#L17-L30](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/doc.go?plain=1#L17-L30)、[deployment_controller.go#L494-L495](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L494-L495)）ので、この規則で一意に決まる。
- worker が処理したオブジェクトのバージョン: `syncDeployment` が lister から読んだ Deployment の resourceVersion を、[deployment_controller.go#L614](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L614) の行に置いた tracepoint でローカル変数 `deployment` から読む。2つ以上のイベントの `Add` が1回の `Get` にまとまったときは、処理した resourceVersion がまとまったイベントのうち最後のものになる。これで受入条件の「workqueue で複数のイベントが1回の処理にまとまったことを表示」を満たせる。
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
| `k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).enqueue` | listener の `run` | `deployment` の `Namespace`、`Name`、`UID`、`ResourceVersion` | enqueue したキーとバージョン |
| `k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment` | worker | `key` | キーで enqueue と結ぶ |
| [deployment_controller.go#L614](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L614) の行 | worker | ローカル変数 `deployment` の `UID`、`ResourceVersion` | 処理したバージョン。まとまりの検出 |
| [sync.go#L233](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L233) の行 | worker | ローカル変数 `newRS` の `Name`、`OwnerReferences[0].UID`、`createdRS` の `UID`、`ResourceVersion`、`err` | ReplicaSet の POST と、その結果の UID とバージョン |
| `k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).addRS` | listener の `run` | `obj` の `Name`、`UID`、`ResourceVersion` | ReplicaSet の ADDED を POST の結果と結ぶ |
| `k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).enqueueRS` | listener の `run` | `rs` の `Namespace`、`Name`、`ResourceVersion` | enqueue したキーとバージョン |
| `k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).addPod` | listener の `run` | `obj` の `Name`、`UID`、`ResourceVersion`、`OwnerReferences[0].UID` | Pod の ADDED を POST の結果と結ぶ |
| `k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet` | worker | `key` | キーで enqueue と結ぶ |
| [replica_set.go#L789](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L789) の行 | worker | ローカル変数 `rs` の `UID`、`ResourceVersion` | 処理したバージョン |
| `k8s.io/kubernetes/pkg/controller.RealPodControl.createPods` | 子 goroutine | `namespace`、`pod` の `GenerateName`、`OwnerReferences[0].UID` | Pod の POST を ReplicaSet に結ぶ |
| `k8s.io/kubernetes/pkg/controller/util/consistency.(*RealConsistencyStore).WroteAt` | 子 goroutine か worker | `owner`、`ownerUID`、`resource`、`rv` | 作った Pod の resourceVersion（`resource` が pods のとき）と、ReplicaSet の status の更新のバージョン |
| `k8s.io/client-go/util/workqueue.(*Typed[...]).Add`、`Get`（戻り値）、`Done` | 呼んだ goroutine | `item`、戻り値の `item` | まとまりと積み直しの検出。関数名は Delve で確かめる |

### 案C を実機で試す手順

1. 案A の手順の 1〜4 と同じように用意する。
2. 上の表の関数と行に tracepoint を置く。行の tracepoint には `LoadLocals` を付ける。`LoadArgs` と `LoadLocals` は `ObjectMeta` と `OwnerReferences` まで読める範囲にし、それ以外のフィールドは読まない設定を探る。
3. replicas: 3 の Deployment を `kubectl create` で送り、レスポンスの UID と resourceVersion を書き留める。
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
- tracepoint 1回あたりの停止時間（`LoadArgs` のたどる回数ごと。未実施）。追跡を有効にした状態と無効にした状態で、送信から3つ目の Pod の POST までの時間。

### 案C の結果

試した内容: [tracepoints/c.json](../../experiments/goroutine-corr/tracepoints/c.json) の18個の tracepoint を置いた。関数の入口が5つ（`syncDeployment`、`syncReplicaSet`、`createPods`、`(*RealConsistencyStore).WroteAt`、`(*Typed[string]).Add`）、行が13（ハンドラの型アサーションの次の行が5つ、[deployment_controller.go#L614](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L614)、[sync.go#L233](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L233)、[replica_set.go#L789](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L789)、workqueue の中が5つ）である。関連付けの規則は2通り試した（[internal/correlate/c.go](../../experiments/goroutine-corr/internal/correlate/c.go)）。

- 前後関係だけの規則: UID、resourceVersion、OwnerReferences の UID、キーで結び、goroutine をまたぐ箇所は「そのキーの次の enqueue」「そのキーの次の sync」という前後関係で結ぶ。goroutine の ID は使わない。
- 分岐を観測する規則: 上に次の2つを加える。
  - ハンドラから enqueue へは、同じ goroutine の次の `Add` で結ぶ（1回の関数の呼び出しの中だけ案A を使う）。
  - enqueue から sync へは、`Add` の中の分岐を観測して結ぶ。分岐はどれも queue のロックの中で動くので、ロックを取った順が分かる。新しく積んだ（[queue.go#L244](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L244) のあと [#L249](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L249)）か、積まれたものにまとめた（[#L236](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L236) のあと [#L237](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L237)）ときは、その分岐を観測したあとで最初に始まった sync に結ぶ。処理中だった（#L237 または #L249 を通らない）ときは、`Done` が積み直した（[#L297](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L297)）あとで最初に始まった sync に結ぶ。

結果:

- 要件の5行のうち4行を満たした。「5回とも同じ形」の行は、受入条件の今の定義では満たさなかった（下に書く）。
- どちらの規則でも、2回の実験の22回の送信のすべてで、kubectl の POST のレスポンスの UID と resourceVersion から、要るステップ6つ（受信、処理、ReplicaSet の POST、Pod の POST 3つ）が1つのトレースにつながった。
- 関係のない処理は混ざらなかった。記録したイベントの約3分の1（1601のうち529 / 1597のうち521）は、送信のものと判定されなかったもの（ほかの名前空間のキー、ほかの型の queue の要素など）だったが、どのトレースにも入らなかった。リースの更新も記録に現れた。garbage collector の queue に、Lease の更新のイベントを持つ要素の `Add` の分岐が4つずつ記録された（1回目の seq 369、372、1600、1601、2回目の seq 394、395、1596、1597）。この要素は送信のキー（`corr/<名前>`）と一致しないので、キーで結ぶ規則ではどのトレースにも結ばれず、実際にどのトレースにも入らなかった。kube-controller-manager 自身はリースを更新しない（`--leader-elect=false`）。
- 各関連付けに、根拠の値の種類（UID と resourceVersion、resourceVersion、OwnerReferences の UID、キー、goroutine）と値が付いた。1つ目の送信 `cs1` の先頭は次のとおり（`results/run4/analyze-c.txt`。左の数字はイベントの番号）。

  ```text
  送信（kubectl の POST のレスポンス） -> 2 dcAddDeployment  UID と resourceVersion  a480a9e5-835c-4709-ac90-a4f5bd353b62 1057
  2 dcAddDeployment -> 4 qAdd            goroutine と キー        corr/cs1
  4 qAdd -> 7 dcSync                     キー                     corr/cs1
  7 dcSync -> 8 dcSyncGot                キー                     corr/cs1
  8 dcSyncGot -> 15 dcRSCreated          OwnerReferences の UID   a480a9e5-835c-4709-ac90-a4f5bd353b62
  15 dcRSCreated -> 12 rscAddRS          UID と resourceVersion   101ecd92-3cfd-4de5-93f1-08d18038bfdd 1058
  12 rscAddRS -> 14 qAdd                 goroutine と キー        corr/cs1-5f94597848
  14 qAdd -> 25 rscSync                  キー                     corr/cs1-5f94597848
  25 rscSync -> 28 rscSyncGot            キー                     corr/cs1-5f94597848
  28 rscSyncGot -> 42 wroteAt            OwnerReferences の UID   101ecd92-3cfd-4de5-93f1-08d18038bfdd
  42 wroteAt -> 54 rscAddPod             resourceVersion          1062
  ```

- kube-controller-manager で観測した POST の結果（ReplicaSet の UID と resourceVersion、Pod の resourceVersion）は、監査ログの作成のレスポンスとすべて一致した。kube-controller-manager の POST から、kube-apiserver でのその処理（Audit-ID）へ結べる。
- 名前だけを変えた10回の送信は、受入条件の定義（コンポーネントとステップの種類の並び）では同じ形にならなかった。並びが一致した送信は最大で 1/10 / 1/10、順序を除いて種類ごとの数を比べても最大で 3/10 / 4/10 だった。トレースに入った Deployment controller の sync は送信ごとに4〜5回、ReplicaSet controller の sync は2〜4回で、回数は status の更新と enqueue の重なり方で変わる（replicas を変えた `cco1` を含めると Deployment controller の sync は最大9回）。並びは、Pod の POST の子 goroutine どうしの順序でも変わる。[形の定義の提案](#形の定義の提案)の定義では、10回とも一致し（10/10 / 10/10）、要るステップの数も10回とも送信で決まる数と一致した。
- workqueue のまとまりは、前後関係だけの規則では正しく数えられなかった。分岐を観測する規則では正しく数えられた。
  - 前後関係だけの規則では、11回の送信のうち9回（2回の実験とも）で、まとまった enqueue の数が、`Add` の中の「すでに積まれている」分岐（#L236）を通った回数と食い違った。理由は2つあった。1つは、Delve は1回の停止で複数のスレッドの tracepoint を返し、その中の前後は分からないことである。enqueue と sync が同じ回の停止で観測されたのは、enqueue から sync への関連付けの約4%（201のうち8 / 198のうち9）だった。もう1つは、`Add` の入口に止まった時刻と、`Add` が queue のロックを取った時刻が違うことである。入口に止まったあとロックを待つあいだに、ほかの worker の `Get` や `Done` が進む。
  - 分岐を観測する規則では、まとまった enqueue の数が、11回の送信のすべてで #L236 を通った回数と一致した（2回の実験とも）。replicas を2回続けて変えた送信 `cco1` では、15 と 11 のまとまりを数えた。ただし、この規則は enqueue を sync に結ぶ入力に #L236 の観測を使い、正解にも同じ #L236 の観測を使う。このため、この一致は規則が観測と矛盾しないこと（自己整合）を示すだけである。
  - そこで、#L236 も関連付けも使わない数と比べた。`Add` は要素を dirty に入れる（#L244）かまとめる（#L236）かのどちらかで、dirty に入れた要素は `Get` でちょうど1回 sync される（[下調べと実機で食い違った点](#下調べと実機で食い違った点)の #L246 の項）。このため、記録の期間に `Add` と sync が収まっていれば、キーごとの「`Add` の入口の数 − sync の入口の数」は、まとめた数に等しい。この数は、11回の送信のすべてで #L236 の観測と一致し、分岐を観測する規則の推定とも一致した（2回の実験とも 0/11 の食い違い）。前後関係だけの規則の推定とは 9/11 で食い違い、エラーを見つけられた。この確認は送信ごとのまとまりの数までで、どの enqueue がどの sync に結ばれたかの1つずつの正しさは確かめていない（[未実施の項目](#未実施の項目)）。
- ハンドラから enqueue への関連付けを前後関係だけで選ぶと、別の goroutine の同じキーの `Add` を選んだことが105回のうち0回 / 3回あった。
- キーと前後関係で結んだ道を、resourceVersion で検査した。ハンドラが受け取った Deployment か ReplicaSet の resourceVersion と、そこから enqueue、sync とたどった先で sync が lister から読んだ同じオブジェクトの resourceVersion を比べ、sync のバージョンのほうが古いものを数えた。どちらの規則でも 59 / 60 の道のうち 0 だった。ただし、この検査は仕組みの上でエラーを見つけられない。informer はキャッシュを更新してからハンドラに知らせる（[client-go/tools/cache/controller.go#L639-L649](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/controller.go?plain=1#L639-L649)）。関連付けはハンドラより後に始まった sync にしか結ばないので、誤った sync に結んでも、その sync が lister から読むバージョンはハンドラのバージョンより古くならない。実際に、前後関係だけの規則が別の goroutine の `Add` を3つ選んだ2回目の実験でも、0 だった。UID の照合も、同じキーなら同じオブジェクトを指すので、この実験（同じ名前のオブジェクトを消して作り直していない）ではエラーを見つけられない。このため、関連付けの独立の確認は、上のまとまりの数と、[未実施の項目](#未実施の項目)の別の観測に任せる。

### 案C で計測した値

| 値 | 1回目 / 2回目 |
| --- | --- |
| 要るステップ6つが1つのトレースにつながった送信 | 11/11 / 11/11 |
| トレースに混ざった関係のないステップ | 0 / 0 |
| 名前だけを変えた送信のうち、受入条件の定義で同じ形になった数の最大（並び / 種類ごとの数） | 1/10、3/10 / 1/10、4/10 |
| 名前だけを変えた送信のうち、提案の定義で同じ形になった数の最大 | 10/10 / 10/10 |
| 要るステップの数が送信で決まる数と一致した送信 | 10/10 / 10/10 |
| kube-controller-manager の POST の結果が監査ログと一致した数（ReplicaSet、Pod） | 11/11、35/35 / 11/11、34/34 |
| まとまった enqueue の数が観測と食い違った送信（前後関係だけの規則） | 9/11 / 9/11 |
| まとまった enqueue の数が観測と食い違った送信（分岐を観測する規則。入力と正解に同じ #L236 を使う自己整合） | 0/11 / 0/11 |
| まとまった enqueue の推定が、`Add` と sync の入口の数から数えた値と食い違った送信（前後関係だけの規則 / 分岐を観測する規則） | 9/11、0/11 / 9/11、0/11 |
| #L236 の観測が、`Add` と sync の入口の数から数えた値と食い違った送信 | 0/11 / 0/11 |
| ハンドラ、enqueue、sync とたどった道のうち、sync が読んだバージョンがハンドラのバージョンより古かった数（仕組みの上で常に 0 になる検査） | 0/59 / 0/60 |
| enqueue と sync が同じ回の停止で観測された関連付け | 8/201 / 9/198 |
| ハンドラと別の goroutine の `Add` を選んだ数（前後関係だけの規則） | 0/105 / 3/105 |
| tracepoint を置くのにかかった時間 | 1.57 秒 / 1.49 秒 |
| Delve をアタッチしていたあいだに止まった回数と、記録したイベントの数 | 530回、1601 / 503回、1597 |
| 所要時間の中央値（順に送ったとき） | 66.2 ms / 59.0 ms（Delve なしは 18.5 ms / 17.6 ms） |
| 所要時間の中央値（5つ同時に送ったとき） | 138.3 ms / 143.0 ms（Delve なしは 36.8 ms / 13.6 ms） |
| Delve（`dlv`）の RSS | 571 MiB / 575 MiB |

案C では、Delve をアタッチしていたあいだに11回送信した（順に5つ、同時に5つ、replicas を変えたもの1つ）。

## 案D: kube-apiserver の監査ログの OwnerReferences で関連付ける

下調べのあとで足した案である。Delve を使わず、kube-apiserver の監査ログだけで POST をたどる。

### 案D の仕組み

- kubectl の Deployment の POST のレスポンスに、Deployment の UID が入る。
- kube-controller-manager の ReplicaSet の POST のリクエストの OwnerReferences に Deployment の UID が入り、Pod の POST のリクエストの OwnerReferences に ReplicaSet の UID が入る（[sync.go#L209](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/sync.go?plain=1#L209)、[controller_utils.go#L585-L587](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/controller_utils.go?plain=1#L585-L587)）。監査ログを RequestResponse にすれば、リクエストとレスポンスの本文が残る。
- 監査ログの各行に Audit-ID と User-Agent（controller の名前）が入る。

### 案D の結果

試した内容: 監査ログの設定を、Deployment、ReplicaSet、Pod の作成だけ RequestResponse にした（[audit-policy.yaml](../../experiments/goroutine-corr/audit-policy.yaml)）。Delve をアタッチしない状態の送信（2回の実験で20回）で、Deployment の POST のレスポンスの UID から、OwnerReferences で ReplicaSet と Pod の POST をたどった（[internal/correlate/d.go](../../experiments/goroutine-corr/internal/correlate/d.go)）。

結果:

- 要件を満たさない。20回の送信のすべてで、ReplicaSet の POST 1つと Pod の POST 3つをたどれた。kube-controller-manager での受信と処理は監査ログに現れないので、要るステップ6つのうち4つにとどまる。workqueue のまとまりも見えない。
- Delve をアタッチしないので、kube-controller-manager の処理は遅くならない。

### 案D で計測した値

| 値 | 1回目 / 2回目 |
| --- | --- |
| 要るステップ6つのうち、たどれた数 | 4 / 4（10回の送信のすべてで） |
| 所要時間の中央値（順に送ったとき） | 18.5 ms / 17.6 ms |
| 所要時間の中央値（5つ同時に送ったとき） | 36.8 ms / 13.6 ms |

同時に送ったときの所要時間は、1回目と2回目で大きく違った。Delve なしの値は、ほかの案と比べるときの目安にとどめる。

## 案の比較

| 基準 | 案A（goroutine の ID） | 案B（ctx） | 案C（UID、resourceVersion、キー。分岐を観測する規則） | 案D（監査ログ） |
| --- | --- | --- | --- | --- |
| 要るステップ6つが1つのトレースにつながるか | つながらない。3つのまとまりに分かれ、1つのまとまりには最大3つ | つながらない。全送信が1つにまとまる | つながる（22/22） | つながらない。4つ（受信と処理が見えない） |
| 関係のない処理が混ざらないか | トークンの取得が混ざることがある | ほかの送信が混ざる | 混ざらない（リースの更新の要素も入らなかった） | 混ざらない |
| 根拠の値の種類と値を表示できるか | goroutine の ID だけ | ctx は区別に使えない。Audit-ID は表示できる | できる | OwnerReferences の UID と Audit-ID |
| 名前だけを変えた送信が、受入条件の定義で同じ形になるか | ならない（並び 1/10、2/10） | なる（10/10。全送信が同じ1つのトレース） | ならない（並び 1/10、1/10。種類ごとの数 3/10、4/10） | 比べていない（受信と処理が見えない） |
| 提案の定義で同じ形になるか | なる（10/10、10/10。トレースはつながっていない） | なる（10/10、10/10。全送信が同じ1つのトレース） | なる（10/10、10/10） | 比べていない |
| 要るステップの数が送信で決まる数と一致するか | 一致（10/10、10/10。採点用の正解で集めたまとまり） | 一致しない（0/10。受信と ReplicaSet の POST を観測しないので構造上いつも 0。混ざった根拠は Pod の作成が30） | 一致（10/10、10/10） | 比べていない |
| workqueue のまとまりを表示できるか | できない | できない | できる。数は #L236 の観測と、`Add` と sync の入口の数から数えた値の両方と 22/22 で一致 | できない |
| 順に送ったときの所要時間の中央値（Delve なしは 18.5 / 17.6 ms） | 31.4 / 41.1 ms（戻りの重複を含む） | 28.9 / 31.2 ms | 66.2 / 59.0 ms | 18.5 / 17.6 ms |
| 5つ同時に送ったときの所要時間の中央値（Delve なしは 36.8 / 13.6 ms） | 78.0 / 91.6 ms（戻りの重複を含む） | 68.0 / 55.3 ms | 138.3 / 143.0 ms | 36.8 / 13.6 ms |
| Delve の RSS | 510〜525 MiB | 496〜513 MiB | 571〜575 MiB | なし |
| 観測する位置の数 | 関数10（戻りを含めてアドレス62） | 関数4 | 関数5、行13 | なし |
| Kubernetes のバージョンが変わったときに直す箇所 | 関数名だけ | 関数名だけ | 行の13箇所（行番号が変わるたびに直す）と関数名。13箇所のうちハンドラの5箇所は、関数の入口の `obj` を読めれば関数名に置き換えられる（未確認） | 監査ログの設定だけ |
| eBPF に切り替えたときにも使えるか | 使える（Delve の eBPF のバックエンドも goroutine の ID を記録する） | 使えない（ctx が区別に使えない） | 行の tracepoint と、構造体の中の文字列を読む部分の作り直しが要る（推測） | Delve に依らない |

Delve なしの所要時間は、どちらの実験でも起動したばかりのクラスタで最初に測った値である（[実機で試した方法](#実機で試した方法)）。

kube-controller-manager の RSS の、アタッチの前後の増え方は次のとおりだった。

- `results/run4` と `results/run5` の案A、案B、案C（Delve なしのあとに測った）: 1.3〜4.1 MiB
- `results/run3` の案A と `results/ctxprobe` の案B（起動したばかりのクラスタで最初に測った）: 8.1 MiB、9.5 MiB
- Delve なし（起動したばかりのクラスタで最初に測った）: 11.3 MiB / 9.4 MiB

増え方は、案の違いよりも、起動したばかりのクラスタで最初に測ったかどうかで分かれた。このため、追跡による RSS の増え方は見分けられなかった。

### 実装と保守の手間の評価の前提

上の表の「直す箇所」は、ハンドラの5箇所を行に置いたことを前提にしている。行に置いたのは、`addDeployment` の入口で `obj` を読めなかったためである（[下調べと実機で食い違った点](#下調べと実機で食い違った点)）。同じバイナリのほかの位置ではインターフェースの値を具象型まで読めたので、入口の `obj` を読めない原因が分かれば、ハンドラの5箇所は関数の入口に置けて、行は8箇所に減る見込みである（推測。試していない）。

## 形の定義の提案

受入条件の言葉「同じ形のトレース」は、コンポーネントとステップの種類の並びが一致するトレースと定義している（[受入条件で使う言葉](../requirements.md#受入条件で使う言葉)）。実機では、名前だけを変えた送信でも、status の更新と enqueue の重なり方で sync の回数が変わり、Pod の POST の子 goroutine どうしの順序も変わった。このため、今の定義では案A と案C は「5回とも同じ形」を満たさない。案B は、全送信が同じ1つのトレースになるので、今の定義でも満たしてしまう。

定義を次のように変えることを提案する。要件の変更はこの実験では行わず、別の Issue で判断する。

- ステップの種類ごとの数を比べる。受信、ReplicaSet と Pod のハンドラ、ReplicaSet の POST、Pod の POST 3つなど、送信で数が決まるものは数まで一致させる。
- Deployment controller と ReplicaSet controller の sync の繰り返しと、workqueue の中の処理だけは、数を比べずに「1回以上」にまとめる。sync の繰り返しには、sync の入口と戻り、sync が読んだオブジェクト、sync の中の status の更新を含める。workqueue の中の処理は、Add の中の分岐（まとめる、積む、積み直す）である（[internal/correlate/correlate.go](../../experiments/goroutine-corr/internal/correlate/correlate.go) の `repeatKinds`）。
- Deployment の更新を受けたハンドラ（`dcUpdateDeployment`）と enqueue（`qAdd`、案A の `dcEnqueue`）は、まとめずに数を比べる。実機では、これらの数は名前だけを変えた送信のあいだで変わらなかった。案C の名前を変えた20回の送信（2回分）では、どれも `dcUpdateDeployment` が3、`qAdd` が9だった。案A の30回の送信（`results/run3` を含む3回分）では、どれも `dcEnqueue` が1だった。workqueue でまとまって変わるのは sync の回数で、ハンドラと enqueue の数は受け取った変更の数で決まるためである。まとめないことで、利用者の spec の変更（scale など）の回数の違いを形の違いとして見分けられる。前回の集計ではこの3つもまとめていたが、まとめなくても結果（案C と案B は 10/10、案A は 10/10 と `results/run3` の 9/10）は変わらなかったので、まとめない方を提案する。
- 並びではなく、種類ごとの数の集合で比べる。上のまとめ方をしたうえで種類を観測した順に並べると、案C の10回の送信は10通りに分かれた（1/10 / 1/10。案A は 4/10 / 2/10）。子 goroutine どうしの順序に加えて、ハンドラと worker の goroutine のあいだの順序も揺れるためである。
- 形とは別に、要るステップの数が送信で決まる数と一致するかを確かめる。全送信が混ざったトレースは、形が互いに一致しても、この確認で見分けられる。
- sync の回数やまとまった enqueue の数は、形とは別に、トレースごとの値として表示する。

この定義で集計し直した結果は次のとおりである。

- 案C: 10/10 / 10/10 で一致し、要るステップの数も 10/10 / 10/10 で一致した。
- 案A: 10/10 / 10/10 で一致した。トークンの取得が混ざった `results/run3` の最初の送信だけは形が変わった（9/10）。ただし、案A の送信ごとのトレースは採点用の正解で集めたまとまりで、つながってはいない。
- 案B: 10/10 / 10/10 で一致したが、要るステップの数は 0/10 / 0/10 で一致しなかった。この 0/10 は、案B が受信と ReplicaSet の POST を観測しないために構造上いつも 0 になる値で、混ざり方を測ったものではない（[案B の結果](#案b-の結果)の注）。混ざったことの根拠は、Pod の作成が30だったことである。

形の一致だけでは、案を見分けられなかった。案A と案C はどちらも一致し、案B も一致した。案を見分けたのは、「1つのトレースにつながる」の行（案A は3つのまとまりに分かれる）と、要るステップの数の確認（案B は一致しない）である。単体テストでは、この定義が、Pod の POST が1つ足りないトレースと ReplicaSet の POST がないトレースを、欠けていないトレースと別の形にすることを確かめた（`TestC_NormShapeDetectsBrokenTraces`）。sync の回数だけが違うトレースは同じ形にすることも確かめた（`TestC_FiveRenamedSendsWithVaryingSyncs`。フェイクの記録でも、実機と同じく Deployment の更新のハンドラと enqueue の数は送信によらず同じにし、まとまる数で sync の回数を4〜9回に変えた）。Pod の作成、Pod のハンドラ、Deployment の更新のハンドラ、enqueue の数が変わると形が変わり、sync の回数が変わっても形が変わらないこと（`TestNormShapeCountsOnlyNonRepeatedKinds`）と、ほかの送信のステップが混ざると形が変わること（`TestShapeIncludesForeignSteps`）も確かめた。前回の提案（関連付けの両端の種類の対の集合）は、繰り返しをすべてまとめるので、欠けたトレースも同じ形にしてしまい、取り下げた。

## 選んだ案と理由

どの案も、受入条件のすべての行は満たさなかった（「5回とも同じ形」の行は、案A と案C が満たさず、案B は全送信が混ざった同じトレースになったために満たしただけだった）。このため、次の選択と[形の定義の提案](#形の定義の提案)を、比べた結果を添えて相談した。相談の結果、案C に決めた（2026-12-07）。形の定義は、提案をもとに要件を変える（#65、PR #66）。要件の定義では、sync の繰り返しと workqueue の中の処理だけを「1回以上」にまとめ、送信で数が決まるステップがそろっていることを確かめる。

案C の「分岐を観測する規則」を関連付けの方法にする。この規則は、ハンドラから enqueue への関連付けだけに goroutine の ID（案A）を使う。kube-apiserver との往復は、案C の UID と resourceVersion で監査ログに結び、Audit-ID（案B と案D で使った値）を根拠として表示する。

- 受入条件の5行のうち4行を満たしたのは案C だけだった。2回の実験の22回の送信のすべてで、kube-controller-manager での受信と処理、ReplicaSet の POST、Pod の POST 3つが、kubectl の POST のレスポンスから1つのトレースにつながり、関係のない処理は混ざらなかった。各関連付けに根拠の値の種類と値が付いた。workqueue のまとまりの数は、#L236 の観測とも、`Add` と sync の入口の数から数えた値とも一致した。
- 残る1行「5回とも同じ形」は、案A と案C は今の定義では満たさなかった。案B は満たしたが、全送信が1つに混ざったトレースが同じだったためである。[形の定義の提案](#形の定義の提案)の定義では、案A、案B、案C のすべてが満たした。この行だけでは案を見分けられないので、要るステップの数の確認と組み合わせることを提案する。その組み合わせを満たしたのは案A と案C で、案A は1つのトレースにつながらない。
- 案A は、goroutine の中と、`parentGoid` でたどれる親子のあいだでは正しく働いた（子 goroutine の Pod の作成 60/60）。ただし workqueue と informer の受け渡しで切れるので、要るステップ6つを集めるには3つのまとまりが要った。案C の中でも、ハンドラから enqueue への関連付けを前後関係だけで選ぶと誤ることがあった（105のうち0 / 3）ので、そこには goroutine の ID を使う。
- 案C は、ReplicaSet controller の sync と Pod の POST の子 goroutine を、OwnerReferences の UID と、次の sync までという前後関係で結んでいる。ここに案A の `parentGoid` を組み合わせれば、子 goroutine を起こした sync の1回を直接決められる見込みである。ただし案C の tracepoint は `parentGoid` を読んでいないので、組み合わせた規則は試していない（[未実施の項目](#未実施の項目)）。
- 案B の ctx は、観測したすべての処理で同じ値だったので、関連付けには使わない。
- 案D は Delve を使わずに POST をたどれるが、kube-controller-manager の中の受信と処理が見えないので、それだけでは要件を満たさない。kube-apiserver 側の根拠（Audit-ID）の表示に使う。
- 前後関係だけの規則は、Delve の1回の停止の中の前後が分からないことと、`Add` の入口とロックを取る時刻のずれのために、workqueue のまとまりの数が #L236 の観測と食い違った（11回のうち9回）。queue のロックの中の行を観測する規則では食い違わなかった。

要件の「goroutine による関連付け」は、Deployment と ReplicaSet の controller では「goroutine の中と、goroutine の生成元をたどる範囲で成り立つ」。kube-controller-manager の中のステップを1つのトレースにまとめるには、UID、resourceVersion、キーと、workqueue の中の分岐の観測との組み合わせが要る。

選んだ案で引き受けること:

- 追跡で遅くなる。順に送ったときの所要時間の中央値は、Delve なしの 18 ms 前後から 60 ms 前後になった。止まった回数は送信1つあたり約46〜48回だった（ほかの controller の queue の `Add` などで止まった回を含む）。
- 13箇所の行に tracepoint を置くので、Kubernetes のバージョンを変えるたびに行番号を確かめ直す。このうちハンドラの5箇所は、`addDeployment` の入口で `obj` を読めなかったために行に置いた。入口の `obj` を読めるようになれば、関数の入口に置き直せる。
- eBPF に切り替えるときは、行の tracepoint と、`ObjectMeta` の中の文字列を読む部分を作り直す必要がある見込みである（推測。[追跡の負荷の比較](0004-tracing-overhead.md)で確かめる）。

## 未実施の項目

次の項目は、クラスタでの測り直しが要るので、この実験では行っていない。

- `addDeployment` などのハンドラの入口で、`obj` をほかの式や `LoadArgs` の設定で読み直す。読めれば、案C のハンドラの5箇所の行を関数の入口に置き直せる。
- `(*Typed[go.shape.string]).Add` と [queue.go#L246](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L246) の tracepoint が止まらなかった原因を、Delve の `funcs` と位置の表示で確かめる。
- tracepoint 1回あたりの停止時間と、`LoadArgs` のたどる回数ごとの比較（案A、案B、案C の計画にあった値）。
- 案A の戻りの tracepoint を1つ（`ret` か `deferreturn` のどちらか）にして、停止回数と所要時間を測り直す。
- Delve なしを測る順序を入れ替える（たとえば案を測ったあとに Delve なしを測る）か、Delve なしの前にクラスタを温める送信を入れて、所要時間と RSS の基準を測り直す。
- 案C の tracepoint で `runtime.curg.parentGoid` も読み、ReplicaSet controller の sync と Pod の POST の子 goroutine を `parentGoid` で結ぶ規則を組み合わせて試す。
- どの enqueue がどの sync に結ばれたかを、1つずつ別の観測で確かめる。まとまりの数は `Add` と sync の入口の数で確かめたが、結び先の1つずつの正しさは確かめていない。たとえば、`Get` の戻り値と、`Add` の入口で `q.dirty` と `q.processing` にキーがあるかを読み、ロックを取る前後の食い違いがない場面（送信を1つずつ十分に間を空けて送る）での結び先と比べる。resourceVersion と UID の照合は、仕組みの上でこの確認に使えない（[案C の結果](#案c-の結果)）。
- 受入条件の定義を変えたあとで、名前だけを変えた送信の形を、新しい定義で比べ直す。
