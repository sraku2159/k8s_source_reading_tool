# goroutine による関連付けの実験

[docs/experiments/0002-goroutine-correlation.md](../../docs/experiments/0002-goroutine-correlation.md) の実機での試行に使ったコードと手順です。結果の読み方と結論は、その文書に書きます。

## 中身

| パス | 役割 |
| --- | --- |
| `lib.sh` | コントロールプレーンの起動と停止、Delve の取り付け。`cluster_up` と `cluster_down` は Issue #2 のブランチ `issue-2-node-sim` の `experiments/node-sim/lib.sh` を写し、Node の模擬を外した |
| `audit-policy.yaml` | 監査ログの設定。Deployment、ReplicaSet、Pod の作成だけ RequestResponse にし、レスポンスの UID と resourceVersion を残す |
| `deploy.yaml` | 送信する replicas: 3 の Deployment。`NAME` を送信ごとに置き換える |
| `tracepoints/a.json`、`b.json`、`c.json` | 案A、案B、案C の tracepoint。位置は Delve の位置の式（関数名か「ファイル:行」）、`vars` は止まったときに評価する式 |
| `cmd/tracer` | Delve の headless サーバーに JSON-RPC でつなぎ、tracepoint を置いて、止まるたびに goroutine の ID、親の goroutine の情報、式の値を JSON Lines で書き出す |
| `cmd/analyze` | tracer の記録と監査ログから、案ごとにトレースを組み立てて数を出す |
| `internal/correlate` | 案A、案B、案C、案D の関連付けの規則と、その単体テスト（受入条件の行をテストにしたもの） |
| `run.sh` | 1回の実験。クラスタを起動し、案ごとに Delve を取り付けて Deployment を送り、結果を `results/<実行の名前>/` に書く |
| `results/` | 実機での結果。`analyze-*.txt` は数、`metrics-*.txt` は時間とメモリ、`events-*.jsonl.gz` は tracer の記録 |

`tracepoints/a.json` の `dcEnqueue` の `deployment.ObjectMeta.Name` は、採点用の正解（どの送信のハンドラか）を得るためだけに読みます。案A の関連付けには使いません。

## 手順

実験用の Linux マシン（OrbStack の `kaidoku-exp`）の中で、このディレクトリを開いて実行します。マシンには、`~/kubernetes` に v1.36.0 のソースと `DBG=1` のバイナリ、mise で Go 1.26.2、`~/go/bin/dlv` に Delve が要ります。

```bash
orb start kaidoku-exp
orb -m kaidoku-exp bash -l
# マシンの中で
export PATH="$(cd ~ && ~/.local/bin/mise where go@1.26.2)/bin:$PATH"
go install github.com/go-delve/delve/cmd/dlv@v1.27.2   # 初回だけ
cd <このディレクトリ>
./run.sh run4            # none、a、b、c の順にすべて試す
./run.sh run3 a          # 案だけを選ぶこともできる
```

`run.sh` は案ごとに、5つの Deployment を1つずつ順に送り（`<案>s1`〜`<案>s5`）、続けて5つを同時に送ります（`<案>b1`〜`<案>b5`）。案C では、もう1つ送ったあとに replicas を2回続けて変え、workqueue のまとまりを起こします（`cco1`）。`none` は Delve を取り付けない状態で、所要時間の基準と案D（監査ログだけ）に使います。

証明書、kubeconfig、監査ログ、etcd のデータは `~/goroutine-corr/runs/<実行の名前>/` に置き、リポジトリには入れません。

## 気をつけること

- マシンの `kernel.yama.ptrace_scope` が 1 なので、`dlv attach` は sudo で動かします。Delve の headless サーバーは同じ UNIX ユーザーからの接続だけを受けるので、tracer も sudo で動かします。待ち受けは `127.0.0.1:2345` だけです。
- Delve は取り付けたあと kube-controller-manager を止めたままにし、tracer が tracepoint を置いてから動かします。tracer を SIGINT で止めると、tracepoint を消し、kube-controller-manager を動かしたまま切り離します。
- `results/run4` と `results/run5` の案B は、ctx のインターフェースの2つの語を読む式（`*(*[2]uint64)(uintptr(&ctx))`）を足す前の `b.json` で測りました。その式を足した `b.json` で測ったのが `results/ctxprobe` です。
- `results/run3` は、起動したばかりのクラスタで案A だけを試した結果です。最初の送信で ServiceAccount のトークンを取りに行くリクエストが worker の goroutine に入る様子を残しています。
