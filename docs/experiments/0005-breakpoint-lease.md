# 0005 ブレークポイントで止めたときのリース

- 関係する Issue: #6
- 状態: 実機で試した（2026-12-12）。相談して、案C をデフォルトにし、案B を設定で選べるようにすることに決めた（2026-12-12、[実機で試したあとに選んだ案](#実機で試したあとに選んだ案)）。案A は外した
- 試した環境: 実機の試行は、クラウドの作業環境の Linux コンテナ（Ubuntu 24.04）で、Kubernetes v1.36.0 と etcd v3.6.8 を `-N -l` でビルドし、Delve v1.27.2 で行った（[実機で試した結果](#実機で試した結果)）。下調べは、Kubernetes v1.36.0 のソース（コミット `ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）と、Delve の公式リポジトリのドキュメント（master）を読んで行った。

要件の「[ブレークポイントで止めたときに、リースが切れて落ちないか](../requirements.md#実装の前に確かめること)」を確かめる。対象の受入条件は「[データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)」の「ブラウザから syncDeployment にブレークポイントを設定して、Deployment を送信する」の行で、止めている時間にかかわらず、続きを実行するとトレースが最後まで表示されることを求めている。

## 比べる基準

- 要件を満たすか: 止めていられる時間と、続きを実行したあとにトレースが最後まで表示されるか。止める前と同じ形のトレースになるか。
- 計測した値: 止めていられる時間、続きを実行してからトレースの最後のステップまでの時間、プロセスの終了の有無と終了コード。
- 実装と保守の手間: 起動の設定の変更の量、ビルドし直しや再起動の手順への影響、デフォルトの設定との違い。

## 前提

### Delve で止めたときの goroutine

- Delve はブレークポイントに当たると、対象のプロセスのすべてのスレッドを止める。[Delve の Client HowTo](https://github.com/go-delve/delve/blob/master/Documentation/api/ClientHowto.md) の「Dealing with simultaneous breakpoints」に、ブレークポイントに当たってから "the debugger finishes stopping all threads of the inferior process" までのあいだに、ほかの goroutine も同時にブレークポイントに当たりうると書かれている。DAP のサーバーも、止まったときに `AllThreadsStopped: true` を返す（[service/dap/server.go](https://github.com/go-delve/delve/blob/master/service/dap/server.go)）。
- 再開もプロセス全体の単位で行う。同じドキュメントの「Special continue commands and asynchronous breakpoints」に "it is not possible for a debugger to resume a single goroutine" と書かれている。公式ドキュメントに書かれている止め方は、すべてのスレッドを止める方法だけで、non-stop モード（一部の goroutine を動かしたまま止めるモード）は見当たらない。
- `next`、`step`、`stepout` は、すべての goroutine を動かしてから止め直す（同じセクション）。止めたあとに1行ずつ進めると、そのたびにリースの更新などのほかの goroutine も少し進む。
- Go のタイマーは単調増加の時計で測る。Linux の `CLOCK_MONOTONIC` は止めたプロセスでも進むので、止めているあいだに期限を迎えたタイマーやコンテキストは、続きを実行した直後にまとめて発火する。止めたプロセスの中では、止めているあいだは何も起きず、影響は続きを実行したときに出る。

### leader election のデフォルト値

| 設定 | デフォルト値 | 根拠 |
| --- | --- | --- |
| `--leader-elect` | `true` | [component-base の defaults.go#L51-L53](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go?plain=1#L51-L53) |
| `--leader-elect-lease-duration` | 15秒 | [defaults.go#L37-L39](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go?plain=1#L37-L39) |
| `--leader-elect-renew-deadline` | 10秒 | [defaults.go#L40-L42](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go?plain=1#L40-L42) |
| `--leader-elect-retry-period` | 2秒 | [defaults.go#L43-L45](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go?plain=1#L43-L45) |
| ロックの種類 | `leases` | kube-controller-manager は [controller-manager の defaults.go#L41-L50](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/controller-manager/config/v1alpha1/defaults.go?plain=1#L41-L50)、kube-scheduler は [options.go#L108-L116](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/options/options.go?plain=1#L108-L116) |
| Lease の場所 | `kube-system/kube-controller-manager`、`kube-system/kube-scheduler` | [kube-controller-manager の options.go#L248-L249](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/options/options.go?plain=1#L248-L249)、[kube-scheduler の options.go#L114-L115](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/options/options.go?plain=1#L114-L115) |
| リースの更新のリクエストのタイムアウト | renew deadline の半分（デフォルトで5秒） | [resourcelock/interface.go#L144-L151](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/resourcelock/interface.go?plain=1#L144-L151) |
| `CoordinatedLeaderElection` | 無効（Beta） | [pkg/features/kube_features.go#L2232-L2235](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L2232-L2235) |
| `ControllerManagerReleaseLeaderElectionLockOnExit` | 無効（Alpha、1.36 で追加） | [controller-manager の kube_features.go#L63-L65](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/controller-manager/pkg/features/kube_features.go?plain=1#L63-L65) |

`--leader-elect-lease-duration` の説明には「リーダーが止まってから、ほかの候補に置き換えられるまでの最長の時間」と書かれている（[leaderelectionconfig.go#L30-L35](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/options/leaderelectionconfig.go?plain=1#L30-L35)）。kaidoku-dev はフェーズ1で kube-controller-manager と kube-scheduler を1つずつ動かすので、リースが切れても所有者は変わらない。止めて困るのは、リースが切れることそのものより、続きを実行したときに更新の失敗と判定されてプロセスが終わることである。

なお、[hack/local-up-cluster.sh#L102](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L102) は `LEADER_ELECT=false` をデフォルトにして、kube-controller-manager（[#L794](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L794)）と kube-scheduler（[#L1121](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L1121)）を leader election なしで起動している。

### リースの更新が失敗したときの動き

- `Run` は、リースを取ったあと `renew` を呼び、`renew` が戻ると `defer` で `OnStoppedLeading` を呼ぶ（[leaderelection.go#L211-L222](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L211-L222)）。
- `renew` は retry period ごとに、renew deadline を期限にした `PollUntilContextTimeout` を回す。期限までに更新できなければ `Failed to renew lease` を出してループを抜ける（[leaderelection.go#L279-L306](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L279-L306)）。期限のコンテキストは、1回の更新の繰り返しを始めるたびに作り直す（[poll.go#L45-L49](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/util/wait/poll.go?plain=1#L45-L49)）。最初の1回は期限にかかわらず呼ばれ、2回目からは毎回、期限を過ぎていないかを確かめる（[loop.go#L50-L80](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/util/wait/loop.go?plain=1#L50-L80)）。
- kube-controller-manager の `OnStoppedLeading` は、`ControllerManagerReleaseLeaderElectionLockOnExit` が無効（デフォルト）なら `klog.FlushAndExit(klog.ExitFlushTimeout, 1)` でプロセスを終える（[controllermanager.go#L412-L417](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L412-L417)）。
- kube-scheduler の `OnStoppedLeading` は、終了を頼まれたのでなければ `Leaderelection lost` を出して終了コード1で終わる（[server.go#L319-L331](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/server.go?plain=1#L319-L331)）。

### 続きを実行したときのリースの更新

止めた瞬間に、リースを更新する goroutine がどこにいたかで結果が分かれる。以下はソースを読んだうえでの推測で、実機で確かめる。

- 次の更新を待って眠っていた場合（更新のリクエストは数ミリ秒で終わるので、ほとんどの場合はこちらになると見ている）: 続きを実行すると待ちのタイマーがすぐに発火し、新しい期限で更新を始める（[backoff.go#L171-L173](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apimachinery/pkg/util/wait/backoff.go?plain=1#L171-L173)）。15秒より長く止めていれば楽観的な更新の条件（[leaderelection.go#L444](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L444)）から外れて、Lease を取得し直す道に進む。Lease の所有者は自分のままなので、そのまま更新できる（[leaderelection.go#L458-L502](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L458-L502)）。止めていた時間が長くても、プロセスは動き続ける。
- 更新の途中だった場合（更新のリクエストを送っている最中か、失敗して次の再試行を待っている最中）: 期限のコンテキストは止める前に作られているので、renew deadline（10秒）より長く止めると、続きを実行した直後に期限切れになる。更新は失敗し、`OnStoppedLeading` でプロセスが終わる。この場合は `tryAcquireOrRenew` にブレークポイントを置けば、狙って起こせる。

## 止めたときに起きること

コンポーネントはそれぞれ1つずつ、Node は KWOK などで模擬し、設定はデフォルト値という前提で書く。「推測」と書いた行は、ソースから読み取った見込みで、実機で確かめる。

### kube-controller-manager を止めたとき

| 止めてからの時間 | 起きること | 根拠 |
| --- | --- | --- |
| 0秒 | すべての goroutine が止まる。syncDeployment を回す5つの worker も、ほかの controller も、リースの更新も止まる。`/healthz` にも応答しなくなる（推測: 接続はカーネルが受け付け、応答が返らない） | [Delve の Client HowTo](https://github.com/go-delve/delve/blob/master/Documentation/api/ClientHowto.md)、[deployment の defaults.go#L33-L35](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/config/v1alpha1/defaults.go?plain=1#L33-L35) |
| 約13〜15秒 | Lease `kube-system/kube-controller-manager` の `renewTime` から15秒が過ぎ、ほかの候補から見て期限切れになる。候補はこのプロセスだけなので、Lease は所有者が自分のまま残る。`CoordinatedLeaderElection` はデフォルトで無効なので、kube-apiserver が所有者を選び直す処理も動いていない | [leaderelection.go#L480-L483](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L480-L483)、[controllermanager.go#L345](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L345) |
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
| 約13〜15秒 | Lease `kube-system/kube-scheduler` がほかの候補から見て期限切れになる。候補はこのプロセスだけなので、Lease は所有者が自分のまま残る | [leaderelection.go#L480-L483](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L480-L483) |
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
  - デフォルトの設定（`--leader-elect=true`）と違う起動になる。要件の「最初はデフォルトの設定で起動します」から外れるので、この案を選ぶなら要件の変更を提案する。hack/local-up-cluster.sh も同じく無効で起動している。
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
- 結果: 更新の途中で止める失敗がなくなり、kube-apiserver を120秒止めても kube-controller-manager と kube-scheduler は生き残った。Node が Unknown になる問題は残る（[実機で試した結果](#実機で試した結果)）。
- 計測した値: [実機で試した結果](#実機で試した結果)の表。

## 案B: リースの期間を延ばす

- 仕組み: `--leader-elect-lease-duration`、`--leader-elect-renew-deadline` を止めていたい時間より長くする。例: `--leader-elect-lease-duration=3600s --leader-elect-renew-deadline=3000s --leader-elect-retry-period=2s`。lease duration は renew deadline より長く、renew deadline は retry period の1.2倍より長くする必要がある（[leaderelection.go#L77-L82](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L77-L82)、[validation.go#L48-L50](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/validation/validation.go?plain=1#L48-L50)）。検査するのは大小関係だけである。更新の途中で止めても、止めた時間が renew deadline より短ければ、続きを実行したあとの再試行が期限に間に合う（[leaderelection.go#L285-L296](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L285-L296)）。
- 要件を満たす見込み: renew deadline より短く止めるかぎり、満たす見込みが高い。止めていられる時間の上限は renew deadline で決まる。kube-apiserver を止めた場合も、renew deadline より短ければ kube-controller-manager と kube-scheduler は生き残る。Node の状態の変化は案Aと同じく残る。
- 副作用:
  - leader election の処理はデフォルトと同じ道を通るので、leader election を読む執筆者もこの処理を追える。リースの更新はデフォルトと同じ2秒ごとに起き、トレースに混ざる処理もデフォルトと同じになる。Lease の `spec.leaseDurationSeconds` は3600になる（[leaderelection.go#L435-L440](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L435-L440)）。
  - リースのクライアントのタイムアウトが renew deadline の半分（例では1500秒）になる（[resourcelock/interface.go#L147-L151](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/resourcelock/interface.go?plain=1#L147-L151)）。kube-apiserver が本当に落ちたときも、kube-controller-manager は長く動き続ける。本番とは違う動きになる。
  - kube-controller-manager をビルドし直して再起動すると、新しいプロセスは別の ID（ホスト名と UUID）で起動する（[controllermanager.go#L307-L313](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L307-L313)）。kube-controller-manager はデフォルトでは終わるときに Lease を手放さないので（[controllermanager.go#L863](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L863)）、新しいプロセスは古い Lease の期限（例では最大3600秒）が切れるのを待ってから controller を動かす（[leaderelection.go#L120-L133](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L120-L133)、[#L480-L483](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L480-L483)）。受入条件の「kube-controller-manager の詳細ページで設定値を1つ変え、ビルドボタンを押す」を満たすには、再起動の前に道具が Lease を消すか、Alpha の `ControllerManagerReleaseLeaderElectionLockOnExit` を有効にして、終わるときに Lease を手放させる（[leaderelection.go#L308-L311](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L308-L311)、[#L333-L340](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/tools/leaderelection/leaderelection.go?plain=1#L333-L340)、[controllermanager.go#L159-L161](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L159-L161)）。kube-scheduler は `ReleaseOnCancel: true` なので、SIGTERM で終わらせれば Lease を手放す（[options.go#L370-L378](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/options/options.go?plain=1#L370-L378)）。
  - デフォルトの設定と違う起動になる点は案Aと同じで、要件の変更の提案が要る。
- 試す手順:
  1. 案Aの手順1〜4を、`--leader-elect-lease-duration=3600s --leader-elect-renew-deadline=3000s --leader-elect-retry-period=2s` を付けて行う。
  2. 止めているあいだ `kubectl -n kube-system get lease kube-controller-manager -o jsonpath='{.spec.holderIdentity} {.spec.renewTime} {.spec.leaseDurationSeconds}{"\n"}'` で Lease を見る。
  3. 15秒、60秒、300秒、900秒、3600秒のそれぞれで止めたあと `continue` し、案Aの手順6と同じことを確かめる。
  4. 最悪の場合を狙って起こす: `break k8s.io/client-go/tools/leaderelection.(*LeaderElector).tryAcquireOrRenew` で更新の途中で止め、renew deadline より短い時間（60秒）と長い時間（3100秒）で止めてから `clearall` と `continue` を実行し、プロセスが生き残るかを確かめる。
  5. kube-controller-manager を SIGTERM で止めて起動し直し、controller が動き出すまでの時間を測る。Lease を `kubectl -n kube-system delete lease kube-controller-manager` で消してから起動し直した場合と比べる。
- 計測する値: 止めていられる時間、更新の途中で止めたときに生き残る時間の上限、続きを実行してからトレースの最後のステップまでの時間、トレースの形、起動し直してから controller が動き出すまでの時間。
- 結果: renew deadline より短ければ、更新の途中で止めても、kube-apiserver を120秒止めても生き残った。起動し直すと、Lease を消さないかぎり120秒以上待った（[実機で試した結果](#実機で試した結果)）。
- 計測した値: [実機で試した結果](#実機で試した結果)の表。

## 案C: 止めるプロセスを1つに絞る

- 仕組み: ブレークポイントで止めるのは、kube-controller-manager か kube-scheduler のどちらか1つにする。ほかのプロセスは止めずに動かし続ける（tracepoint による一瞬の停止だけにする）。kube-apiserver と etcd はブレークポイントの対象から外すか、止める前に警告を出す。leader election の設定はデフォルトのままにする。
- 要件を満たす見込み: デフォルトの設定のまま、ほとんどの場合は満たす見込み。kube-controller-manager と kube-scheduler は1つずつなので、リースが切れても置き換える候補がおらず、続きを実行したあとの更新は成功する（[続きを実行したときのリースの更新](#続きを実行したときのリースの更新)）。ただし、リースの更新の途中で止めて10秒より長く止めるとプロセスが終わるので、まれに失敗する。推測: 更新のリクエストは2秒ごとに数ミリ秒なので、syncDeployment で止めたときに更新の途中に当たる割合は1％未満である。kube-apiserver を止めると約10〜12秒で kube-controller-manager と kube-scheduler が終わるので、kube-apiserver をブレークポイントで止めるには案Aか案Bを組み合わせる。
- 副作用:
  - leader election の設定がデフォルトのままなので、要件の「最初はデフォルトの設定で起動します」に沿う。トレースに混ざるリースの更新もデフォルトと同じになる。
  - kube-controller-manager を50秒より長く止めたときの Node の状態の変化は残る。
  - 道具の側で、ブレークポイントを置けるプロセスを制限する処理と、止めているプロセスを全体図で「止めている」と表示する処理（止めているあいだは `/healthz` が応答しないため）が要る。
- 試す手順:
  1. 案Aの手順1〜4を、leader election の設定をデフォルトのままで行う。
  2. 15秒、60秒、300秒、900秒、3600秒のそれぞれで、syncDeployment で止めたあと `continue` し、案Aの手順6と同じことを確かめる。止めた長さごとに10回ずつ繰り返し、プロセスが終わった回数を数える。
  3. 案Bの手順4と同じく `tryAcquireOrRenew` で止め、11秒止めてから続きを実行すると `Failed to renew lease` と `leaderelection lost/stopped` が出て終了コード1で終わることを確かめる（この案で残る失敗の道を確かめる）。
  4. kube-scheduler でも `break k8s.io/kubernetes/pkg/scheduler.(*Scheduler).ScheduleOne` などで同じことを行う。
  5. 比べるために、kube-apiserver を `halt` で止め、kube-controller-manager と kube-scheduler が終わるまでの時間を測る。
- 計測する値: 止めた長さごとの、プロセスが生き残った回数、トレースが最後まで出た回数、kube-apiserver を止めてから kube-controller-manager と kube-scheduler が終わるまでの時間。
- 結果: 処理の途中で止めた57回（最長900秒）では1回も終わらなかったが、更新の途中で11秒止めると確実に終わった。kube-apiserver を止めると約12〜17秒でほかが終わった（[実機で試した結果](#実機で試した結果)）。
- 計測した値: [実機で試した結果](#実機で試した結果)の表。

## 案と別に要る対策

どの案でも、kube-controller-manager を50秒より長く止めたときと、kube-apiserver を50秒より長く止めたときの、Node の状態の変化は残る（推測、[kube-controller-manager を止めたとき](#kube-controller-manager-を止めたとき)の表）。Node が `Unknown` になると NoSchedule の taint が付き、kube-scheduler が Pod を割り当てなくなって、トレースの形が変わる。KWOK が Node の状態を `Ready` に戻すかどうかは、[Node の模擬](../requirements.md#実装の前に確かめること)の実験で確かめる。戻らない場合は、`--node-monitor-grace-period` を止めていたい時間より長くすることを、案Aや案Bと合わせて試す。

## 実機で試した結果

2026-12-12 に、下の環境で [案A](#案a-leader-election-を無効にする)、[案B](#案b-リースの期間を延ばす)、[案C](#案c-止めるプロセスを1つに絞る) の手順を試した。手順、スクリプト、データは [experiments/breakpoint-lease/](../../experiments/breakpoint-lease/) にある。表の値は `python3 summarize.py` で `results/` から作り直せる。

- 環境: クラウドの作業環境の Linux コンテナ（Ubuntu 24.04、カーネル 6.18、Intel Xeon 2.30GHz 4コア、メモリ 15GiB）。
- バージョン: Kubernetes v1.36.0（`ecf6dece`）の kube-apiserver、kube-controller-manager、kube-scheduler と、etcd v3.6.8（`4e814e2`）。どれも `-gcflags='all=-N -l'` でビルドした。Delve v1.27.2。
- Node: 0001 で選んだ、Node と Lease を自前で更新する案（[selfsim](../../experiments/node-sim/selfsim/)、Lease を10秒ごとに更新）で1台模擬した。

### 手順から変えたこと

- 止める長さと回数を縮めた。案C の手順の「15秒〜3600秒を10回ずつ」は10時間以上かかる。プロセスが終わるかどうかは、止めた時点でリースの更新の goroutine がどこにいたかで決まり、renew deadline（10秒）を超えれば長さによらない（[続きを実行したときのリースの更新](#続きを実行したときのリースの更新)）。そこで、10秒を少し超える12秒で回数を重ね、長い停止（60秒、300秒、900秒）は少ない回数にした。さらに、止めるたびに、リースの更新の goroutine のスタックを Delve で読み、更新の最中だったかを記録した。
- Node は KWOK ではなく selfsim で模擬した（0001 の結論）。
- kube-scheduler は `ScheduleOne` ではなく `(*Scheduler).schedulingCycle` で止めた。`ScheduleOne` は、待ちの列から Pod を取り出す前に入口を通るので、送った Deployment の Pod の処理の途中で止めるには `schedulingCycle` のほうが確か。
- kube-apiserver は Delve ではなく SIGSTOP で止めた。0009 で、動いている kube-apiserver を Delve で止めるのに5分以上かかった。kube-controller-manager と kube-scheduler から見ると、すべてのスレッドが止まり、TCP の接続はカーネルが受け付けたまま、という点で Delve で止めたときと変わらない。
- Delve の操作は `dlv connect` ではなく、JSON-RPC のクライアント（`dlvdrive.py`）で行った。kubectl の代わりに API を直接呼んだ。

### 結果

#### リースの更新の途中で止めた場合（最悪の場合）

`tryAcquireOrRenew` に、リースを取ったあとの更新（`renew`）の中で当たったところで止め、続きを実行した。

| 設定 | 止めたプロセス | 止めた秒数 | 結果 | 続きを実行したあと |
| --- | --- | --- | --- | --- |
| デフォルト（案C） | kube-controller-manager | 11 | 続きを実行した 0.01 秒後に終了コード1で終わった | - |
| デフォルト（案C） | kube-scheduler | 11 | 続きを実行した 0.01 秒後に終了コード1で終わった | - |
| 案B | kube-controller-manager | 11 | 生き残った | Deployment のトレースが 0.23 秒で最後まで出た |
| 案B | kube-controller-manager | 60 | 生き残った | Node が Unknown になり、トレースは180秒待っても最後まで出なかった（[Node の状態の変化](#node-の状態の変化)） |
| 案A | kube-controller-manager | - | 30秒待っても `tryAcquireOrRenew` に当たらなかった（更新そのものがない） | - |

デフォルトの設定では、下調べの見込みどおり、更新の途中で renew deadline より長く止めると、続きを実行した直後にプロセスが終わる。`results/worst-*/` に記録がある。

#### 案C: 処理の途中で止めた場合（デフォルトの設定）

| 止めたプロセスと場所 | 止めた秒数 | 回数 | 生き残った | トレースが最後まで出た | 続きを実行してからトレースの最後まで（中央値） | 止めたあと Node が Unknown | 止めた時点のリースの更新 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| kube-controller-manager、syncDeployment | 12 | 40 | 40 | 40 | 0.22 秒 | 0 | 40回とも次の更新を待っていた |
| 同上 | 60 | 3 | 3 | 2 | 0.22 秒 | 2 | 3回とも同じ |
| 同上 | 300 | 1 | 1 | 1 | 0.22 秒 | 0 | 同じ |
| 同上 | 900 | 1 | 1 | 1 | 1.66 秒 | 0 | 同じ |
| kube-scheduler、schedulingCycle | 12 | 10 | 10 | 10 | 0.22 秒 | 0 | 10回とも同じ |
| 同上 | 60 | 2 | 2 | 2 | 0.22 秒 | 0 | 2回とも同じ |

- 57回のうち、プロセスが終わった回はない。止めた時点で、リースの更新の goroutine はいつも次の更新を待っていた（`renew_phase` が `sleeping`）。
- 更新の途中に当たる割合: 監査ログで、kube-system の Lease の更新のリクエストは、kube-controller-manager が平均 3.47 ミリ秒（650件、99パーセンタイル 6.06 ミリ秒）、kube-scheduler が平均 3.37 ミリ秒（1675件、99パーセンタイル 5.69 ミリ秒）だった（`summarize.py` の出力）。2秒ごとの更新なので、サーバーの側の時間だけで 0.17% になる。クライアントの側の処理の時間が加わるので、実際の割合はこれより大きい。推測: 1%未満。57回で0回という結果は、95%の信頼区間の上限で約5%（3÷57）までしか言えない。
- 900秒止めたときの 1.66 秒は、ほかより長い。推測: 止めているあいだに kube-apiserver が watch を閉じ（5〜10分）、続きを実行したあとに張り直したため。
- 計測の都合で1回やり直した: kubelet がいないので、消した Deployment の割り当て済みの Pod が猶予つきの削除のまま残り、36回目で Node の上限（110個）に届いて Pod が割り当てられなかった。Pod をすぐに消すように直し、その回は数えずにやり直した。

#### kube-apiserver を止めた場合

kube-controller-manager と kube-scheduler は Delve なしで動かし、kube-apiserver を SIGSTOP で止めた。

| 設定 | 止めた秒数 | kube-controller-manager | kube-scheduler | 続きを実行したあと |
| --- | --- | --- | --- | --- |
| デフォルト（案C） | 60 | 11.5 秒で終わった | 16.7 秒で終わった | - |
| 案A | 120 | 生き残った | 生き残った | Node が Unknown になり、トレースは最後まで出なかった |
| 案B | 120 | 生き残った | 生き残った | 同じ |

デフォルトの設定で終わるまでの時間は、下調べの見込み（約10〜12秒）とほぼ合った。kube-scheduler が遅いのは、止めた時点の更新の時刻の違いによる（推測）。

#### 案B で kube-controller-manager を起動し直した場合

kube-controller-manager を SIGTERM で終わらせてすぐ起動し直すと、新しいプロセスは120秒待っても Lease を取れず、controller が動き出さなかった。古い Lease の期限（3600秒）が切れるのを待つためで、下調べの見込みどおりである。Lease を消してから起動し直すと、1秒で取った。案B では、起動し直す前に道具が Lease を消す処理が要る。

### Node の状態の変化

下調べで推測としていた Node の状態の変化は、実機で起きた。

- kube-controller-manager を60秒止めると、記録した4回中3回（syncDeployment で3回中2回、`tryAcquireOrRenew` で1回）、続きを実行した直後に node lifecycle controller が Node を Unknown にし、`node.kubernetes.io/unreachable` の NoSchedule の taint を付けた。300秒と900秒の各1回では起きなかった。記録のほかに、`tryAcquireOrRenew` で60秒止めた2回（どちらも Unknown になった）と、kube-controller-manager を SIGSTOP で60秒止めた1回（Ready のままだった）がある（results/ に記録なし）。起きるかどうかは止めた長さではなく、続きを実行した直後に informer が Node の Lease の更新を反映するのと、`monitorNodeHealth` が動くのと、どちらが先かで決まる（推測）。
- kube-apiserver を120秒止めたときは、案A でも案B でも Node が Unknown になった。
- selfsim は Lease しか更新しないので、Node は Ready に戻らず、taint も残る。続けて送った Deployment の Pod は割り当てられない（`Unschedulable`）。kubelet は Node の状態を10秒ごとに計算し、API の値と違えば status を書き換えるので、本物の Node なら Ready に戻る。

対策として、Node の Ready が True でなくなったら、kubelet と同じく Node の status で Ready=True を書き戻す処理（`node-status.sh`、5秒ごとに確かめる）を足して試した。

| 止めたもの | 止めた秒数 | Node | 続きを実行してからトレースの最後まで |
| --- | --- | --- | --- |
| kube-controller-manager、syncDeployment（デフォルトの設定） | 60 | Ready のまま（Unknown にならなかった） | 0.22 秒 |
| 同上 | 300 | 続きを実行した直後に Unknown になり、書き戻して Ready に戻った | 3.77 秒 |
| kube-apiserver（案A） | 120 | 同じく Unknown になり、書き戻して Ready に戻った | 0.23 秒（Ready に戻ってから送った） |

Ready に戻ると、node lifecycle controller が taint を外し、Pod が割り当てられた。この対策は、コントロールプレーンの設定を変えない。Node の模擬の実装（0001 の自前で更新する案）に、Lease の更新に加えて、Ready を書き戻す処理を足す（`node-status.sh` は確かめのための簡単なもので、実装では kubelet と同じく Node の状態を計算して、違えば status を書き換える）。

### 実機で試したあとの見立て

- 案C だけ（デフォルトの設定）: 処理の途中で止めた57回（最長900秒）では、プロセスは1回も終わらなかった。ただし、リースの更新の途中で renew deadline（10秒）より長く止めると、kube-controller-manager も kube-scheduler も確実に終わる（2回中2回）。その割合は推測で1%未満だが、なくならない。kube-apiserver を止めると、約12〜17秒でほかが終わるので、kube-apiserver はブレークポイントの対象にできない。受入条件の「止めている時間にかかわらず、続きを実行するとトレースが最後まで表示される」は、まれに満たさない。
- 案A: リースの更新そのものがなくなり、更新の途中で止める失敗も、kube-apiserver を止めたときの終了（120秒で確かめた）もなくなった。起動し直しの待ちもない。要件の「最初はデフォルトの設定で起動します」から外れる。
- 案B: renew deadline（3000秒）より短ければ、更新の途中で止めても、kube-apiserver を止めても生き残った。ただし、起動し直すと Lease を消さないかぎり待つ（120秒以上、最大3600秒）。止めていられる時間にも上限がある。要件の「最初はデフォルトの設定で起動します」から外れる。
- Node の状態の変化: どの案でも、50秒より長く止めると Node が Unknown になって戻らない回がある。案A、B、C の違いではなく、Node の模擬の側の問題で、Ready を書き戻す処理で解ける。この処理はデフォルトの設定を変えない。

## 選んだ案と理由

下調べの時点での見立て:

- 案Cは、どの案と組み合わせても要る。kube-apiserver を止めると、デフォルトの設定では約10〜12秒でほかのコンポーネントが終わるので、ブレークポイントを置くプロセスは kube-controller-manager か kube-scheduler の1つに絞るのが前提になる。
- 案Cだけでも、デフォルトの設定のままほとんどの場合は動く見込みがある。ただし、リースの更新の途中で止めたときにプロセスが終わる道が残り、`tryAcquireOrRenew` で止めれば狙って起こせるので、受入条件の「続きを実行すると残りの処理が進み、トレースが最後まで表示される」を満たさない場合が残る。
- 案Cに組み合わせる案としては、案Aを第一の候補と見ている。プロセスが終わる道そのものがなくなり、ビルドし直しと再起動の手順にも影響しない。案Bは leader election の処理をデフォルトどおり追えるが、kube-controller-manager を起動し直すたびに Lease を消す処理が要り、止めていられる時間にも上限が残る。
- 案Aも案Bも、要件の「最初はデフォルトの設定で起動します」から外れる。実機で案Cだけの失敗の割合を測り、案Aを選ぶなら、leader election を無効にすることを要件に書く変更を PR で提案し、相談してから進める。
- 50秒より長く止めたときの Node の状態の変化は、どの案でも残るので、[案と別に要る対策](#案と別に要る対策)として実機で確かめる。

### 実機で試したあとに選んだ案

相談して、次のように決めた（2026-12-12）。

その後、追跡の主な方式を eBPF にし、処理を止めずに記録することにした（[0010](0010-ebpf-uprobe.md)、[判断の記録 0007](../decisions/0007-ebpf-main-tracing.md)）。記録のためには処理を止めないので、リースが切れる問題は起きない。そのため、下の案C と案B は、ブレークポイントで Delve が処理を止めているあいだのつなぎとして使う。

- **案C をデフォルトにする:** leader election を含めて、デフォルトの設定のまま起動する。Delve のブレークポイントで止めたときに、リースの更新の途中に当たって、プロセスがリーダーを失って終わったとき（推測で1%未満）は、エージェントが終わった理由（リーダーを失ったことを示すログと終了コード1）を見分けて、そのプロセスを起動し直し、トレースに「ここでリーダーを失って終わり、起動し直した」とマークを残す。
  - 2026-12-27 追記: 起動し直しに失敗したら（待ち受けるポートがまだ空いていないなど）、5秒ずつ空けて、合わせて3回まで試す。前は1回失敗すると止まったままだった。起動し直す前に、利用者がクラスタを止めるか起動し直していたら、起動しない（`usecase.LeaderLoss`、`usecase.Cluster.RestartFailed`）。
- **案B を設定で選べるようにする:** ブレークポイントで長く止めたい人のために、リースの期間を延ばす設定（`--leader-elect-lease-duration` ほか）を、コンポーネントの設定値として選べるようにする。要件の「各コンポーネントの設定値を UI で変更」の範囲で、デフォルトの設定は変えない。この設定で起動し直すときは、起動する前にエージェントが古い Lease を消す。
- **案A は外す:** leader election を切らないと動かない、というのは要件として厳しい。複数台の構成ではリーダー選出が本来の意味を持ち、止めているあいだに別の1台がリーダーを引き継ぐのも本物の挙動として見せたい。そのため、leader election があることを前提にする。
- **Node の模擬に Ready を書き戻す処理を足す:** どの案でも要る（[Node の状態の変化](#node-の状態の変化)）。

この決め方で残ること:

- 案C のデフォルトでは、kube-apiserver をブレークポイントの対象にすると、約12〜17秒でほかが終わる。この場合も、上と同じく見分けて起動し直す。起動し直したあとに、送った Deployment の処理が最後まで進むか、トレースがどう見えるかは確かめていない（推測: kube-controller-manager は起動し直すと informer で全体を読み直し、処理を続ける）。
- 受入条件の「止めている時間にかかわらず、続きを実行するとトレースが最後まで表示される」は、まれに起動し直しのマークが入る形になる。要件の文言は変えない。
- 止めずに記録する eBPF の方式（#96、[0010](0010-ebpf-uprobe.md)）を主にしたので、この問題はブレークポイントで止めたときだけに残る。スナップショット（すべてのプロセスをまとめて止めてコアダンプを取る）で止めるのは、0010 では全体で0.7秒ほどで、リースは切れなかった。

実装に渡すこと: Delve のブレークポイントで止めたときの、リーダーを失って終わったプロセスの見分けと起動し直しとトレースへのマーク、案B の設定と Lease の削除。Node の模擬の Ready の書き戻しは、止め方によらず要る。
