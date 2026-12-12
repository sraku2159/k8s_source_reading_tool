# kube-apiserver と etcd のあいだの関連付け（#48）

記録: [docs/experiments/0009-apiserver-etcd-correlation.md](../../docs/experiments/0009-apiserver-etcd-correlation.md)

etcd と kube-apiserver を 127.0.0.1 だけで起動し、Delve の tracepoint を両方に取り付けて、
replicas: 3 の Deployment の送信で起きる書き込み（Deployment、ReplicaSet、Pod 3つ、binding 3つ）を送る。
kube-controller-manager と kube-scheduler は動かさない。それらが送る ReplicaSet、Pod、binding の書き込みは、
`cmd/send` が代わりに送る（模擬）。

## 中身

| ファイル | 役割 |
| --- | --- |
| `env.sh`、`lib.sh` | 場所と版、クラスタの起動と停止、Delve と tracer の取り付けと取り外し |
| `run.sh` | 条件ごとにクラスタを起動し直し、送信して `results/<条件>/` に記録を残す |
| `tracepoints/*.json` | 条件ごとの tracepoint（`<案>-apiserver.json`、`<案>-etcd.json`） |
| `tracing-0.yaml`、`tracing-1000000.yaml` | 案B で kube-apiserver に渡す tracing の設定（`run.sh` は `tracing-0.yaml` だけを使う） |
| `audit-policy.yaml` | 時間の計測に使う監査ログのポリシー（0004 の測り方） |
| `cmd/tracer` | Delve の JSON-RPC のクライアント。`experiments/goroutine-corr/cmd/tracer` を写し、プロセス名、止めてから置く処理、`:0` の位置の検出、式の名前での記録を足した |
| `cmd/send` | 書き込みを送り、応答の resourceVersion を `sent-*.jsonl` に書く（採点の正解） |
| `cmd/analyze` | `corr`（関連付けの採点）と `timing`（時間、CPU、命中回数） |
| `internal/correlate` | ステップの作り方と、2つの規則（`KeyRev`、`Traceparent`）と採点。`correlate_test.go` は実機の揺れを入れた作ったデータで規則を確かめる |
| `mutate.sh` | 規則の要の部分に変異を入れ、テストが落ちることを確かめて元に戻す |

## 条件

| 条件 | kube-apiserver の tracing の設定 | tracepoint |
| --- | --- | --- |
| `none` | なし | なし（Delve を取り付けない） |
| `none-tc0` | `tracing-0.yaml`（samplingRatePerMillion: 0） | なし |
| `a` | なし | `a-*.json`（案A: キーと revision。etcd の watch は `notify`） |
| `b` | `tracing-0.yaml` | `b-*.json`（案B: gRPC のメタデータ） |
| `b-off` | なし | `b-*.json` |
| `c` | なし | `c-*.json`（案C: etcd の watch の送信 `(*watchWatchServer).Send`。書き込みは案A と同じ） |
| `cmin` | なし | `c-apiserver.json` と `cmin-etcd.json`（案C の変形 C2: `Send` で1つ目のイベントだけを読む） |
| `cloop` | なし | `c-apiserver.json` と `cloop-etcd.json`（案C の変形 C3: `sendLoop` のイベントごとの行） |
| `cross` | `tracing-0.yaml` | `cross-*.json`（案A と案B の両方。同じ実行に2つの規則を当てて突き合わせる。負荷の比較には使わない） |
| `b-passthrough` | なし | `b-*.json`。クライアントが HTTP の `traceparent` を付けた送信と付けない送信を1回ずつ |

各条件（`b-passthrough` を除く）で、クラスタの起動後に 60 秒待ち（待っているあいだの命中回数）、慣らしの3回（`w-*`）、
1回ずつ順に30回（`d-*`。時間の計測に使う）、5つずつ同時に2回（`p-*`。処理の入り混じり）を送る。

## 作り直す手順

前提: `/home/claude/exp48`（`env.sh` の `EXP`）に、ソース、ビルドしたバイナリ、秘密を置く。秘密は results/ に入れない。

