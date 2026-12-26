# 0013 関連付けのルールの2つの前提を実機で確かめる

- 関係する Issue: #97（#32 の組み込みの関連付けのルール、0003、0009）
- 状態: Linux の VM で試した（2026-12-13）。2つの前提は、この構成では一致した。ただし前提2は、ルールが見分けるべき場合（goroutine の使い回し）が記録に出ず、そこは確かめられていない。ルールを直す Issue は立てない
- 試した環境: クラウドの作業環境の Linux の VM（Firecracker、カーネル 6.18.44、x86_64、4 CPU）。etcd v3.6.8（コミット `4e814e204934c3c682d9e185db1dfb646d2510b3`）を Go 1.24.13 の `-N -l`、Kubernetes v1.36.0（コミット `ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）の kube-apiserver と kube-scheduler を Go 1.26.2 の `-N -l` でビルドした。記録はこのツールの eBPF の Tracer（`internal/adapter/tracer/ebpf`）と組み込みの観測箇所（`probecatalog/builtin`）。手順とデータは [experiments/correlation-premises](../../experiments/correlation-premises/)。

組み込みの関連付けのルールのうち2つは、前提をソースから読んだだけで、実機で確かめていなかった。

1. `resource-version`: kube-apiserver が etcd の watch で受けたイベントの ModRevision（`apiserver-etcd-watch-recv` の `revision`）と、kube-scheduler が受け取った Pod の resourceVersion（`scheduler-queue-add` の `resourceVersion`）が同じ値になる。etcd3 の watcher までは読めたが、cacher から informer までは追っていなかった（0003 では「見込み」）。
2. `etcd-txn-goroutine`: etcd の Txn の受信（`etcd-txn-recv`）と、同じ Txn の書き込みの戻り（`etcd-txn-done`）が同じ goroutine で動き、その間に同じ goroutine で別の Txn が起きない。grpc-go v1.71.1 は stream ごとに goroutine を作ると読んだ（0009）。

## 比べる基準

- 前提1: `scheduler-queue-add` の1件ごとに、`resourceVersion` と同じ値の `revision` を持つ `apiserver-etcd-watch-recv` があり、そのキーが同じ Pod（`/registry/pods/<namespace>/<name>`）か。
- 前提2: etcd の `etcd-txn-recv` の1件ごとに、同じ goroutine で次に起きる Txn の観測が、同じキーの `etcd-txn-done` か。前に受信のない `etcd-txn-done` がないか。
- 記録を組み込みのルールそのものに通して、上の組が1件ずつ結ばれるか（Python の解析はルールの書き直しなので、それだけでは足りない）。
- 解析が不一致を見落とさないこと（記録を壊すと「一致しない」になること）。

## やったこと

- etcd、kube-apiserver、kube-scheduler（どれも `-N -l`）と Node の模擬（selfsim）を起動し、3つのプロセスに組み込みの観測箇所をすべて eBPF の uprobe で置いた（置けなかった観測箇所はない、`recorder.log`）。
- 60秒のうち50秒、Pod（`pause:3.10`、Node に合わないので予定されない）を作り、0.5秒後にラベルを merge-patch で変え、0.5秒後に2つ前の Pod を `gracePeriodSeconds=0` で消す、を繰り返した。
- 記録を [analyze.py](../../experiments/correlation-premises/analyze.py) で照らし、[mutate.sh](../../experiments/correlation-premises/mutate.sh) で記録を壊して照らし直した。
- 記録を組み込みのルールに通すテスト（`internal/adapter/correlationrule/builtin/record_test.go` の `TestRecordResourceVersion`、`TestRecordEtcdTxnGoroutine`）を書いた。正解はルールの入力とは別の値で決める（結んだ watch の受信のキーが Pod のキーと同じ、受信と戻りが同じ goroutine で同じキー）。

送った要求（`results/run1/sent.txt`）は、作成 48、変更 48、削除 46 で、すべて成功した。

## 結果

記録の件数（`results/run1/summary.json`）。取りこぼしは 0。

| コンポーネント | 観測箇所 | 件数 |
| --- | --- | --- |
| etcd | etcd-txn-recv / etcd-txn-done | 365 / 365 |
| etcd | etcd-mvcc-put / etcd-watch-notify | 298 / 282 |
| kube-apiserver | apiserver-etcd-write / apiserver-etcd-watch-recv | 297 / 280 |
| kube-scheduler | scheduler-queue-add | 48 |

### 前提1: resourceVersion と revision（一致した）

- `scheduler-queue-add` 48 件すべてで、`resourceVersion` と同じ値の `revision` の `apiserver-etcd-watch-recv` があり、そのキーは同じ Pod だった（違うキーだけが一致したもの 0、相手がないもの 0、値が読めないもの 0）。
- 48 件すべてで、一致したのはその Pod のキーで最初の watch のイベント（作成）だった。
- `scheduler-queue-add` が起きたのは作成のときだけで、ラベルの変更では起きなかった（変更は queue への追加の関数を通らない）。このため、更新のイベントの resourceVersion は、この実験では確かめていない。ルール `resource-version` の kube-controller-manager の更新のイベント（`kcm-deployment-update-event`）への辺は、この実験の範囲の外。

### 前提2: etcd の Txn の goroutine（一致した）

- `etcd-txn-recv` 365 件すべてで、同じ goroutine で次に起きた Txn の観測は、同じキーの `etcd-txn-done` だった（ほかの観測が挟まったもの 0、次がないもの 0）。前に受信のない `etcd-txn-done` も 0、goroutine の番号が 0 のものも 0。
- 365 件の Txn は 365 個の別の goroutine で動いた。同じ goroutine が2つ以上の Txn を受けたことは一度もなかった。grpc-go が呼び出しごとに goroutine を作るという読みと合う。
- 裏返すと、この記録では、goroutine が同じなら、キーや前後を見なくても結べてしまう。ルールが見分けなければならない「同じ goroutine が Txn を続けて受ける」場合は記録に1件も出ず、ルールがその場合に正しく結ぶかは、この記録では確かめられない。
- `etcd-txn-done` の `succeeded` は 344 件が true、21 件が false（比べる条件が合わなかった Txn）。false の Txn も同じ goroutine で結べた。

### おまけ: kube-apiserver の書き込みと etcd の Txn の戻り

`apiserver-etcd-write` 297 件のうち 296 件で、キーと `revision` が同じ `etcd-txn-done` があった。合わなかった1件は記録の終わり（64.17 秒）で、記録の道具が etcd の観測箇所を先に外したあとに kube-apiserver が書いたもの。記録の外し方の順による。

### 組み込みのルールに通した結果

- `resource-version`: `scheduler-queue-add` 48 件すべてに、同じ Pod のキーの `apiserver-etcd-watch-recv` がちょうど1件結ばれた。
- `etcd-txn-goroutine`: `etcd-txn-done` 365 件すべてに、同じ goroutine で同じキーの `etcd-txn-recv` がちょうど1件結ばれ、受信の側からも1件ずつだった。
- ルールの変異（`builtin/mutate.sh` の21個）を、この2つのテストだけで確かめると（`RUN=TestRecord ./mutate.sh`）、落ちたものは0だった。「etcd の受信を goroutine で分けない」「前後を見ない」でも結果は変わらない。記録にルールが見分けるべき場合が出ていないからで、ルールの見分ける部分は、これまでどおり作ったデータのテストで確かめている（パッケージのテスト全体では21個すべて落ちる）。

### 解析の確かめ（mutate.sh）

| 壊し方 | 結果 |
| --- | --- |
| `scheduler-queue-add` の resourceVersion を 1 ずらす | 前提1 が不一致になった |
| `etcd-txn-done` の goroutine を別の番号にする | 前提2 が不一致になった |
| `etcd-txn-done` のキーを変える | 前提2 が不一致になった |

## 選んだ案と理由

2つの前提はどちらも、この記録では一致した。ルールは直さない。ルールのコメントの「実機では確かめていない」を、確かめた範囲と確かめていない範囲を分けて書き直した。

- 前提1: kube-scheduler が Pod の追加で受け取る resourceVersion は、kube-apiserver が etcd の watch で受けた revision と同じ。
- 前提2: goroutine の使い回しが起きない構成（etcd v3.6.8 のデフォルト）では、Txn の受信と戻りは同じ goroutine で動く。ルールが使い回しに耐えるかは実機では確かめておらず、作ったデータのテストだけが根拠。

確かめていないこと:

- 更新のイベント（kube-scheduler の更新、kube-controller-manager の `UpdateFunc`）の resourceVersion。
- etcd の goroutine の使い回し（grpc-go の `NumStreamWorkers` を指定したとき）と、そのときのルールの結び方。etcd v3.6.8 は指定しない。
- 1台の VM、1つの etcd の構成だけ。etcd のクラスタ（複数の member）では試していない。
