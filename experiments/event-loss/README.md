# event-loss: 記録中のイベントの取りこぼし

[実験の記録 0028](../../docs/experiments/0028-event-loss.md)（Issue #724、#730）の道具とデータです。

## 中身

| ファイル | 役割 |
| --- | --- |
| `target/` | `target <goroutine の数> <秒数> [goroutine ごとの1秒あたりの回数]`。goroutine ごとに `handle` を繰り返し呼び、終わったら `calls <回数>` を出す |
| `../../internal/adapter/tracer/ebpf/loss_experiment_linux_test.go` | `TestEventLoss`（`-tags experiment`）。`target` を `-N -l` でビルドし、`handle` の入口に eBPF の Tracer を付けて、カーネルのプログラムが動いた回数、受け取ったイベントの数、`Lost` で知らされた数を出す。環境変数は、そのファイルの先頭のコメントのとおり |
| `run.sh` | 条件ごとに `TestEventLoss` を1回ずつ動かし、出力を `results/<名前>/` に残す |
| `results/before/` | 分ける前（main c2c02df）の結果と、CPU のプロファイルの要約（`profile-unlimited.txt`） |
| `results/split/` | 読む goroutine と読み解く goroutine を分けたあとの結果（読み解く goroutine の数は既定の 2） |
| `results/split-workers-1/`、`results/split-workers-3/` | 読み解く goroutine を 1 つと 3 つにしたときの結果 |
| `results/decode-alloc/` | 値の読み解きの割り当てを減らしたあと（#730）の結果。`results/split/rate-100000.txt` は、このあとに main 3a7f569 で動かした |

## 作り直す手順

前提: Linux、root（eBPF を読み込む）、Go。リポジトリの直下で動かす。

```sh
./experiments/event-loss/run.sh experiments/event-loss/results/split
# 読み解く goroutine の数を変えるとき
KAIDOKU_LOSS_GOROUTINES=2 KAIDOKU_LOSS_RATE=75000 KAIDOKU_LOSS_WORKERS=3 \
  go test -tags experiment -run TestEventLoss -count=1 -v ./internal/adapter/tracer/ebpf/
# CPU のプロファイル（session の run の goroutine がどこに時間を使ったか）
go test -c -tags experiment -o /tmp/ebpf.test ./internal/adapter/tracer/ebpf/
KAIDOKU_LOSS_GOROUTINES=1 KAIDOKU_LOSS_CPUPROFILE=/tmp/cpu.prof /tmp/ebpf.test -test.run TestEventLoss -test.v
go tool pprof -top -cum -focus='session\).run' /tmp/ebpf.test /tmp/cpu.prof
```

`results/before/` は、main c2c02df の写しに `target/`、`run.sh`、`TestEventLoss` を置いて動かした。分ける前の Tracer には読み解く goroutine の数の設定がないので、出力の `workers=0` に意味はない。
