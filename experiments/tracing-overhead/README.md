# 追跡の負荷の実験

[docs/experiments/0004-tracing-overhead.md](../../docs/experiments/0004-tracing-overhead.md) の実機での試行に使ったコードと手順です。結果の読み方と結論は、その文書に書きます。

## 中身

| パス | 役割 |
| --- | --- |
| `lib.sh` | コントロールプレーンの起動と停止、Node の模擬、プロセスの CPU とメモリの読み取り。Issue #4 のブランチ `issue-4-scheduler-queue` の `experiments/scheduler-queue/lib.sh` を写し、leader election を有効にし（`LEADER_ELECT=true`）、監査ログのポリシーをこの実験のものにした |
| `audit-policy.yaml` | 監査ログの設定。Deployment の作成と binding の作成だけを Metadata で記録する（下調べの文書の「クラスタと送るデータ」のとおり） |
| `deploy.yaml` | 送信する replicas: 3 の Deployment。`NAME` を送信ごとに置き換える |
| `funcs/roots.tsv` | 観測する関数の根（10個）。下調べの文書の「観測する関数の数」の 10 の関数 |
| `funcs/<数>/<プロセス>.json` | 観測する関数の一覧と、追跡を置く位置（プロローグの後の PC と ret の命令の PC）。`gen-funcs.sh` が作る。案A と案C は同じファイルの同じアドレスに取り付ける |
| `gen-funcs.sh`、`cmd/sites` | `funcs/` を作る。根の関数から `bl` の呼び先を幅優先でたどり、Kubernetes のリポジトリの中（vendor を除く）の関数を、根の数の比（3:4:3）で選ぶ |
| `cmd/dlvtrace` | 案A。プロセスごとの Delve の headless サーバーに JSON-RPC でつなぎ、入口に Tracepoint、ret に TraceReturn を置いて、止まるたびの情報を記録に書く。Issue #3 の `cmd/tracer` をもとにした |
| `cmd/ebpftrace` | 案C の試作。cilium/ebpf で uprobe を置き、BPF のプログラム（`prog_linux.go`、cilium/ebpf の asm で書いた）で値を読んで ring buffer に書く |
| `internal/ebpfrec` | 案C の BPF のプログラムが書く記録の形と読み方 |
| `cmd/analyze`、`internal/latency`、`internal/metrics` | 監査ログから送信から binding までの時間を求め、命中回数、CPU、メモリと合わせて要約する |
| `run.sh` | 1つの条件を測る。クラスタを起動し直し、追跡を取り付け、60秒待ち、慣らしを3回、計測を30回送る |
| `run-all.sh` | すべての条件を決まった順に測る。追跡なしは最初、途中、最後の3回測る |
| `b-check.sh` | 案B（`dlv trace --ebpf`）がこのマシンで使えるかを確かめる |
| `env.sh` | 計測の前に記録すること（カーネル、BTF、ptrace_scope、版など）を書く |
| `micro.sh`、`cmd/microbench` | 1回の命中あたりの負荷を、小さいプログラムの関数に同じ `dlvtrace` と `ebpftrace` を取り付けて測る。まだ実機で動かしていない |
| `mutate.sh` | 計測に使うコードに変異を1つずつ入れ、単体テストが落ちることを確かめる。Mac でも動く |
| `results/run1/` | 実機での結果（下の「results の中身」）。2026-12-06 に途中で止めたので、すべての条件はそろっていない（済んだ条件は docs/experiments/0004-tracing-overhead.md の「実機での試行の進み具合」） |

## 手順

実験用の Linux マシン（OrbStack の `kaidoku-exp`）の中で、このディレクトリを開いて実行します。マシンには、`~/kubernetes` に v1.36.0 のソースと `DBG=1` のバイナリ、mise で Go 1.26.2、`~/go/bin/dlv` に Delve 1.27.2、`~/node-sim/bin/selfsim` に Issue #2 の selfsim が要ります。案C の確認のため、`bpftool` と `bpftrace` を apt で入れました（計測には使っていません）。

```bash
orb start kaidoku-exp
orb -m kaidoku-exp -w /home/$(whoami) bash -l
# マシンの中で
cd <このディレクトリ>
./gen-funcs.sh                      # funcs/ を作り直す（リポジトリに入れたものと同じになる）
./env.sh > results/run1/env.txt
./b-check.sh run1                   # 案B
./run-all.sh run1                   # すべての条件（案A deep の条件が長く、数時間かかる見込み）
./run.sh run1 c-deep-10             # 1つの条件だけ
CONDS="none-4 a-shallow-10" ./run-all.sh run1
./micro.sh run1                     # 1回の命中あたりの負荷（results/run1/micro/micro.tsv）
go run ./cmd/analyze micro results/run1/micro/micro.tsv
```