```sh
EXP=/home/claude/exp48
# ソース（浅いクローン）
git clone --depth 1 --branch v1.36.0 https://github.com/kubernetes/kubernetes.git $EXP/src/k8s   # ecf6dece
git clone --depth 1 --branch v3.6.8 https://github.com/etcd-io/etcd.git $EXP/src/etcd           # 4e814e20
# etcd: 0008 の案B（Go は etcd の .go-version の 1.24.13）
(cd $EXP/src/etcd/server && GOTOOLCHAIN=go1.24.13 CGO_ENABLED=0 go build -gcflags='all=-N -l' \
  -ldflags="-X=go.etcd.io/etcd/api/v3/version.GitSHA=$(git -C .. rev-parse --short HEAD)" -o $EXP/bin/etcd .)
# kube-apiserver: DBG=1 と同じ -gcflags（Go は .go-version の 1.26.2）。make を使わず go build を直接呼ぶ
(cd $EXP/src/k8s && GOTOOLCHAIN=go1.26.2 CGO_ENABLED=0 go build -mod=vendor -gcflags='all=-N -l' -o $EXP/bin/kube-apiserver ./cmd/kube-apiserver)
# 実験のコード
GOTOOLCHAIN=go1.26.2 go build -o $EXP/bin/tracer ./cmd/tracer
GOTOOLCHAIN=go1.26.2 go build -o $EXP/bin/send ./cmd/send
GOTOOLCHAIN=go1.26.2 go build -o $EXP/bin/analyze ./cmd/analyze
# 使い捨ての秘密（ServiceAccount の鍵と、system:masters のトークン）
mkdir -p $EXP/secrets && cd $EXP/secrets && openssl genrsa -out sa.key 2048 && openssl rsa -in sa.key -pubout -out sa.pub
T=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n'); echo "$T,admin,admin-uid,\"system:masters\"" > tokens.csv; echo -n "$T" > token
```

Delve は、etcd（Go 1.24.13）に v1.26.3、kube-apiserver（Go 1.26.2）に v1.27.2 を使う（`env.sh`）。

```sh
./run.sh                 # none none-tc0 a b b-off c cross
./run.sh cmin cloop b-passthrough
```

## results/ から記録の値を作り直す

```sh
A=$EXP/bin/analyze
$A corr results/a keyrev          # 案A の採点（表「書き込みごとのつながり」）
$A corr results/c keyrev          # 案C（C1。cmin、cloop も同じ）
$A watchcheck results/cloop       # watch のつながりを goroutine の組と時刻の順で確かめる
$A corr results/b traceparent     # 案B
$A corr results/b-off traceparent # 案B（tracing の設定なし）
$A corr results/cross cross       # 案A と案B の突き合わせ
for c in none none-tc0 a b c cmin cloop; do $A timing results/$c; done   # 時間、CPU、メモリ、命中回数
./summarize.sh                    # 上をまとめて表示する（記録の表はこの出力から作った）
./mutate.sh                       # 規則の変異の確かめ
GOTOOLCHAIN=go1.26.2 go test ./...
```

`results/<条件>/` の中身:

- `events-apiserver.jsonl.gz`、`events-etcd.jsonl.gz`: tracepoint で止まった記録（`cmd/tracer` の出力）
- `sent-warmup.jsonl`、`sent-seq.jsonl`、`sent-par.jsonl`: 送った書き込みと、応答の resourceVersion
- `audit.tsv`: 監査ログから、resource、subresource、name、requestReceivedTimestamp、stageTimestamp、応答のコードだけを残したもの
- `cpu.tsv`: ラベル、プロセス、utime、stime（`CLK_TCK` は 100）、VmRSS（kB）、VmHWM（kB）、時刻
- `idle-start.txt`、`idle-end.txt`: 待っているあいだの始めと終わり（UTC）
- `attach.txt`: Delve の取り付けから、両方の tracepoint を置き終えるまでの秒数
- `tracer-*.log`: 置いた tracepoint の位置と、止まった回数
