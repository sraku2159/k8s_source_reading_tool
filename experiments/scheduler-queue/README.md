# kube-scheduler 独自のキューでの関連付けの実験

[docs/experiments/0003-scheduler-queue.md](../../docs/experiments/0003-scheduler-queue.md) の実機での試行に使ったコードと手順です。結果の読み方と結論は、その文書に書きます。

## 中身

| パス | 役割 |
| --- | --- |
| `lib.sh` | コントロールプレーンの起動と停止、Node の模擬、Delve の取り付け。Issue #3 のブランチ `issue-3-goroutine` の `experiments/goroutine-corr/lib.sh` を写し、Node の模擬（Issue #2 の selfsim）を足して、Delve を kube-scheduler に取り付けるようにした |
| `audit-policy.yaml` | 監査ログの設定。Deployment、ReplicaSet、Pod の作成は RequestResponse、binding の POST は Request にし、UID と resourceVersion を残す |
| `deploy.yaml` | 送信する replicas: 3 の Deployment。`NAME` を送信ごとに置き換える |
| `tracepoints/a.json`、`b.json`、`c.json` | 案A（キューに出し入れする関数）、案B（スケジューリングの各段階の関数）、案C（案B に案A のキューに入れる関数を足したもの）の tracepoint。`vars` は止まったときに評価する式 |
| `tracepoints/iface.json` | interface の型の引数を Delve で読めるかを確かめた tracepoint（v1.37.0 のキューの関数の引数が interface になるため） |
| `cmd/tracer` | Delve の headless サーバーに JSON-RPC でつなぎ、tracepoint を置いて、止まるたびに goroutine の ID、goroutine の最初の関数、式の値を JSON Lines で書き出す。Issue #3 の `cmd/tracer` を写したもの |
| `cmd/analyze` | tracer の記録、kube-scheduler のログから抜き出した行、監査ログから抜き出した列から、Pod ごとのトレースを組み立てて数を出す。形を受入条件の定義（記録の順と、停止の番号の順に並べ直したもの）、Pod ごとの並びの組、Issue #3 の提案の定義で数え、関連付けに使わなかった観測（ログの行の数）で確かめる |
| `internal/correlate` | Pod の UID で結ぶ規則（案A、案B、案C）と、ログの namespace/name で結ぶ規則（案D）（`correlate.go`）、形の定義（`shape.go`）、関連付けに使わなかった観測での確認（`checks.go`）と、その単体テスト（受入条件の行をテストにしたもの） |
| `mutate.sh` | `internal/correlate` の規則と形の定義に1つずつ変異を入れ、単体テストが落ちることを確かめる。Issue #3 の `mutate.sh` にならった。関連付けの根拠の値（`Link.Value`）を Pod の値から作る変異は、関連付けの条件のもとではイベントから読んだ値と同じ値になる等価な変異なので、入れていない |
| `run.sh` | 1回の実験。クラスタと Node を起動し、案ごとに Delve を取り付けて Deployment を送り、`extract.sh` と `analyze.sh` で集計する |
| `extract.sh` | 集めた記録から、集計に要る最小の列だけを `results/<実行の名前>/` に書き出す。記録は読むだけで変えない |
| `analyze.sh` | `results/<実行の名前>/` のファイルだけを読んで集計し、`analyze-*.txt` を書く。Mac でも動く |
| `results/` | 実機での結果。`analyze-*.txt` は数、`metrics-*.txt` は時間とメモリ、`events-*.jsonl.gz` は tracer の記録、`schedlog-pods.tsv` は kube-scheduler のログのうち送信した Pod の行（時刻、位置、メッセージ、Pod だけ）、`audit-min.jsonl.gz` は監査ログのうち名前空間 sq の作成と binding の POST の列（時刻、userAgent、動詞、リソース、名前、応答のコード、UID、ownerReferences の UID、resourceVersion だけ）、`sent-*.tsv` は送信した Deployment の名前、UID、resourceVersion。`probe-iface/values.tsv` は `iface.json` の式ごとの結果（読めたかと、読めたときは Delve が示した型か短い値）と回数 |

tracepoint で読む Pod の名前（`ObjectMeta.Name`）は関連付けには使いません。UID と同じオブジェクトから読むので、名前の検査は Delve の読み取りの整合を見るだけです。関連付けの確かめは、kube-scheduler のログの行の数（名前でまとめたもの）と比べて行います。

## 手順

実験用の Linux マシン（OrbStack の `kaidoku-exp`）の中で、このディレクトリを開いて実行します。マシンには、`~/kubernetes` に v1.36.0 のソースと `DBG=1` のバイナリ、mise で Go 1.26.2、`~/go/bin/dlv` に Delve 1.27.2、`~/node-sim/bin/selfsim` に Issue #2 の selfsim が要ります（[experiments/node-sim/README.md](../node-sim/README.md)、Issue #3 の `experiments/goroutine-corr/README.md`）。

```bash
orb start kaidoku-exp
orb -m kaidoku-exp -w /home/$(whoami) bash -l
# マシンの中で
cd <このディレクトリ>
./run.sh run1            # none、a、b、c の順にすべて試す
./run.sh run3 a          # 案だけを選ぶこともできる
SKIP_ANALYZE=1 ./run.sh probe iface   # 集計せずに記録だけを集める
./analyze.sh run1        # 集計だけをやり直す（results/ だけを読むので Mac でも動く）
./mutate.sh              # 変異を入れて単体テストが落ちることを確かめる
```

`run.sh` は案ごとに、Deployment を5つ1つずつ順に送り（`<案>s1`〜`<案>s5`。前の送信の3つの Pod に Node が割り当てられてから2秒待つ）、続けて5つを同時に送ります（`<案>b1`〜`<案>b5`）。最後に Node を cordon してから1つ送り（`<案>r1`）、3つの Pod がスケジューリングできない状態（PodScheduled=False）になってから uncordon します。`none` は Delve を取り付けない状態で、所要時間の基準と案D（kube-scheduler のログ）に使います。

Node（`sim-node-0`）は、Deployment を送る前に selfsim で作り、Ready になるのを待ちます。kube-scheduler が Node を待つ時間がトレースに入らないようにするためです。

証明書、kubeconfig、監査ログ、kube-scheduler のログ、etcd のデータは `~/scheduler-queue/runs/<実行の名前>/` に置き、リポジトリには入れません。

## 気をつけること

- マシンの `kernel.yama.ptrace_scope` が 1 なので、`dlv attach` は sudo で動かします。Delve の headless サーバーは、ループバックの TCP では同じ UNIX ユーザーからの接続だけを受けるので（`--only-same-user`、[sameuser_linux.go#L110-L131](https://github.com/go-delve/delve/blob/v1.27.2/service/internal/sameuser/sameuser_linux.go#L110-L131)）、tracer も sudo で動かします。待ち受けは `127.0.0.1:2345` だけです。この確かめは Unix ソケットとループバックでない待ち受けでは働かないので、`DLV_ADDR` は `127.0.0.1:<port>` に限っています。
- Delve は取り付けたあと kube-scheduler を止めたままにし、tracer が tracepoint を置いてから動かします。tracer を SIGINT で止めると、tracepoint を消し、kube-scheduler を動かしたまま切り離します。
- kube-scheduler は local-up-cluster.sh の既定のとおり leader election なしで動くので、Delve で止めてもリースは切れません。
- 監査ログの時刻（マイクロ秒まで）と比べる時刻は、`date -u +%Y-%m-%dT%H:%M:%S.%6NZ` の1回の取得から作って記録します。