条件の名前は `none-<番号>`（追跡なし）、`a-shallow-<数>`、`a-deep-<数>`、`c-count-<数>`、`c-args-<数>`、`c-deep-<数>` です。`<数>` は観測する関数の数（10、50、200）です。中身は `run.sh` の先頭に書いています。

証明書、kubeconfig、監査ログの全体、各コンポーネントのログ、追跡の記録の全体（`events.*`）、etcd のデータは `~/tracing-overhead/runs/<実行の名前>/<条件>/` に置き、リポジトリには入れません。

`results/` の要約は、マシンがなくても作り直せます。

```bash
go run ./cmd/analyze summarize results/run1/c-deep-10
go run ./cmd/analyze table -baseline results/run1/none-1 results/run1/*/
```

## results の中身

条件ごとのディレクトリ（`results/run1/<条件>/`）に、次を置きます。

| ファイル | 中身 |
| --- | --- |
| `audit.tsv` | 監査ログから抜き出した、Deployment と binding の作成のイベント（verb、resource、subresource、namespace、name、code、requestReceivedTimestamp、stageTimestamp）。ユーザー名、IP アドレス、トークンは含めない |
| `sent.txt` | 送った順の Deployment の名前（`warmup` は慣らし、`measure` は計測）と、打ち切った送信（`timeout`） |
| `marks.txt` | 待ちと計測の始めと終わりの時刻（idle_start、idle_end、measure_start、measure_end） |
| `proc.txt` | marks.txt の時刻ごとの、各プロセスの `/proc/<pid>/stat` の utime と stime、`VmRSS`、`VmHWM` |
| `snapshots.tsv` | marks.txt の時刻ごとの、追跡の側が数えた命中回数（案C では BPF のプログラムの実行回数と時間、ring buffer で失った件数も） |
| `meta.txt` | 条件、取り付けにかかった時間、リースを失ったか、追跡の記録の大きさなど |
| `tracer-log.txt` | 追跡の側のログのうち、取り付けと終わりの行 |
| `validate.jsonl.gz` | `syncDeployment` で読んだ値（goroutine の ID、`key` の引数、スタックの関数の名前）。案A と案C で値が読めているかを比べるのに使う |
| `summary.txt` | `analyze summarize` の出力 |

`results/run1/env.txt` は `env.sh` の出力、`results/run1/b-ebpf/` は `b-check.sh` の出力です。

## 気をつけること

- マシンの `kernel.yama.ptrace_scope` が 1 なので、`dlv attach` は sudo で動かします。Delve の headless サーバーは同じ UNIX ユーザーからの接続だけを受けるので、`dlvtrace` も sudo で動かします。待ち受けは `127.0.0.1:2345`〜`2347` だけです。`ebpftrace` も BPF のプログラムを読み込むため sudo で動かします。
- 案A の `dlvtrace` は、ret の命令にだけ TraceReturn を置き、`runtime.deferreturn` の呼び出しには置きません。Delve の `FunctionReturnLocations` は両方を返すので、`dlv trace` で defer のある関数を追跡すると1回の呼び出しで戻りに2回止まります（Issue #3 と #4 の記録）。この実験では案A と案C の命中回数をそろえるため、ret の命令だけにしました。
- Delve v1.27.2 では、TraceReturn のブレークポイントにいるスレッドがあるときに halt を送ると、Delve の中で nil の参照が起き、halt の応答がエラーになります（`service/debugger/debugger.go#L1279`）。`dlvtrace` は、追跡のループが抜けるまで halt を繰り返して止めます。
- 案C の記録のスタックは、命中した位置、リンクレジスタ（R30）、カーネルがフレームポインタをたどった残り、の順に並べます。追跡を置く位置（プロローグの後、ret の命令）では、その関数のフレームの記録がまだ積まれていないか、もう外されているためです（`internal/ebpfrec` の `Record.Stack` のコメント）。
- 送信ごとの Pod は3つで、1つの条件で慣らしと計測を合わせて99個です。selfsim の Node は Pod を110個まで受けるので、条件ごとにクラスタを起動し直せば上限に達しません。送信は1つずつ順に送り、同時には送りません。Deployment と Pod は消さないので、ReplicaSet が Pod を作り直すことはありません。
