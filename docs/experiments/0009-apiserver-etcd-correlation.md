# 0009 kube-apiserver と etcd のあいだの関連付け（書き込みと watch の通知）

- 関係する Issue: #48
- 状態: 試した（2026-12-12）。選んだ案は「関連付けの値は案A（etcd のキーと revision）、etcd の watch の通知のステップは案C の変形 C3（sendLoop のイベントごとの行）で観測する」。Issue の確かめる項目（書き込みと watch の通知のそれぞれで、両側のステップがつながるか）は、模擬した書き込みで確かめた。要件の受入条件の判定は一部だけ（[要件の受入条件の判定](#要件の受入条件の判定)）
- 試した環境: クラウドのコンテナ（Ubuntu 24.04.5 LTS、Linux 6.18、x86_64、4 コア、メモリ 15 GB、`CLK_TCK` は 100）。計測はほかの重い作業と同時に動かしていない。
  - Kubernetes: v1.36.0（`ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）。kube-apiserver だけを `go build -mod=vendor -gcflags='all=-N -l'`（`DBG=1` と同じ `-gcflags`）でビルドした。Go は `.go-version` の 1.26.2。vendor の etcd のクライアントは v3.6.8、grpc-go は v1.79.3、otelgrpc は v0.65.0。
  - etcd: v3.6.8（Kubernetes v1.36.0 の `build/dependencies.yaml` が指すバージョン。`4e814e204934c3c682d9e185db1dfb646d2510b3`）。[0008](0008-etcd-debug-build.md) の案B（`server` で `go build -gcflags='all=-N -l'`、`-trimpath` なし）でビルドした。Go は 1.24.13。
  - Delve: etcd（Go 1.24.13）に v1.26.3（`bbf4ef90`）、kube-apiserver（Go 1.26.2）に v1.27.2（`360e7b21`）。v1.27.2 は Go 1.25 より古いバイナリを拒む（0008）。v1.26.3 は Go 1.24.13 の etcd にアタッチできた。
  - kube-controller-manager と kube-scheduler は動かしていない。それらが送る書き込み（ReplicaSet の作成、Pod の作成3回、binding の作成3回）は、実験のクライアントが kube-apiserver の REST に直接送った（模擬）。Node は作っていない（binding は Node の存在を確かめない）。ServiceAccount の admission plugin は無効にした（ServiceAccount を作る kube-controller-manager がいないため）。
  - 試したコードと手順: [experiments/apiserver-etcd-corr/](../../experiments/apiserver-etcd-corr/README.md)。記録の値は `results/summary.txt`（`summarize.sh` の出力）から作った。

## 確かめること

要件の「[実装の前に確かめること](../requirements.md#実装の前に確かめること)」の「kube-apiserver と etcd のあいだの関連付け（書き込みと watch の通知）」。対象の受入条件は次の3つ（[データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)）。

- replicas: 3 の Deployment を送信する（ReplicaSet、Pod、binding の書き込みでも、etcd での受信と保存、watch の通知が並ぶ）
- Deployment を送信して、etcd での保存のステップを開く（kube-apiserver からの書き込みのステップと、etcd のキーと revision で関連付けられている。revision は、作成した Deployment の resourceVersion と一致する）
- トレースのステップどうしの関連付けを開く（各関連付けに、根拠になった値の種類と値が表示される）

Issue の確かめる項目（要件より狭い）は、書き込み（Deployment、ReplicaSet、Pod、binding）と watch の通知のそれぞれで、kube-apiserver の側と etcd の側のステップがつながるか。この記録の表はこの項目の結果で、要件の受入条件の判定とは分けて書く。

## 比べる基準

- 要件を満たすか: 書き込み4種類と watch の通知で、次の3つのつながりができるか。(1) kube-apiserver の書き込み → etcd の受信、(2) kube-apiserver の書き込み → etcd の保存（要件はキーと revision での関連付けと、revision と resourceVersion の一致を求める）、(3) etcd の watch の通知 → kube-apiserver の受信。正しくない相手や2つ以上の相手につながらないこと。送信と関係のない処理（リースの更新など）が、送信のステップにつながらないこと。
- 計測した値: 送信から最後の binding までの時間（0004 の測り方）、各プロセスの CPU とメモリ、tracepoint の命中回数、アタッチにかかった時間。
- 実装と保守の手間: 観測する位置の数と、Kubernetes や etcd のバージョンが変わったときに直す箇所、コンポーネントの設定を変える必要があるか。

## 共通の確かめ方

- クラスタ: etcd と kube-apiserver を 127.0.0.1 だけで起動した。条件ごとに etcd のデータを消して起動し直した（`run.sh`）。
- 追跡: 各プロセスに `dlv attach --headless` でアタッチし、`cmd/tracer`（[experiments/goroutine-corr](../../experiments/goroutine-corr/README.md) の tracer をコピーしたもの）で tracepoint を置いた。tracepoint で読む式は `tracepoints/*.json`。止まるたびに goroutine の ID、時刻、式の値を JSON Lines に書いた。
- 送信: 条件ごとに、起動後に 60 秒待ち、慣らしを3回、1回ずつ順に30回（時間の計測に使う）、5つずつ同時に2回（10回。処理の入り混じりを入れる）送った。1回の送信は Deployment、ReplicaSet、Pod 3つ、binding 3つの8つの書き込み。
- 正解: 送ったクライアントが、REST の応答（binding は直後の GET）で受けた resourceVersion と、名前から決まる etcd のキー（`/registry/<リソース>/default/<名前>`）。tracepoint で読んだ値（規則の入力）とは別の観測だが、同じ量（revision）を見ている。このため、規則の入力とは独立した確かめとして、次の2つを足した。
  - 突き合わせ（条件 `cross`）: 同じ実行に、案A の規則（キーと revision）と案B の規則（OpenTelemetry が作る乱数の traceparent）を当て、kube-apiserver の書き込みから etcd の受信へのつながりが一致するかを数えた。
  - watch の確かめ（`analyze watchcheck`）: キーと revision でつないだ watch の通知の組について、etcd の送信の goroutine（gRPC のストリームごとの `sendLoop`）と kube-apiserver の受信の goroutine の組がリソースごとに1対1か、etcd の側で止まった時刻が kube-apiserver の側より前かを数えた。
- 採点の表の見方: 「つながった / つながらなかった / 正しくないか2つ以上」の数。`seq` は1回ずつ順に送った30回（書き込みは Deployment 30、ReplicaSet 30、Pod 90、binding 90）、`par` は同時に送った10回。

観測した位置（行は v1.36.0 と v3.6.8）。

| 側 | ステップ | 位置 | 読んだ値 |
| --- | --- | --- | --- |
| kube-apiserver | 書き込み | `go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut` の戻り（[client.go#L83](https://github.com/etcd-io/etcd/blob/v3.6.8/client/v3/kubernetes/client.go?plain=1#L83)。vendor の同じファイル） | `key`、`expectedRevision`、`resp.Revision`、`resp.Succeeded` |
| kube-apiserver | watch の受信 | `k8s.io/apiserver/pkg/storage/etcd3.parseEvent` の入口（[event.go#L58](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/storage/etcd3/event.go?plain=1#L58)。呼び出しは [watcher.go#L419](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/storage/etcd3/watcher.go?plain=1#L419) だけ） | `string(e.Kv.Key)`、`e.Kv.ModRevision` |
| etcd | 受信 | `(*EtcdServer).Txn` の入口（[v3_server.go#L161](https://github.com/etcd-io/etcd/blob/v3.6.8/server/etcdserver/v3_server.go?plain=1#L161)）と、書き込みの戻りの行（[#L200](https://github.com/etcd-io/etcd/blob/v3.6.8/server/etcdserver/v3_server.go?plain=1#L200)） | `string(r.Compare[0].Key)`、`resp.(*etcdserverpb.TxnResponse).Header.Revision`、`.Succeeded` |
| etcd | 保存 | `(*storeTxnWrite).put` の入口（[kvstore_txn.go#L196](https://github.com/etcd-io/etcd/blob/v3.6.8/server/storage/mvcc/kvstore_txn.go?plain=1#L196)） | `string(key)`、`tw.beginRev+1` |

etcd の受信は gRPC の handler の goroutine、保存は apply の goroutine で起きる（実機で、保存はすべて同じ goroutine だった）。受信の入口では revision がまだ決まらないので、同じ goroutine の Txn の戻りで revision を読んで受信のステップに付けた。

## 案A: etcd のキーと revision で関連付ける

### 試した内容

- 規則（`internal/correlate` の `KeyRev`）: キーと revision が一致するステップをつなぐ。kube-apiserver の書き込み ↔ etcd の受信、kube-apiserver の書き込み ↔ etcd の保存、etcd の保存 ↔ etcd の watch の通知、etcd の watch の通知 ↔ kube-apiserver の受信。kube-apiserver の書き込みと etcd の受信は、成功した Txn（`Succeeded` が true）だけを使う。失敗した Txn の応答の revision はその時点の etcd の revision で、別の書き手がそのキーに書いた revision と同じ値になりうるため。
- etcd の watch の通知は `(*watchableStore).notify` の入口で観測した（[watchable_store.go#L493](https://github.com/etcd-io/etcd/blob/v3.6.8/server/storage/mvcc/watchable_store.go?plain=1#L493)。`rev`、`string(evs[0].Kv.Key)`）。

### 結果（実機。条件 `a`）

| 書き込み | N（seq / par） | apiserver の書き込みのステップ | 書き込み → etcd の受信 | 書き込み → etcd の保存 | etcd の watch の通知 → apiserver の受信 |
| --- | --- | --- | --- | --- | --- |
| Deployment | 30 / 10 | 30 / 10 | 30/0/0、10/0/0 | 30/0/0、10/0/0 | 30/0/0、10/0/0 |
| ReplicaSet | 30 / 10 | 30 / 10 | 30/0/0、10/0/0 | 30/0/0、10/0/0 | 30/0/0、10/0/0 |
| Pod | 90 / 30 | 90 / 30 | 90/0/0、30/0/0 | 90/0/0、30/0/0 | 90/0/0、30/0/0 |
| binding | 90 / 30 | 90 / 30 | 90/0/0、30/0/0 | 90/0/0、30/0/0 | 90/0/0、30/0/0 |

- すべての書き込みと watch の通知で、両側のステップが正しい相手1つにつながった。保存のステップの revision は、クライアントが受けた resourceVersion と一致した（保存の列の「つながった」は、キーと revision の両方が正解と一致したものだけを数える）。
- 送信と関係のないステップ（リースの更新など。kube-apiserver の書き込み 21、etcd の保存 21 など）は、送信のステップに1つもつながらなかった（`links between sent and unrelated steps: 0`）。
- 突き合わせ（条件 `cross`、案A と案B の tracepoint を両方置いた実行）: kube-apiserver の書き込み 368 のすべてで、キーと revision によるつながりと traceparent によるつながりが同じ etcd の受信を指した（一致 368、不一致 0、片方だけ 0）。
- watch の確かめ: `notify` は etcd の apply の goroutine（1つ）で呼ばれるので、通知がどのストリームに送られたかは分からない（4つのリソースの通知がすべて goroutine 104 だった）。etcd の側で止まった時刻は、351 組すべてで kube-apiserver の側より前だった。
- 実機の測定では、競合で失敗した Txn は起きなかった（`Succeeded` が false の書き込みは0）。失敗した Txn を関連付けない規則は、作ったデータのテストだけで確かめた。

### 計測した値

[計測した値のまとめ](#計測した値のまとめ)の表の `a` の行。1回の送信あたりの命中は kube-apiserver 16.1 回、etcd 32.4 回。待っているあいだ（送信なし）の命中は、kube-apiserver の書き込みと etcd の各位置で1分に 18 回（リースの更新など）。

## 案B: gRPC のメタデータを観測する

### 試した内容

- 観測: kube-apiserver が gRPC のヘッダーを作る行（grpc-go v1.79.3 の [http2_client.go#L614](https://github.com/grpc/grpc-go/blob/v1.79.3/internal/transport/http2_client.go#L614) の `if` の中。`callHdr.Method`、`md`、`added`）と、etcd の unary と stream の interceptor でメタデータを読んだ直後の行（[interceptor.go#L57](https://github.com/etcd-io/etcd/blob/v3.6.8/server/etcdserver/api/v3rpc/interceptor.go?plain=1#L57)、[#L228](https://github.com/etcd-io/etcd/blob/v3.6.8/server/etcdserver/api/v3rpc/interceptor.go?plain=1#L228)。`info.FullMethod`、`md`）。kube-apiserver のヘッダーの作成は、書き込みと同じ goroutine で同期に起きる。
- 規則（`Traceparent`）: kube-apiserver の書き込みを、同じ goroutine でその直前に作った Txn のヘッダーの traceparent に、etcd の受信を、同じ goroutine で直前に読んだ Txn のメタデータの traceparent に結び、traceparent が一致するものをつなぐ。
- 3つの設定で試した。
  - `b-off`: kube-apiserver に tracing の設定を渡さない（デフォルト）。
  - `b`: `--tracing-config-file` で `samplingRatePerMillion: 0` を渡す（送り先は誰も待ち受けていない 127.0.0.1:4317）。
  - `b-passthrough`: 設定を渡さず、クライアントが HTTP の `traceparent` ヘッダーを付けた送信と付けない送信を1回ずつ送る。

### 結果（実機）

- `b-off`: etcd が受けた unary のメタデータは `:authority`、`content-type`、`user-agent`、`grpc-accept-encoding`、`client-api-version` の5つで、590 回の観測で、どのキーも値は1種類だった。書き込みを区別できる値はなく、どの書き込みもつながらなかった（書き込み → etcd の受信が全種類で 0）。
- `b`: すべての gRPC の呼び出し（Txn、Range）に traceparent（sampled のフラグは `00`）が付き、書き込み → etcd の受信は全種類で正しい相手1つにつながった（seq 30/30/90/90、par 10/10/30/30）。`APIServerTracing` は v1.34 で GA になりデフォルトの値に固定されていて（[kube_features.go#L345-L349](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/features/kube_features.go?plain=1#L345-L349)）、etcd のクライアントには常に otelgrpc が付く（[etcd3.go#L322-L332](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/storage/storagebackend/factory/etcd3.go?plain=1#L322-L332)）。設定がないときの TracerProvider は noop で、span の文脈を作らないので traceparent が付かない、と読める（`b-off` の結果と合う）。
- 書き込み → etcd の保存と、watch の通知はつながらない（全種類で 0）。保存は apply の goroutine で起き、メタデータを持たない。watch のメタデータは gRPC のストリームを開いたときに1回だけ届き、通知ごとの値はない。この実験の実行では、ストリームはアタッチの前（kube-apiserver の起動時）に開いていたので、stream の interceptor は一度も止まらなかった（`cross` の `stream-md` が 0）。
- `b-passthrough`: tracing の設定がなくても、クライアントが付けた traceparent が、そのまま etcd への Txn のメタデータに入った（kube-apiserver のヘッダー 1、etcd のメタデータ 1、値はクライアントが送ったものと同じ `...-b7ad6b7169203331-01`）。付けなかった送信では、etcd のメタデータに traceparent はなかった。HTTP の tracing のフィルターは GA のゲートで常に入り（[config.go#L1072-L1074](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/server/config.go?plain=1#L1072-L1074)）、`system:masters` などの特権のグループからの送信は親の span の文脈を受け入れる（[traces.go#L88-L93](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/endpoints/filters/traces.go?plain=1#L88-L93)）。この実験のトークンは `system:masters` で、特権のないユーザーの送信は試していない。kubectl、kube-controller-manager、kube-scheduler は traceparent を付けないので、この変形ではそれらの書き込みはつながらない見込み（推測。試していない）。

### 計測した値

[計測した値のまとめ](#計測した値のまとめ)の `b` の行（`samplingRatePerMillion: 0`）。tracing の設定だけを入れて Delve をアタッチしない `none-tc0` は、設定なしの `none` と時間の範囲が重なり、差は見えなかった。

## 案C: etcd の watch の送信の関数を観測する

書き込みの観測と規則は案A と同じで、etcd の watch の通知を観測する位置だけを変えた。3つの位置を試した。

| 変形 | 位置 | 読んだ値 |
| --- | --- | --- |
| C1（条件 `c`） | `(*watchWatchServer).Send` の入口（[rpc.pb.go#L6948](https://github.com/etcd-io/etcd/blob/v3.6.8/api/etcdserverpb/rpc.pb.go?plain=1#L6948)） | WatchId、revision、イベントの数、作成と取り消しのフラグ、イベント3つまでのキーと revision（11 の式） |
| C2（条件 `cmin`） | 同じ | WatchId、イベントの数、1つ目のイベントのキーと revision（4 の式） |
| C3（条件 `cloop`） | `sendLoop` の、応答に入れるイベントごとの行（[watch.go#L433](https://github.com/etcd-io/etcd/blob/v3.6.8/server/etcdserver/api/v3rpc/watch.go?plain=1#L433)） | `wresp.WatchID`、`i`、`string(evs[i].Kv.Key)`、`evs[i].Kv.ModRevision` |

### 結果（実機）

- 3つとも、書き込みと watch の通知の採点は案A と同じで、すべて正しい相手1つにつながった（`results/summary.txt` の `c`、`cmin`、`cloop`）。
- watch の確かめ: 3つとも、リソースごとに etcd の送信の goroutine と kube-apiserver の受信の goroutine が1対1だった（例: C3 で Pod の通知 258 回がすべて etcd の goroutine 449 → kube-apiserver の goroutine 876）。etcd の側で止まった時刻は、すべての組（351〜352）で kube-apiserver の側より前だった。案A の `notify` と違い、通知がどのストリームに送られたかが分かる。
- WatchId は、4つのリソースの通知のすべてで 0 だった（リソースごとに別の gRPC のストリームで、ID はストリームの中だけで決まる）。WatchId は関連付けの値に使えない。
- C1 と C2 の `Send` は、イベントのない応答（進み具合の通知など）でも止まる。C1 の実行では、Send 413 回のうち 61 回がイベントなしだった。C3 の行は、イベントのない応答では止まらず、待っているあいだの命中は1分に 6.0 回で、kube-apiserver の受信の命中（6.0 回）と同じだった。
- 1つの応答に2つ以上のイベントが入った Send は、この実行では起きなかった（イベントありの Send 352 回すべてが1イベント）。

### 計測した値

[計測した値のまとめ](#計測した値のまとめ)の `c`、`cmin`、`cloop` の行。

- C1 の時間（中央値 329.7 ms、範囲 285.6〜392.4 ms）は、案A（194.8〜275.0 ms）と範囲が重ならない。C2（204.9〜279.6 ms）と C3（177.7〜280.4 ms）は案A と重なる。C1 と C2 は位置が同じで式の数だけが違うので、C1 の遅れは式の数（範囲の外を指す式の評価の失敗を含む）によると見られる。ただし各条件1回ずつの実行で、順序を入れ替えた測定はしていない。

### 下調べで見込んだこと（実機では確かめていない）

- etcd が遅れた watcher に送るとき（`syncWatchers` と `moveVictims`）は、`notify` を通らずに `w.send` を直接呼ぶ（[watchable_store.go#L298](https://github.com/etcd-io/etcd/blob/v3.6.8/server/storage/mvcc/watchable_store.go?plain=1#L298)、[#L389](https://github.com/etcd-io/etcd/blob/v3.6.8/server/storage/mvcc/watchable_store.go?plain=1#L389)）。このとき案A の `notify` には現れず、kube-apiserver の受信が「関連付けられなかった処理」に残る見込み。`sendLoop` を通る C1〜C3 には現れる。この経路では1つの応答に複数のイベントが入りうるので、1つ目のイベントしか読まない C2 は残りを取りこぼす。C3 はイベントごとに止まるので取りこぼさない見込み。

## 計測した値のまとめ

測り方は 0004 にならった。時間は、監査ログの Deployment の作成の `requestReceivedTimestamp` から、その送信の3つの binding の `stageTimestamp` のうち最も遅いものまで（1回ずつ順に送った30回。p95 は小さい順に `ceil(0.95 × 30)` = 29 番目）。CPU は30回の送信の始めと終わりの `/proc/<pid>/stat` の utime と stime の差を経過時間で割った値、メモリは終わりの `VmHWM`。`dlv(apiserver)` と `dlv(etcd)` は各 Delve のプロセス。アタッチは `dlv attach` の開始から両方の tracepoint を置き終えるまで。

| 条件 | 中央値 | p95 | 最小〜最大 | apiserver の CPU / VmHWM | etcd の CPU / VmHWM | dlv(apiserver) の CPU / VmHWM | dlv(etcd) の CPU / VmHWM | アタッチ | 命中（1回の送信あたり、apiserver + etcd） |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `none` | 24.6 ms | 31.8 ms | 20.9〜44.0 ms | 112.7% / 309 MB | 35.2% / 50 MB | - | - | - | 0 |
| `none-tc0` | 25.1 ms | 27.9 ms | 20.9〜39.9 ms | 110.6% / 277 MB | 36.8% / 50 MB | - | - | - | 0 |
| `a` | 227.3 ms | 260.5 ms | 194.8〜275.0 ms | 20.4% / 280 MB | 10.5% / 51 MB | 35.2% / 481 MB | 73.3% / 124 MB | 2.6 秒 | 16.1 + 32.4 |
| `b` | 216.9 ms | 275.2 ms | 191.2〜294.2 ms | 20.0% / 274 MB | 8.9% / 51 MB | 40.8% / 482 MB | 54.7% / 123 MB | 2.6 秒 | 19.9 + 19.9 |
| `c`（C1） | 329.7 ms | 379.5 ms | 285.6〜392.4 ms | 16.1% / 292 MB | 7.6% / 53 MB | 20.6% / 514 MB | 79.2% / 126 MB | 2.0 秒 | 16.1 + 33.1 |
| `cmin`（C2） | 250.4 ms | 272.1 ms | 204.9〜279.6 ms | 18.2% / 280 MB | 9.0% / 51 MB | 28.6% / 465 MB | 74.6% / 123 MB | 2.6 秒 | 16.1 + 33.0 |
| `cloop`（C3） | 228.0 ms | 273.7 ms | 177.7〜280.4 ms | 20.9% / 289 MB | 9.8% / 52 MB | 32.4% / 475 MB | 67.9% / 121 MB | 2.1 秒 | 16.1 + 32.3 |

読み取れること。

- 追跡なし（24.6 ms）に対し、アタッチした条件は 1回の送信（8つの書き込み）あたり約 0.2〜0.3 秒延びた。命中1回あたりに直すと、(中央値の差) ÷ (命中回数) で、案A が 4.2 ms、案B が 4.8 ms、C1 が 6.2 ms、C2 が 4.6 ms、C3 が 4.2 ms（中央値どうしの粗い見積もりで、ばらつきは見ていない）。
- 追跡なしの CPU が 100% を超えるのは、30回の送信が約1秒で終わり、その間に kube-apiserver が複数のコアを使うため。アタッチした条件では経過時間が延びるので、率は下がる。CPU の率は条件どうしの比較に使わない。
- Delve のメモリは、kube-apiserver にアタッチしたもので 465〜514 MB、etcd で 121〜126 MB だった。
- 案A、案B、C2、C3 の時間の範囲は互いに重なり、この測定では差を言えない。

## 要件の受入条件の判定

| 受入条件 | 判定 |
| --- | --- |
| replicas: 3 の Deployment を送信する | 未判定。kubectl、kube-controller-manager、kube-scheduler のステップを含むトレース全体は作っていない。kube-apiserver と etcd のあいだの部分（ReplicaSet、Pod、binding の書き込みでの、etcd での受信と保存、watch の通知）は、模擬した書き込みで、案A と案C の観測で並ぶことを確かめた。kube-controller-manager と kube-scheduler が送る本物の書き込みも、kube-apiserver の同じ REST の処理と同じ `OptimisticPut` を通るので同じようにつながる見込み（推測）。本物の controller は status の更新なども書くが、それもキーと revision を持つ書き込みとしてつながる見込み（推測） |
| Deployment を送信して、etcd での保存のステップを開く | 関連付けの部分は案A（と案C）で満たした: 保存のステップは kube-apiserver の書き込みのステップとキーと revision でつながり、revision は REST の応答の resourceVersion と一致した（Deployment 40 件すべて）。案B だけでは保存のステップにつながらない。etcd のステップでスタックトレース、引数とローカル変数、ソースコードを確認できるかは、この実験では見ていない（tracepoint で式の値を読んだだけ。etcd の `(*EtcdServer).Txn` で止めて読めることは 0008 で確かめた）。UI がないので、受入条件の全体は未判定 |
| トレースのステップどうしの関連付けを開く | 関連付けのデータに、根拠の種類と値を持たせられることを確かめた（`Link` の `Basis` と `Value`。例: `keyrev` の `/registry/pods/default/d-2-rs-0@124`、`traceparent` の `00-b0c2…7237-73e9…148f-00`）。UI での表示は未判定 |

## 関連付けの規則のテストと変異

- `internal/correlate/correlate_test.go` は、実機で見た揺れを入れた作ったデータで規則を確かめる: etcd の受信と保存の順の入れ替わり、関係のないリースの更新、イベントのない Send、2つのイベントを入れた Send、競合で失敗した binding の Txn（応答の revision が別の書き手の保存と同じ値）とそのやり直し、1つの Txn で2つのキーを書いた保存、gRPC の再試行で2回作ったヘッダー。同じキーを2つの watcher が見ているときに、キーと revision では相手が決まらないこと（2つ以上の相手につながる）も、規則の限界としてテストで固定した。
- `mutate.sh` は8つの変異（revision を比べない、キーを比べない、失敗した Txn も関連付ける、watch をつながない、Txn の応答の revision を受信に付けない、Send の2つ目以降のイベントを捨てる、sendLoop のイベントの revision を読まない、goroutine の最初の Txn のヘッダーを使う）を入れ、すべてでテストが落ちることを確かめた（`results/mutate.txt`）。案B の規則の「メソッドが Txn であることの確かめ」は、同期の呼び出しでは Txn のヘッダーが必ず後に来て上書きするので、外してもテストで見分けられず、変異の対象にしていない。

## 実機で分かった、アタッチ方の注意（#29 と実装に要る情報）

- `dlv attach --continue` で動かしたままの kube-apiserver に、`Halt` してから tracepoint を置こうとすると、最初の `CreateBreakpoint` が5分以上戻らなかった（etcd では同じ手順で 0.1 秒で置けた）。`--continue` を付けずにアタッチ（止まった状態）、tracepoint を置いてから `Continue` すると 2〜3 秒で置けた。原因は調べていない（results/ に記録なし）。
- `-trimpath` なしでビルドした etcd では、DWARF のファイルのパスがビルドしたマシンの絶対パスなので、`go.etcd.io/etcd/server/v3/etcdserver/v3_server.go:200` のようにモジュールのパスで書いた位置は合わず、Delve は位置を `:0` と表示し、その tracepoint は一度も止まらなかった。`etcdserver/v3_server.go:200` のようにパスの末尾で書くと置けた。tracer は `:0` に解決した位置をエラーとして止めるようにした（0002 で見た「`:0` の tracepoint は止まらない」と同じ現象。results/ に記録なし）。
- Delve の式では、名前のない戻り値（`~r0`）を書けなかった（`could not find symbol value for r0`）。etcd の Txn の応答は、戻りの行で `resp.(*etcdserverpb.TxnResponse)` の型アサーションで読んだ。型アサーションを含む式の結果の名前は式と違う（`data.Header.Revision`）ので、tracer は設定に書いた式を名前にして記録した（results/ に記録なし）。
- 同じポートで dlv を続けて起動すると、前の dlv が終わりきらず `address already in use` になったことがあった。`lib.sh` はポートが空くまで待つ。

## 選んだ案と理由

**関連付けの値は案A（etcd のキーと revision）。etcd の watch の通知のステップは、案C の変形 C3（`sendLoop` のイベントごとの行）で観測する。** 書き込みの観測は案A の4か所（kube-apiserver の `OptimisticPut` の戻り、etcd の `Txn` の入口と戻りの行、mvcc の `put`）、watch の受信は `parseEvent` の入口。

- 要件を満たすか: 案A と案C は、書き込み4種類と watch の通知のすべてで、両側のステップが正しい相手1つにつながった。保存のステップの revision は resourceVersion と一致し、要件が名指しする「etcd のキーと revision」での関連付けになる。規則の入力と独立した確かめとして、traceparent との突き合わせ（368 件すべて一致）と、watch のストリームの goroutine の1対1と時刻の順を確かめた。案B は、書き込み → etcd の受信だけがつながり、保存と watch の通知はつながらない。さらに kube-apiserver に tracing の設定を渡す必要がある（設定なしでは何もつながらない）。
- watch の観測の位置に C3 を選んだ理由: 3つとも実機ではすべてつながった。C3 は、案A の `notify` と違ってどのストリームへの通知かが分かり、遅れた watcher への送信（`notify` を通らない経路）も通る見込みで（推測）、C1 と C2 の `Send` と違ってイベントのない応答で止まらず、イベントごとに止まるので複数のイベントの応答を取りこぼさない見込み（推測）。時間は案A と範囲が重なり、C1 より短い。
- 計測した値: 案A、案B、C2、C3 の差はこの測定では言えない。C1 は式が多いぶん遅い。命中1回あたり約 4〜6 ms。
- 実装と保守の手間: 案A と C3 は Kubernetes の設定を変えない。C3 だけが etcd の関数の中の行を指すので、etcd のバージョンが変わったら行を合わせ直す必要がある（ほかの位置は関数の入口か戻り）。関数の単位で観測したいときは、C1 か C2（`Send`）を代わりに使える。C2 は1つ目のイベントしか読まないので、イベントの数が2以上の通知を「取りこぼしがある」とフラグを付ける必要がある。

人に決めてほしい点（どれも要件や記録された判断は変えない。実装のときに選ぶ）。

1. etcd の watch の観測を、行を指す C3 にするか、関数の入口の `Send`（C1 か C2）にするか。C3 は etcd のバージョンごとに行の対応が要り、`Send` は進み具合の通知で余分に止まり、複数のイベントの扱いに式かフラグが要る。
2. 同じキーを2つ以上の watcher が見る構成（kube-apiserver を複数動かす、watch cache を無効にしたリソースがある）では、キーと revision だけでは「どの etcd の送信が、どの kube-apiserver の受信か」が決まらない（テストで固定した限界）。フェーズ1の構成（kube-apiserver 1つ、watch cache あり）では、リソースごとに etcd の watch のストリームが1つだった（実機）。複数の構成を扱うときは、gRPC のストリームの対応（接続の情報など）を別に観測する必要がある。

## 試せなかったこと、未確認のこと

- kube-controller-manager と kube-scheduler を動かした本物の送信（模擬した書き込みで代えた）。kubectl からの送信。
- etcd のステップでのスタックトレース、引数とローカル変数の記録（式の値だけを読んだ）。UI での表示。
- 遅れた watcher への送信（`syncWatchers`、`moveVictims`）と、複数のイベントを含む応答。この実行では起きなかった。
- 競合で失敗した Txn（実機では起きなかった。作ったデータのテストだけ）。
- 案B の `b-passthrough` での、特権のないユーザーの送信。
- 時間の測定は各条件1回ずつで、条件の順序を入れ替えていない。Mac（OrbStack、arm64）では試していない。
- Delve の eBPF のバックエンドなど、ほかの追跡の方式での負荷（0004 の対象）。
