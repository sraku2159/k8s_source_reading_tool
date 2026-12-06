# 0005 ブレークポイントで止めたときのリース

- 関係する Issue: #6
- 状態: 下調べ済み（実機での試行待ち）
- 試した環境: 未実施。下調べは、Kubernetes v1.36.0 のソース（コミット `ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）と、Delve の公式リポジトリのドキュメント（master）を読んで行った。

要件の「[ブレークポイントで止めたときに、リースが切れて落ちないか](../requirements.md#実装の前に確かめること)」を確かめる。対象の受入条件は「[データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)」の「ブラウザから syncDeployment にブレークポイントを設定して、Deployment を送信する」の行で、止めている時間にかかわらず、続きを実行するとトレースが最後まで表示されることを求めている。

## 比べる基準

- 要件を満たすか: 止めていられる時間と、続きを実行したあとにトレースが最後まで表示されるか。止める前と同じ形のトレースになるか。
- 計測した値: 止めていられる時間、続きを実行してからトレースの最後のステップまでの時間、プロセスの終了の有無と終了コード。
- 実装と保守の手間: 起動の設定の変更の量、ビルドし直しや再起動の手順への影響、既定の設定との違い。

## 前提

### Delve で止めたときの goroutine

- Delve はブレークポイントに当たると、対象のプロセスのすべてのスレッドを止める。[Delve の Client HowTo](https://github.com/go-delve/delve/blob/master/Documentation/api/ClientHowto.md) の「Dealing with simultaneous breakpoints」に、ブレークポイントに当たってから "the debugger finishes stopping all threads of the inferior process" までのあいだに、ほかの goroutine も同時にブレークポイントに当たりうると書かれている。DAP のサーバーも、止まったときに `AllThreadsStopped: true` を返す（[service/dap/server.go](https://github.com/go-delve/delve/blob/master/service/dap/server.go)）。
- 再開もプロセス全体の単位で行う。同じドキュメントの「Special continue commands and asynchronous breakpoints」に "it is not possible for a debugger to resume a single goroutine" と書かれている。公式ドキュメントに書かれている止め方は、すべてのスレッドを止める方法だけで、non-stop モード（一部の goroutine を動かしたまま止めるモード）は見当たらない。
- `next`、`step`、`stepout` は、すべての goroutine を動かしてから止め直す（同じ節）。止めたあとに1行ずつ進めると、そのたびにリースの更新などのほかの goroutine も少し進む。
- Go のタイマーは単調増加の時計で測る。Linux の `CLOCK_MONOTONIC` は止めたプロセスでも進むので、止めているあいだに期限を迎えたタイマーやコンテキストは、続きを実行した直後にまとめて発火する。止めたプロセスの中では、止めているあいだは何も起きず、影響は続きを実行したときに出る。

### leader election の既定値

| 設定 | 既定値 | 根拠 |
| --- | --- | --- |
| `--leader-elect` | `true` | [component-base の defaults.go#L51-L53](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go?plain=1#L51-L53) |
| `--leader-elect-lease-duration` | 15秒 | [defaults.go#L37-L39](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go?plain=1#L37-L39) |
| `--leader-elect-renew-deadline` | 10秒 | [defaults.go#L40-L42](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go?plain=1#L40-L42) |
| `--leader-elect-retry-period` | 2秒 | [defaults.go#L43-L45](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go?plain=1#L43-L45) |
| ロックの種類 | `leases` | kube-controller-manager は [controller-manager の defaults.go#L41-L50](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/controller-manager/config/v1alpha1/defaults.go?plain=1#L41-L50)、kube-scheduler は [options.go#L108-L116](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/options/options.go?plain=1#L108-L116) |
| Lease の場所 | `kube-system/kube-controller-manager`、`kube-system/kube-scheduler` | [kube-controller-manager の options.go#L248-L249](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/options/options.go?plain=1#L248-L249)、[kube-scheduler の options.go#L114-L115](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/options/options.go?plain=1#L114-L115) |
| リースの更新のリクエストのタイムアウト | renew deadline の半分（既定で5秒） | [resourcelock/interface.go#L144-L151](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/resourcelock/interface.go?plain=1#L144-L151) |
| `CoordinatedLeaderElection` | 無効（Beta） | [pkg/features/kube_features.go#L2232-L2235](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L2232-L2235) |
| `ControllerManagerReleaseLeaderElectionLockOnExit` | 無効（Alpha、1.36 で追加） | [controller-manager の kube_features.go#L63-L65](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/controller-manager/pkg/features/kube_features.go?plain=1#L63-L65) |

`--leader-elect-lease-duration` の説明には「リーダーが止まってから、ほかの候補に置き換えられるまでの最長の時間」と書かれている（[leaderelectionconfig.go#L30-L35](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/options/leaderelectionconfig.go?plain=1#L30-L35)）。kaidoku-dev はフェーズ1で kube-controller-manager と kube-scheduler を1つずつ動かすので、リースが切れても持ち主は変わらない。止めて困るのは、リースが切れることそのものより、続きを実行したときに更新の失敗と判定されてプロセスが終わることである。

なお、[hack/local-up-cluster.sh#L102](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L102) は `LEADER_ELECT=false` を既定にして、kube-controller-manager（[#L794](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L794)）と kube-scheduler（[#L1121](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L1121)）を leader election なしで起動している。

### リースの更新が失敗したときの動き

- `Run` は、リースを取ったあと `renew` を呼び、`renew` が戻ると `defer` で `OnStoppedLeading` を呼ぶ（[leaderelection.go#L211-L222](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L211-L222)）。
- `renew` は retry period ごとに、renew deadline を期限にした `PollUntilContextTimeout` を回す。期限までに更新できなければ `Failed to renew lease` を出してループを抜ける（[leaderelection.go#L279-L306](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L279-L306)）。期限のコンテキストは、1回の更新の繰り返しを始めるたびに作り直す（[poll.go#L45-L49](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/util/wait/poll.go?plain=1#L45-L49)）。最初の1回は期限にかかわらず呼ばれ、2回目からは毎回、期限を過ぎていないかを確かめる（[loop.go#L50-L80](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/util/wait/loop.go?plain=1#L50-L80)）。
- kube-controller-manager の `OnStoppedLeading` は、`ControllerManagerReleaseLeaderElectionLockOnExit` が無効（既定）なら `klog.FlushAndExit(klog.ExitFlushTimeout, 1)` でプロセスを終える（[controllermanager.go#L412-L417](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L412-L417)）。
- kube-scheduler の `OnStoppedLeading` は、終了を頼まれたのでなければ `Leaderelection lost` を出して終了コード1で終わる（[server.go#L319-L331](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/server.go?plain=1#L319-L331)）。

### 続きを実行したときのリースの更新

止めた瞬間に、リースを更新する goroutine がどこにいたかで結果が分かれる。以下はソースを読んだうえでの推測で、実機で確かめる。

- 次の更新を待って眠っていた場合（更新のリクエストは数ミリ秒で終わるので、ほとんどの場合はこちらになると見ている）: 続きを実行すると待ちのタイマーがすぐに発火し、新しい期限で更新を始める（[backoff.go#L171-L173](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/util/wait/backoff.go?plain=1#L171-L173)）。15秒より長く止めていれば楽観的な更新の条件（[leaderelection.go#L444](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L444)）から外れて、Lease を取得し直す道に進む。Lease の持ち主は自分のままなので、そのまま更新できる（[leaderelection.go#L458-L502](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L458-L502)）。止めていた時間が長くても、プロセスは動き続ける。
- 更新の途中だった場合（更新のリクエストを送っている最中か、失敗して次の再試行を待っている最中）: 期限のコンテキストは止める前に作られているので、renew deadline（10秒）より長く止めると、続きを実行した直後に期限切れになる。更新は失敗し、`OnStoppedLeading` でプロセスが終わる。この場合は `tryAcquireOrRenew` にブレークポイントを置けば、狙って起こせる。

## 止めたときに起きること

コンポーネントはそれぞれ1つずつ、Node は KWOK などで模擬し、設定は既定値という前提で書く。「推測」と書いた行は、ソースから読み取った見込みで、実機で確かめる。

### kube-controller-manager を止めたとき

| 止めてからの時間 | 起きること | 根拠 |
| --- | --- | --- |
| 0秒 | すべての goroutine が止まる。syncDeployment を回す5つの worker も、ほかの controller も、リースの更新も止まる。`/healthz` にも応答しなくなる（推測: 接続はカーネルが受け付け、応答が返らない） | [Delve の Client HowTo](https://github.com/go-delve/delve/blob/master/Documentation/api/ClientHowto.md)、[deployment の defaults.go#L33-L35](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/config/v1alpha1/defaults.go?plain=1#L33-L35) |
| 約13〜15秒 | Lease `kube-system/kube-controller-manager` の `renewTime` から15秒が過ぎ、ほかの候補から見て期限切れになる。候補はこのプロセスだけなので、Lease は持ち主が自分のまま残る。`CoordinatedLeaderElection` は既定で無効なので、kube-apiserver が持ち主を選び直す処理も動いていない | [leaderelection.go#L480-L483](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L480-L483)、[controllermanager.go#L345](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L345) |
| 約35秒以降 | 続きを実行してからリースを更新できるまでのあいだ、`/healthz` の `leaderElection` は失敗を返す（最後に更新を確認してから15秒＋20秒）。フェーズ1では kubelet を動かさないので、`/healthz` が失敗してもプロセスは動き続ける | [controllermanager.go#L227-L231](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L227-L231)、[leaderelection.go#L516-L534](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L516-L534) |
| 50秒以降 | 推測: 続きを実行した直後、informer がたまっていた Node の Lease の更新を反映するより先に `monitorNodeHealth` が動くと、Node の Lease が50秒以上更新されていないと判定して、Node の状態を `Unknown` にする。`Unknown` になると `node.kubernetes.io/unreachable` の NoSchedule の taint が付き、kube-scheduler がその Node に Pod を割り当てなくなる。Node が1台だけなら全体が止まったと判定して退避は止めるが、NoSchedule の taint は Node の状態が戻るまで残る | [node_lifecycle_controller.go#L911-L921](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L911-L921)、[#L523-L544](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L523-L544)、[#L1020-L1036](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L1020-L1036)、[nodelifecycle の defaults.go#L45-L47](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/config/v1alpha1/defaults.go?plain=1#L45-L47)、監視の間隔5秒は [cloud-provider の defaults.go#L59-L60](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/cloud-provider/config/v1alpha1/defaults.go?plain=1#L59-L60) |
| 5〜10分 | kube-apiserver が watch を `timeoutSeconds`（5分から10分のあいだの乱数）で閉じる。続きを実行すると reflector が watch を張り直し、`resourceVersion` が古すぎれば一覧を取り直す | [reflector.go#L57-L58](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/reflector.go?plain=1#L57-L58)、[#L588-L597](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/cache/reflector.go?plain=1#L588-L597) |
| 送り先が詰まったとき | kube-apiserver は watch ごとのバッファ（小さなクラスタでは10件程度）と HTTP/2 の送信が詰まると、最大100ミリ秒待ってから watch を閉じる（`Forcing ... watcher close due to unresponsiveness`、`-v=1` 以上で出る）。続きを実行すると、reflector が張り直す。推測: 送ったデータが少ない場合は、TCP と HTTP/2 のバッファに収まり、閉じられない | [cache_watcher.go#L169-L220](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/storage/cacher/cache_watcher.go?plain=1#L169-L220)、[cacher.go#L1015-L1033](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/storage/cacher/cacher.go?plain=1#L1015-L1033)、[time_budget.go#L26-L29](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/storage/cacher/time_budget.go?plain=1#L26-L29)、[watch_cache.go#L824-L865](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/storage/cacher/watch_cache.go?plain=1#L824-L865) |
| 続きを実行したとき | [続きを実行したときのリースの更新](#続きを実行したときのリースの更新)のとおり。ほとんどの場合は更新に成功して動き続け、更新の途中で止めていて10秒より長く止めた場合は終了コード1で終わる | [leaderelection.go#L279-L306](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L279-L306)、[controllermanager.go#L412-L417](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L412-L417) |

kube-apiserver の HTTP/2 サーバーの `IdleTimeout`（90秒）は、watch が開いている接続には効かない（[secure_serving.go#L174-L189](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/server/secure_serving.go?plain=1#L174-L189)）。止めたプロセスに向けた接続を kube-apiserver の側から切る仕組みは、上の表の watch のタイムアウトと、詰まった watch を閉じる仕組みである。

### kube-scheduler を止めたとき

| 止めてからの時間 | 起きること | 根拠 |
| --- | --- | --- |
| 0秒 | すべての goroutine が止まる。新しく作られた Pod は Pending のまま残る | [Delve の Client HowTo](https://github.com/go-delve/delve/blob/master/Documentation/api/ClientHowto.md) |
| 約13〜15秒 | Lease `kube-system/kube-scheduler` がほかの候補から見て期限切れになる。候補はこのプロセスだけなので、Lease は持ち主が自分のまま残る | [leaderelection.go#L480-L483](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L480-L483) |
| 約35秒以降 | 続きを実行してからリースを更新できるまで、`/healthz` と `/readyz` の `leaderElection` が失敗を返す | [server.go#L201-L204](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/server.go?plain=1#L201-L204)、[options.go#L375](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/options/options.go?plain=1#L375) |
| 5〜10分 | watch のタイムアウトと、詰まった watch を閉じる仕組みは kube-controller-manager と同じ | 上の表と同じ |
| 続きを実行したとき | kube-controller-manager と同じく、ほとんどの場合は更新に成功して動き続け、たまっていた Pod を割り当てる。更新の途中で止めていて10秒より長く止めた場合は、`Leaderelection lost` を出して終了コード1で終わる | [server.go#L319-L331](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/server.go?plain=1#L319-L331) |

Node の状態を判定するのは kube-controller-manager の node lifecycle controller なので、kube-scheduler を止めても Node の状態はそのまま保たれる。

### kube-apiserver を止めたとき

| 止めてからの時間 | 起きること | 根拠 |
| --- | --- | --- |
| 0秒 | すべてのリクエストに応答しなくなる。推測: TCP の接続はカーネルが受け付けたまま残る | [Delve の Client HowTo](https://github.com/go-delve/delve/blob/master/Documentation/api/ClientHowto.md) |
| 2秒以内 | kube-controller-manager と kube-scheduler が次のリースの更新を始め、応答を待ち続ける | [leaderelection.go#L279-L306](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L279-L306) |
| 約7秒 | 更新のリクエストが、リースのクライアントのタイムアウト（5秒）で失敗する。retry period ごとに再試行する | [resourcelock/interface.go#L147-L151](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/resourcelock/interface.go?plain=1#L147-L151) |
| 約10〜12秒 | 更新を始めてから renew deadline（10秒）が過ぎ、`Failed to renew lease` を出す。kube-controller-manager も kube-scheduler も終了コード1で終わる | [leaderelection.go#L285](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L285)、[controllermanager.go#L412-L417](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L412-L417)、[server.go#L319-L331](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/server.go?plain=1#L319-L331) |
| 15秒 | kube-apiserver が etcd に書いた自分のアドレスの登録（`kubernetes` Service のエンドポイント用、TTL 15秒）が etcd で消える。続きを実行すると、10秒ごとの調整で登録し直す。推測: kube-apiserver が1つなので、目に見える影響は出ない | [instance.go#L111-L115](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controlplane/instance.go?plain=1#L111-L115) |
| 約45秒 | kube-controller-manager などが生き残っている場合（leader election を無効にしたときなど）、client-go の HTTP/2 の死活確認（読み取りが30秒途絶えたら ping を送り、15秒で応答がなければ切る）で接続を切り、watch を張り直そうとする | [http.go#L146-L176](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/util/net/http.go?plain=1#L146-L176)、[#L191-L192](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/util/net/http.go?plain=1#L191-L192) |
| 50秒以降 | kube-controller-manager が生き残っている場合、模擬した Node の Lease の更新が届かないので、node lifecycle controller が Node を `Unknown` にしようとする。推測: その書き込みも kube-apiserver が止まっているあいだは届かず、続きを実行した直後に、Node の Lease の更新と書き込みのどちらが先に届くかで結果が変わる | [node_lifecycle_controller.go#L911-L921](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L911-L921) |
| 60秒以降 | 推測: 止める前に受け付けていたリクエストは、続きを実行した直後に `--request-timeout`（60秒）を過ぎたものとして扱われ、タイムアウトを返す | [config.go#L453-L454](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/server/config.go?plain=1#L453-L454) |

etcd は動き続ける。推測: kube-apiserver から etcd への watch は、止めているあいだに etcd の側で送り先が詰まるが、kube-apiserver の圧縮（compaction）も止まっているので、続きを実行したあとに追いつける。etcd の側の動きは今回のソースの範囲（Kubernetes のリポジトリ）の外なので、実機で確かめる。

## 案A: leader election を無効にする

- 仕組み: kube-controller-manager と kube-scheduler を `--leader-elect=false` で起動する。kube-controller-manager は leader election を通らずに controller を直接動かす（[controllermanager.go#L300-L305](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L300-L305)）。kube-scheduler も Lease を使わずに動く（[server.go#L343-L345](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/server.go?plain=1#L343-L345)）。kube-scheduler を `--config` で起動する場合も、コマンドラインの `--leader-elect` が設定ファイルより優先される（[options.go#L165-L194](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/options/options.go?plain=1#L165-L194)、[#L225-L236](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/options/options.go?plain=1#L225-L236)）。`/healthz` から `leaderElection` の確認も外れる（[controllermanager.go#L227-L231](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L227-L231)、[server.go#L201-L204](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/server.go?plain=1#L201-L204)）。
- 要件を満たす見込み: kube-controller-manager と kube-scheduler を止めるかぎり、満たす見込みが高い。リースの更新の失敗でプロセスが終わる道そのものがなくなるので、止めていられる時間に上限がない。kube-apiserver を止めても、kube-controller-manager と kube-scheduler は終わらずに再接続を待つ。ただし、kube-controller-manager を50秒より長く止めたときの Node の状態の変化（[kube-controller-manager を止めたとき](#kube-controller-manager-を止めたとき)の表）は残る。
- 副作用:
  - 既定の設定（`--leader-elect=true`）と違う起動になる。要件の「最初はデフォルトの設定で起動します」から外れるので、この案を選ぶなら要件の変更を提案する。hack/local-up-cluster.sh も同じく無効で起動している。
  - Lease `kube-system/kube-controller-manager` と `kube-system/kube-scheduler` の更新がなくなる。トレースに混ざる処理が減る一方で、leader election の処理を読みたい執筆者は、その処理をこの道具で追えなくなる。受入条件の「送信中に起きるリースの更新などの処理を確認する」は、模擬した Node の Lease の更新で確かめることになる。
  - 推測: syncDeployment から先の処理は leader election の有無で変わらないので、Deployment を送ったときのトレースの形は変わらない。起動の途中の処理（リースを取ってから controller を動かす部分）だけが変わる。
  - kube-controller-manager をビルドし直して再起動したとき、リースの取り直しを待たずにすぐ controller が動き出す。
- 試す手順:
  1. `make WHAT="cmd/kube-apiserver cmd/kube-controller-manager cmd/kube-scheduler" DBG=1` でビルドし、KWOK で Node を1台模擬したクラスタを起動する。
  2. kube-controller-manager を Delve の下で起動する: `dlv exec --headless --listen=127.0.0.1:2345 --api-version=2 --accept-multiclient --continue _output/bin/kube-controller-manager -- --kubeconfig=<kubeconfig> --leader-elect=false --v=2`。kube-scheduler も `--leader-elect=false` で起動する。
  3. `dlv connect 127.0.0.1:2345` でつなぎ、`break k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment`、`continue` を実行する（[deployment_controller.go#L589](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L589)）。
  4. `kubectl apply -f deployment.yaml` で replicas: 3 の Deployment を送り、止まったことを確かめる。
  5. 15秒、60秒、300秒、900秒、3600秒のそれぞれで止めたまま待ち、`continue` で続きを実行する。
  6. `pgrep -f kube-controller-manager` で生きているか、`kubectl get rs,pods -o wide` で Pod が Node に割り当てられたか、`kubectl get node -o jsonpath='{.items[*].spec.taints}'` で taint が付いていないかを確かめる。kube-apiserver のログで `Forcing .* watcher close due to unresponsiveness` を数える（kube-apiserver は `--v=1` 以上で起動しておく）。
  7. kube-apiserver を Delve の下で起動し、`halt` で300秒止めてから `continue` し、kube-controller-manager と kube-scheduler が生き残るか、そのあとに送った Deployment のトレースが最後まで出るかを確かめる。
- 計測する値: 止めていられる時間（止めた長さごとに、プロセスが生き残ったか）、続きを実行してからトレースの最後のステップ（binding の POST の3回目）までの時間、止めなかったときと同じ形のトレースになったか、Node の状態と taint の変化、watch が閉じられた件数。
- 結果: 未実施
- 計測した値: 未実施

## 案B: リースの期間を延ばす

- 仕組み: `--leader-elect-lease-duration`、`--leader-elect-renew-deadline` を止めていたい時間より長くする。例: `--leader-elect-lease-duration=3600s --leader-elect-renew-deadline=3000s --leader-elect-retry-period=2s`。lease duration は renew deadline より長く、renew deadline は retry period の1.2倍より長くする必要がある（[leaderelection.go#L77-L82](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L77-L82)、[validation.go#L48-L50](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/validation/validation.go?plain=1#L48-L50)）。検査するのは大小関係だけである。更新の途中で止めても、止めた時間が renew deadline より短ければ、続きを実行したあとの再試行が期限に間に合う（[leaderelection.go#L285-L296](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L285-L296)）。
- 要件を満たす見込み: renew deadline より短く止めるかぎり、満たす見込みが高い。止めていられる時間の上限は renew deadline で決まる。kube-apiserver を止めた場合も、renew deadline より短ければ kube-controller-manager と kube-scheduler は生き残る。Node の状態の変化は案Aと同じく残る。
- 副作用:
  - leader election の処理は既定と同じ道を通るので、leader election を読む執筆者もこの処理を追える。リースの更新は既定と同じ2秒ごとに起き、トレースに混ざる処理も既定と同じになる。Lease の `spec.leaseDurationSeconds` は3600になる（[leaderelection.go#L435-L440](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L435-L440)）。
  - リースのクライアントのタイムアウトが renew deadline の半分（例では1500秒）になる（[resourcelock/interface.go#L147-L151](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/resourcelock/interface.go?plain=1#L147-L151)）。kube-apiserver が本当に落ちたときも、kube-controller-manager は長く動き続ける。本番とは違う動きになる。
  - kube-controller-manager をビルドし直して再起動すると、新しいプロセスは別の ID（ホスト名と UUID）で起動する（[controllermanager.go#L307-L313](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L307-L313)）。kube-controller-manager は既定では終わるときに Lease を手放さないので（[controllermanager.go#L863](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L863)）、新しいプロセスは古い Lease の期限（例では最大3600秒）が切れるのを待ってから controller を動かす（[leaderelection.go#L120-L133](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L120-L133)、[#L480-L483](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L480-L483)）。受入条件の「kube-controller-manager の詳細ページで設定値を1つ変え、ビルドボタンを押す」を満たすには、再起動の前に道具が Lease を消すか、Alpha の `ControllerManagerReleaseLeaderElectionLockOnExit` を有効にして、終わるときに Lease を手放させる（[leaderelection.go#L308-L311](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L308-L311)、[#L333-L340](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L333-L340)、[controllermanager.go#L159-L161](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L159-L161)）。kube-scheduler は `ReleaseOnCancel: true` なので、SIGTERM で終わらせれば Lease を手放す（[options.go#L370-L378](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/options/options.go?plain=1#L370-L378)）。
  - 既定の設定と違う起動になる点は案Aと同じで、要件の変更の提案が要る。
- 試す手順:
  1. 案Aの手順1〜4を、`--leader-elect-lease-duration=3600s --leader-elect-renew-deadline=3000s --leader-elect-retry-period=2s` を付けて行う。
  2. 止めているあいだ `kubectl -n kube-system get lease kube-controller-manager -o jsonpath='{.spec.holderIdentity} {.spec.renewTime} {.spec.leaseDurationSeconds}{"\n"}'` で Lease を見る。
  3. 15秒、60秒、300秒、900秒、3600秒のそれぞれで止めたあと `continue` し、案Aの手順6と同じことを確かめる。
  4. 最悪の場合を狙って起こす: `break k8s.io/client-go/tools/leaderelection.(*LeaderElector).tryAcquireOrRenew` で更新の途中で止め、renew deadline より短い時間（60秒）と長い時間（3100秒）で止めてから `clearall` と `continue` を実行し、プロセスが生き残るかを確かめる。
  5. kube-controller-manager を SIGTERM で止めて起動し直し、controller が動き出すまでの時間を測る。Lease を `kubectl -n kube-system delete lease kube-controller-manager` で消してから起動し直した場合と比べる。
- 計測する値: 止めていられる時間、更新の途中で止めたときに生き残る時間の上限、続きを実行してからトレースの最後のステップまでの時間、トレースの形、起動し直してから controller が動き出すまでの時間。
- 結果: 未実施
- 計測した値: 未実施

## 案C: 止めるプロセスを1つに絞る

- 仕組み: ブレークポイントで止めるのは、kube-controller-manager か kube-scheduler のどちらか1つにする。ほかのプロセスは止めずに動かし続ける（tracepoint による一瞬の停止だけにする）。kube-apiserver と etcd はブレークポイントの対象から外すか、止める前に警告を出す。leader election の設定は既定のままにする。
- 要件を満たす見込み: 既定の設定のまま、ほとんどの場合は満たす見込み。kube-controller-manager と kube-scheduler は1つずつなので、リースが切れても置き換える候補がおらず、続きを実行したあとの更新は成功する（[続きを実行したときのリースの更新](#続きを実行したときのリースの更新)）。ただし、リースの更新の途中で止めて10秒より長く止めるとプロセスが終わるので、まれに失敗する。推測: 更新のリクエストは2秒ごとに数ミリ秒なので、syncDeployment で止めたときに更新の途中に当たる割合は1％未満である。kube-apiserver を止めると約10〜12秒で kube-controller-manager と kube-scheduler が終わるので、kube-apiserver をブレークポイントで止めるには案Aか案Bを組み合わせる。
- 副作用:
  - leader election の設定が既定のままなので、要件の「最初はデフォルトの設定で起動します」に沿う。トレースに混ざるリースの更新も既定と同じになる。
  - kube-controller-manager を50秒より長く止めたときの Node の状態の変化は残る。
  - 道具の側で、ブレークポイントを置けるプロセスを制限する処理と、止めているプロセスを全体図で「止めている」と表示する処理（止めているあいだは `/healthz` が応答しないため）が要る。
- 試す手順:
  1. 案Aの手順1〜4を、leader election の設定を既定のままで行う。
  2. 15秒、60秒、300秒、900秒、3600秒のそれぞれで、syncDeployment で止めたあと `continue` し、案Aの手順6と同じことを確かめる。止めた長さごとに10回ずつ繰り返し、プロセスが終わった回数を数える。
  3. 案Bの手順4と同じく `tryAcquireOrRenew` で止め、11秒止めてから続きを実行すると `Failed to renew lease` と `leaderelection lost/stopped` が出て終了コード1で終わることを確かめる（この案で残る失敗の道を確かめる）。
  4. kube-scheduler でも `break k8s.io/kubernetes/pkg/scheduler.(*Scheduler).ScheduleOne` などで同じことを行う。
  5. 比べるために、kube-apiserver を `halt` で止め、kube-controller-manager と kube-scheduler が終わるまでの時間を測る。
- 計測する値: 止めた長さごとの、プロセスが生き残った回数、トレースが最後まで出た回数、kube-apiserver を止めてから kube-controller-manager と kube-scheduler が終わるまでの時間。
- 結果: 未実施
- 計測した値: 未実施

## 案と別に要る対策

どの案でも、kube-controller-manager を50秒より長く止めたときと、kube-apiserver を50秒より長く止めたときの、Node の状態の変化は残る（推測、[kube-controller-manager を止めたとき](#kube-controller-manager-を止めたとき)の表）。Node が `Unknown` になると NoSchedule の taint が付き、kube-scheduler が Pod を割り当てなくなって、トレースの形が変わる。KWOK が Node の状態を `Ready` に戻すかどうかは、[Node の模擬](../requirements.md#実装の前に確かめること)の実験で確かめる。戻らない場合は、`--node-monitor-grace-period` を止めていたい時間より長くすることを、案Aや案Bと合わせて試す。

## 選んだ案と理由

下調べの時点での見立て:

- 案Cは、どの案と組み合わせても要る。kube-apiserver を止めると、既定の設定では約10〜12秒でほかのコンポーネントが終わるので、ブレークポイントを置くプロセスは kube-controller-manager か kube-scheduler の1つに絞るのが前提になる。
- 案Cだけでも、既定の設定のままほとんどの場合は動く見込みがある。ただし、リースの更新の途中で止めたときにプロセスが終わる道が残り、`tryAcquireOrRenew` で止めれば狙って起こせるので、受入条件の「続きを実行すると残りの処理が進み、トレースが最後まで表示される」を満たさない場合が残る。
- 案Cに組み合わせる案としては、案Aを第一の候補と見ている。プロセスが終わる道そのものがなくなり、ビルドし直しと再起動の手順にも影響しない。案Bは leader election の処理を既定どおり追えるが、kube-controller-manager を起動し直すたびに Lease を消す処理が要り、止めていられる時間にも上限が残る。
- 案Aも案Bも、要件の「最初はデフォルトの設定で起動します」から外れる。実機で案Cだけの失敗の割合を測り、案Aを選ぶなら、leader election を無効にすることを要件に書く変更を PR で提案し、相談してから進める。
- 50秒より長く止めたときの Node の状態の変化は、どの案でも残るので、[案と別に要る対策](#案と別に要る対策)として実機で確かめる。
