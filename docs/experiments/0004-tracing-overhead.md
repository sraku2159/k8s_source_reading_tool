# 0004 追跡の負荷

- 関係する Issue: #5
- 状態: 下調べ済み。実機での試行は 2026-12-06 に途中で止めた（結果はブランチ `issue-5-tracing-overhead` のコミット bc96ac7）。方式は 0007 で eBPF に決め、実装した Tracer での測定は [0015](0015-tracing-overhead-ebpf.md) に書いた（0015 に途中の結果との比べもある）
- 試した環境: 未実施。実機で試すときは、[計測の前に記録すること](#計測の前に記録すること)の項目をここに書く。
- 下調べに使った資料: Delve v1.27.2（2026-09-08 のリリース）のソース、Kubernetes v1.36.0 のソース、Go internal ABI、各案の出典としてこの文書に載せたリンク

要件の「[実装の前に確かめること](../requirements.md#実装の前に確かめること)」の「追跡の負荷」を確かめる。追跡を有効にしたときに、送信から最後のステップ（kube-scheduler による binding の POST）までの時間がどれだけ延びるかを測り、追跡の方式を選ぶ。結果は受入条件の「追跡を有効にした状態と無効にした状態で、同じデータを送信する」の閾値を決める材料にもなる（[データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)）。

試す案は次の3つ。

- 案A: Delve の tracepoint（ptrace）
- 案B: Delve の eBPF のバックエンド（`dlv trace --ebpf`）
- 案C: 自作の eBPF（uprobe）

## 比べる基準

README の3つの基準（要件を満たすか、計測した値、実装と保守の手間）を、この確かめることに合わせて次のように見る。

- 要件を満たすか
  - 取れる情報: goroutine の ID、スタックトレース、関数の引数、ローカル変数、ポインタのポインタの先の値、interface の値の具象型（[データの追跡とソースコードリーディング](../requirements.md#データの追跡とソースコードリーディング)）
  - OrbStack の Linux マシン（arm64 の可能性が高い）で動くか
  - kube-apiserver、kube-controller-manager、kube-scheduler の3つのプロセスに同時にアタッチできるか
- 計測した値: [共通の測り方](#共通の測り方)で測る、送信から binding の POST までの時間（中央値と95パーセンタイル）と、各プロセスの CPU とメモリ
- 実装と保守の手間: 自前で書くコードの量、Kubernetes や Go のバージョンが上がったときに直す箇所

## 下調べで分かった前提

### DBG=1 でビルドしたバイナリ

- `DBG=1` でビルドすると、すべてのパッケージに `-gcflags "all=-N -l"` が付き、最適化とインライン化が無効になる（[hack/lib/golang.sh#L941-L943](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L941)）。`DBG` を付けないときに付く `-s -w`（シンボルと DWARF の削除）と `-trimpath` は付かない（[hack/lib/golang.sh#L944-L947](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L944)）。Makefile の説明にも、Delve などのデバッガを使うときに指定すると書かれている（[build/root/Makefile#L79](https://github.com/kubernetes/kubernetes/blob/v1.36.0/build/root/Makefile?plain=1#L79)）。
- このため、どの案でもすべての関数にアタッチられ、DWARF から引数とローカル変数の位置と型を読める。
- 最適化を外したバイナリは、追跡しなくても最適化したバイナリより遅い。この実験の「追跡なし」は、`DBG=1` でビルドしたバイナリを追跡せずに動かした状態にする。
- Kubernetes v1.36.0 は Go 1.26 でビルドする（[go.mod#L9](https://github.com/kubernetes/kubernetes/blob/v1.36.0/go.mod?plain=1#L9)）。Delve v1.27.2 が対応する Go は 1.25 から 1.27 まで（[pkg/goversion/compat.go#L15-L17](https://github.com/go-delve/delve/blob/v1.27.2/pkg/goversion/compat.go#L15)）。

### Go の引数の渡し方（ABIInternal）

[Go internal ABI](https://go.dev/src/cmd/compile/abi-internal.md) によると、引数と戻り値は次のレジスタで渡す。eBPF で引数を読むとき（案B、案C）に使う。

| 項目 | amd64 | arm64 |
| --- | --- | --- |
| 整数の引数と戻り値 | RAX, RBX, RCX, RDI, RSI, R8, R9, R10, R11 | R0 から R15 |
| 浮動小数点の引数と戻り値 | X0 から X14 | F0 から F15 |
| 現在の goroutine（g） | R14 | R28 |
| クロージャのコンテキスト | RDX | R26 |
| そのほか | X15 をゼロ値に使う | リンクレジスタ R30、フレームポインタ R29 |

- 1つの引数は、すべてレジスタか、すべてスタックで渡す。長さが2以上の配列を含む値と、残りのレジスタに収まらない値はスタックで渡す。
- string と interface は2つ、slice は3つ（ポインタ、長さ、容量）のレジスタに分かれる。構造体はフィールドごとに割り当てる。
- メソッドのレシーバは最初の引数として割り当てる。戻り値は、引数とは別に先頭のレジスタから割り当て直す。
- arm64 では g が R28 に入っているので、eBPF のプログラムは `pt_regs` から g を直接読める。amd64 の Go の関数の中では R14 に入っている。

### 追跡で処理が遅れたときのリース

kube-controller-manager と kube-scheduler の leader election のデフォルトは、リースの期間が15秒、更新の期限が10秒（[component-base/config/v1alpha1/defaults.go#L37-L44](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go?plain=1#L37)）。追跡で処理が大きく遅れると、リースを更新できずにプロセスが終了することがある。この実験では、リースを失ったかどうかも記録する。リースの対策そのものは「ブレークポイントで止めたときに、リースが切れて落ちないか」で別に確かめる。

## 共通の測り方

すべての案を同じ手順で測る。

### 計測の前に記録すること

- Mac の機種と macOS のバージョン、OrbStack のバージョン、Linux マシンのディストリビューション
- `uname -m`（`aarch64` か `x86_64` か）と `uname -r`
- `ls /sys/kernel/btf/vmlinux` の結果（BTF があるか）。`/proc/config.gz` があれば `CONFIG_UPROBES`、`CONFIG_UPROBE_EVENTS`、`CONFIG_BPF_EVENTS`、`CONFIG_DEBUG_INFO_BTF` の値
- `cat /proc/sys/kernel/yama/ptrace_scope` の値
- Linux マシンの CPU の数とメモリ
- Go、Delve（`dlv version`）、Kubernetes（参照先のコミット）のバージョン

### クラスタと送るデータ

1. `make WHAT="cmd/kube-apiserver cmd/kube-controller-manager cmd/kube-scheduler" DBG=1` でビルドし、etcd、kube-apiserver、kube-controller-manager、kube-scheduler を起動する。Node の模擬は、「Node の模擬」の実験で選んだ方法をすべての条件で同じように使う。
2. kube-apiserver に次の audit のポリシーを `--audit-policy-file` で渡し、`--audit-log-path` にファイルを指定する（フラグは [apiserver/pkg/server/options/audit.go#L262](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/server/options/audit.go?plain=1#L262) と [#L440](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/server/options/audit.go?plain=1#L440)）。記録するのは Deployment の作成と binding の作成だけにし、audit 自体の負荷をどの条件でも同じにする。

   ```yaml
   apiVersion: audit.k8s.io/v1
   kind: Policy
   omitStages: ["RequestReceived"]
   rules:
   - level: Metadata
     verbs: ["create"]
     resources:
     - group: "apps"
       resources: ["deployments"]
     - group: ""
       resources: ["pods/binding"]
   - level: None
   ```

3. 送るデータは `replicas: 3` の Deployment にする。名前だけを `trace-overhead-1`、`trace-overhead-2` と変え、ほかの内容は同じにする。
4. 最初の3回は慣らしとして送り、結果から除く。続けて N 回（N = 30）送る。1回ごとに、3つの Pod の binding がそろってから次を送る。1回が10分を超えたら打ち切り、打ち切ったことを記録する。
5. 条件を変えるたびに、etcd のデータを初期化してクラスタを起動し直す。

### 送信から binding の POST までの時間

- 開始は、Deployment の作成の audit イベントの `requestReceivedTimestamp`。終了は、その Deployment の3つの Pod の binding の audit イベントのうち、最も遅い `stageTimestamp`（フィールドは [apiserver/pkg/apis/audit/v1/types.go#L133-L136](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/apis/audit/v1/types.go?plain=1#L133)）。binding は kube-scheduler の `DefaultBinder.Bind` が送り（[default_binder.go#L70](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/defaultbinder/default_binder.go?plain=1#L70)）、kube-apiserver の `BindingREST.Create` が受ける（[pod/storage/storage.go#L177](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/registry/core/pod/storage/storage.go?plain=1#L177)）。
- どちらの時刻も kube-apiserver が付けるので、kubectl の起動にかかる時間は含まない。
- Pod の名前は Deployment の名前で始まるので、名前の先頭で Deployment と binding を対応させる。

  ```sh
  jq -r 'select(.stage=="ResponseComplete")
    | [.objectRef.resource, (.objectRef.subresource // ""), .objectRef.name,
       .requestReceivedTimestamp, .stageTimestamp] | @tsv' audit.log
  ```

- N 回の時間から中央値と95パーセンタイルを出す。95パーセンタイルは小さい順に並べて `ceil(0.95 × N)` 番目の値にする（N = 30 なら29番目）。

### CPU とメモリ

- 対象は kube-apiserver、kube-controller-manager、kube-scheduler、etcd と、追跡の側のプロセス（案A と案B では各 `dlv`、案C では自作のローダー）。
- CPU は、N 回の送信の始めと終わりに `/proc/<pid>/stat` の utime と stime（14番目と15番目の値、単位は `getconf CLK_TCK` 分の1秒）を読み、差を経過時間で割って平均の CPU 使用率にする。
- メモリは `/proc/<pid>/status` の `VmRSS`（終わりの時点）と `VmHWM`（最大）を読む。
- eBPF の案では、`sudo sysctl -w kernel.bpf_stats_enabled=1` にしてから `sudo bpftool prog show` で各プログラムの `run_time_ns` と `run_cnt` を読み、カーネルの中で使った時間も記録する。
- 送信していないあいだ（クラスタの起動後、送信前の60秒）の CPU と命中回数も測る。リースの更新などで、送信しなくても観測する関数が呼ばれるため。

### 観測する関数の数

観測する関数の数を 10、50、200 と変えて、時間の伸びを測る。

- 10 は、送信したデータが通る主な関数にする。例: kube-apiserver の `(*Store).Create`（[registry/store.go#L454](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/registry/generic/registry/store.go?plain=1#L454)）、etcd3 の `(*store).Create`（[etcd3/store.go#L274](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/storage/etcd3/store.go?plain=1#L274)）、`(*BindingREST).Create`、kube-controller-manager の `syncDeployment`（[deployment_controller.go#L589](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/deployment/deployment_controller.go?plain=1#L589)）、`syncReplicaSet`（[replica_set.go#L755](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/replicaset/replica_set.go?plain=1#L755)）、workqueue の `Add` と `Get`（[workqueue/queue.go#L227](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L227)、[#L265](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/util/workqueue/queue.go?plain=1#L265)）、kube-scheduler の `ScheduleOne`（[schedule_one.go#L67](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L67)）、`(*Scheduler).bind`（[schedule_one.go#L1148](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/schedule_one.go?plain=1#L1148)）、`DefaultBinder.Bind`（[default_binder.go#L51](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/defaultbinder/default_binder.go?plain=1#L51)）。
- 50 と 200 は、10 の関数に、同じパッケージと、その関数から呼ばれる Kubernetes のリポジトリの中の関数を足して作る。関数の一覧は試すときに決め、結果と一緒にリポジトリに残す。すべての案で同じ一覧を使う。
- 負荷は関数の数よりも命中回数で決まると見込んでいる（推測）。命中回数（関数の入口と出口の合計）も一緒に記録し、1回の命中あたりの時間（追跡ありと追跡なしの時間の差を命中回数で割った値）を出す。

### 比べる条件と結果の表

| 条件 | 観測する関数の数 | 時間の中央値 | 時間の95パーセンタイル | 命中回数（1回の送信） | 各プロセスの CPU | 各プロセスのメモリ（VmHWM） | リースを失ったか |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 追跡なし | 0 | 未実施 | 未実施 | 0 | 未実施 | 未実施 | 未実施 |
| 案A（引数だけ、ポインタをたどらない） | 10 / 50 / 200 | 未実施 | 未実施 | 未実施 | 未実施 | 未実施 | 未実施 |
| 案A（引数とローカル変数、ポインタの先まで） | 10 / 50 / 200 | 未実施 | 未実施 | 未実施 | 未実施 | 未実施 | 未実施 |
| 案B | 10 / 50 / 200 | 未実施 | 未実施 | 未実施 | 未実施 | 未実施 | 未実施 |
| 案C | 10 / 50 / 200 | 未実施 | 未実施 | 未実施 | 未実施 | 未実施 | 未実施 |

## 公開されている参考値

この実験で測った値ではない。測る環境、プログラム、バージョンが違うので、桁の目安として使う。

- Red Hat の記事 [How debugging Go programs with Delve and eBPF is faster](https://developers.redhat.com/articles/2023/02/13/how-debugging-go-programs-delve-and-ebpf-faster)（2023年2月）: ある例のプログラムを、追跡なし、eBPF での追跡、ptrace での追跡で動かした時間として、23.7µs、683.1µs、2.3s を載せている。測ったプログラム、呼び出しの回数、コマンド、Delve と Go のバージョン、マシンとアーキテクチャは書かれていない。この数値からの比（この文書で計算）は、eBPF が追跡なしの約29倍、ptrace が約97,000倍、ptrace は eBPF の約3,400倍。
- Linux の BPF の selftests に uprobe のベンチマークを足したコミット（[d41bc48bfab2](https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/commit/?id=d41bc48bfab2076f7db88d079a3a3203dd9c4a54)、2021年）: x86 の開発マシンで、nop 以外の命令に置いた uprobe の負荷は1回あたり約1.4µs、uretprobe は約2µs と書かれている。
- arm64 の uprobe の高速化のパッチの議論（[LKML 2024年8月](https://lkml.indiana.edu/2408.1/04690.html)）: Kunpeng916（2.4GHz）で、1つの CPU の1秒あたりの命中回数は、nop の命令に置いた uprobe で 0.371M（パッチ前）と 0.916M（パッチ後）、ret の命令で 1.637M と 1.855M。逆数（この文書で計算）は1回あたり約2.7µs、1.1µs、0.6µs、0.54µs。arm64 のカーネルは命令によって、エミュレートで済ませるか、元の命令をユーザー空間で1命令だけ実行し直すかが変わり、後者は遅い。Apple Silicon と OrbStack のカーネルでの値は分からないので、案C で測る。

## 案A: Delve の tracepoint（ptrace）

### 案A の仕組み

- tracepoint は、`Tracepoint` を true にしたブレークポイント。命中したときに読む情報を `Breakpoint` のフィールドで指定する。`Goroutine`（goroutine の情報）、`Stacktrace`（読むフレームの数）、`Variables`（評価する式）、`LoadArgs`（引数）、`LoadLocals`（ローカル変数）がある（[service/api/types.go#L111-L125](https://github.com/go-delve/delve/blob/v1.27.2/service/api/types.go#L111)）。
- 値を読むときに入れ子やポインタをたどる回数は `LoadConfig` で指定する。`FollowPointers`（ポインタの先を読む）、`MaxVariableRecurse`（入れ子をたどる階層の数）、`MaxStringLen`、`MaxArrayValues`、`MaxStructFields` がある（[service/api/types.go#L402-L413](https://github.com/go-delve/delve/blob/v1.27.2/service/api/types.go#L402)）。`dlv trace` の `-v 4` は `FollowPointers: true`、`MaxVariableRecurse: 3`、すべてのフィールドを読む設定になる（[cmd/dlv/cmds/commands.go#L1325-L1332](https://github.com/go-delve/delve/blob/v1.27.2/cmd/dlv/cmds/commands.go#L1325)）。
- 命中すると、Delve はプロセスのすべてのスレッドを止める（[pkg/proc/native/proc_linux.go#L766](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/native/proc_linux.go#L766)）。止まった状態で `collectBreakpointInformation` が情報を集める（[service/debugger/debugger.go#L1291](https://github.com/go-delve/delve/blob/v1.27.2/service/debugger/debugger.go#L1291)）。
  - スタックトレースは `ThreadStacktrace` で取り、`convertStacktrace` に `LoadConfig` を渡さない（[debugger.go#L1318-L1322](https://github.com/go-delve/delve/blob/v1.27.2/service/debugger/debugger.go#L1318)）。`convertStacktrace` は `LoadConfig` があるときだけ各フレームの引数とローカル変数を読む（[debugger.go#L2005-L2030](https://github.com/go-delve/delve/blob/v1.27.2/service/debugger/debugger.go#L2005)）。このため tracepoint で取れるのは各フレームの関数名と位置で、引数とローカル変数は止まったフレームの分だけ。
  - 引数とローカル変数は、止まったフレームのスコープで `LoadArgs` と `LoadLocals` の `LoadConfig` に従って読む（[debugger.go#L1355-L1364](https://github.com/go-delve/delve/blob/v1.27.2/service/debugger/debugger.go#L1355)）。
- 情報を集めると `Continue` が戻り、クライアントに状態を返す。クライアントは、止まった理由が tracepoint なら `Continue` を送り直す（[service/rpc2/client.go#L138-L149](https://github.com/go-delve/delve/blob/v1.27.2/service/rpc2/client.go#L138)）。命中ごとに、全スレッドの停止、ptrace でのメモリとレジスタの読み込み、JSON-RPC の往復、全スレッドの再開が起きる。Red Hat の記事も、命中ごとに ptrace の呼び出しが多数起き、その間プログラムが止まることを遅さの理由に挙げている。
- `dlv trace` は、関数の入口に tracepoint を、各 return の位置に `TraceReturn` のブレークポイントを置く（[commands.go#L795-L828](https://github.com/go-delve/delve/blob/v1.27.2/cmd/dlv/cmds/commands.go#L795)）。1回の呼び出しで2回止まる。
- `--follow-calls` は、指定した関数から呼ばれる関数を、指定した範囲まで tracepoint の対象に足す（[commands.go#L372](https://github.com/go-delve/delve/blob/v1.27.2/cmd/dlv/cmds/commands.go#L372)）。呼び先が実行するまで分からない呼び出し（interface のメソッドの呼び出しや関数の値の呼び出し）には、その呼び出しの命令に内部のブレークポイントを置き、命中したときに呼び先を調べて tracepoint を足す（[debugger.go#L1473-L1544](https://github.com/go-delve/delve/blob/v1.27.2/service/debugger/debugger.go#L1473)）。Kubernetes は interface の呼び出しが多いので、`--follow-calls` を使うと止まる回数がさらに増える見込み（推測）。

### 案A の見込み

- 取れる情報: goroutine、スタックトレース（関数名と位置）、止まったフレームの引数とローカル変数、ポインタの先（`FollowPointers`）、interface の具象型が取れる。要件の「詳しく記録する関数」の「スタックのすべてのフレームの引数とローカル変数」は tracepoint では取れず、一度止めて `Stacktrace` の API に `LoadConfig` を渡して読む必要がある。これは要件の[参考資料](../requirements.md#参考資料)に書いたことと一致する。
- arm64: Delve は linux/arm64 に対応している（[Documentation/faq.md#L17](https://github.com/go-delve/delve/blob/v1.27.2/Documentation/faq.md#L17)）。OrbStack の arm64 の Linux マシンで動く見込み。
- 複数プロセス: `Attach` は1つの pid を受け取る（[debugger.go#L374](https://github.com/go-delve/delve/blob/v1.27.2/service/debugger/debugger.go#L374)）。3つのプロセスには、プロセスごとに `dlv` を1つずつ動かしてアタッチする。`--headless` と `--accept-multiclient` で JSON-RPC のサーバーとして動かせる（[Documentation/usage/dlv_attach.md](https://github.com/go-delve/delve/blob/v1.27.2/Documentation/usage/dlv_attach.md)）。止まるのは命中したプロセスだけで、ほかのプロセスは動き続ける。
- 負荷: 命中ごとに全スレッドを止めるので、1回の命中の時間は、kube-apiserver のようにスレッドの多いプロセスほど、また読む値が多いほど長くなる見込み（推測）。観測する関数を送信したデータが通る主な関数に絞れば使える可能性があり、200 の関数やよく呼ばれる関数（workqueue など）を含めると、リースの更新が間に合わなくなる可能性がある（推測）。
- 手間: Delve の API をそのまま使うので、自前のコードは JSON-RPC のクライアントと、結果をトレースに変える部分だけ。ブレークポイントの要件（[データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)の syncDeployment の行）にも Delve を使うので、同じ仕組みで済む。

### 案A の手順

1. ptrace でアタッチできるようにする（`echo 0 | sudo tee /proc/sys/kernel/yama/ptrace_scope`、または `dlv` を root で動かす）。
2. まず `dlv trace` で手早く測る。プロセスごとに次を動かす。観測する関数は、名前を `|` でつないだ正規表現で指定する。`dlv trace --pid` は終わるときにプロセスを止めずに切り離す（[commands.go#L729](https://github.com/go-delve/delve/blob/v1.27.2/cmd/dlv/cmds/commands.go#L729)、[#L762](https://github.com/go-delve/delve/blob/v1.27.2/cmd/dlv/cmds/commands.go#L762)）。

   ```sh
   # 引数だけ、ポインタをたどらない
   dlv trace --pid "$(pgrep -x kube-controller-manager)" --timestamp -v 0 '^(関数1|関数2|...)$' 2> kcm-trace.log
   # 引数とポインタの先まで、スタックを20フレーム
   dlv trace --pid "$(pgrep -x kube-controller-manager)" --timestamp -v 4 --stack 20 '^(関数1|関数2|...)$' 2> kcm-trace.log
   ```

3. 実装に近い形でも測る。プロセスごとに headless でアタッチし、JSON-RPC で tracepoint を作る。

   ```sh
   dlv attach "$(pgrep -x kube-apiserver)" --headless --listen=127.0.0.1:40001 --accept-multiclient --api-version=2 --continue
   ```

   クライアントからは、`RPCServer.Command`（`{"name":"halt"}`）で止め、`RPCServer.CreateBreakpoint` に `Tracepoint: true`、`Goroutine: true`、`Stacktrace`、`LoadArgs`、`LoadLocals` を指定した `Breakpoint` を送り、`RPCServer.Command`（`{"name":"continue"}`）で再開する。tracepoint で止まるたびに状態を記録して `continue` を送る。関数の一覧は `RPCServer.ListFunctions`、return の位置は `RPCServer.FunctionReturnLocations` で取る。
4. [共通の測り方](#共通の測り方)の手順で N 回送り、観測する関数の数と `LoadConfig` の2つの設定を変えて繰り返す。
5. アタッチにかかった時間（`dlv attach` から tracepoint を作り終えるまで）と、`dlv` のプロセスのメモリも記録する。kube-apiserver のように大きいバイナリでは、DWARF の読み込みに時間とメモリがかかる見込み（推測）。

### 案A の計測

- 共通の値に加えて、`dlv` のプロセスごとの CPU とメモリ、アタッチにかかった時間、`LoadConfig` の設定ごとの差を測る。
- 試した内容: 未実施
- 結果: 未実施
- 計測した値: 未実施

## 案B: Delve の eBPF のバックエンド

### 案B の仕組み

- `dlv trace --ebpf` で使う（[commands.go#L366](https://github.com/go-delve/delve/blob/v1.27.2/cmd/dlv/cmds/commands.go#L366)）。説明には「experimental」と書かれている。
- 関数ごとに、プロローグの後の位置と、各 return の命令と deferreturn の呼び出しの位置に uprobe を置く（[pkg/proc/native/proc_linux.go#L945-L1033](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/native/proc_linux.go#L945)）。uretprobe は Go と相性が悪いので使わない（[proc_linux.go#L985](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/native/proc_linux.go#L985)）。関数の入口に置くと、Go のスタックの検査のプロローグで再び命中するので、プロローグの後に置く（[pkg/proc/breakpoints.go#L629](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/breakpoints.go#L629)）。
- uprobe に付けた BPF のプログラムが、DWARF から求めた位置（レジスタかスタック）から引数を読み、ring buffer に書く（[pkg/proc/internal/ebpf/bpf/trace.bpf.c](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/internal/ebpf/bpf/trace.bpf.c)）。命中してもプロセスは止まらず、カーネルの中で処理が終わる。`dlv` はユーザー空間で ring buffer を読み、値に変換する。アタッチのときは ptrace で attach する（Red Hat の記事）。

### 案B の見込み

- arm64: 使えない。eBPF のバックエンドのビルドの条件は `linux && amd64 && cgo`（[pkg/proc/native/proc_ebpf_linux.go#L1](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/native/proc_ebpf_linux.go#L1)、[pkg/proc/internal/ebpf/helpers.go#L1](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/internal/ebpf/helpers.go#L1)）で、ほかの環境では `SupportsBPF` が false を返し、`eBPF is not supported` のエラーになる（[pkg/proc/breakpoints.go#L570-L576](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/breakpoints.go#L570)）。BPF のプログラムも x86 のレジスタ（`ctx->ax` など）を読み（[trace.bpf.c#L199](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/internal/ebpf/bpf/trace.bpf.c#L199)）、goroutine の ID を x86 の `thread.fsbase` から読む（[trace.bpf.c#L160](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/internal/ebpf/bpf/trace.bpf.c#L160)）作りになっている。
- OrbStack の amd64 のマシンでも使えない見込み（推測）。OrbStack の Apple Silicon での x86 のマシンは、Rosetta で x86 のバイナリを動かす（[OrbStack のドキュメント](https://docs.orbstack.dev/machines)）。Apple の Virtualization framework は、ARM の Linux の中で Intel のアプリを動かす仕組みで、カーネルは arm64 のまま（[Apple のドキュメント](https://developer.apple.com/documentation/virtualization/running-intel-binaries-in-linux-vms)）。x86 の機械語の位置に arm64 のカーネルが uprobe を置く形になり、Delve の BPF のプログラムの前提が成り立たない。Rosetta の上で x86 のバイナリに ptrace すると `PTRACE_GETREGS` が失敗するという報告もある（[Docker のフォーラム](https://forums.docker.com/t/sys-ptrace-capability-for-linux-amd64/138482)）。
- 取れる情報（amd64 で動かした場合）:
  - 引数は1つの関数につき入力6個と戻り値6個まで（[proc_linux.go#L955-L960](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/native/proc_linux.go#L955)、[function_vals.bpf.h#L5](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/internal/ebpf/bpf/include/function_vals.bpf.h#L5)）。
  - 1つの値は48バイト（`MAX_VAL_SIZE`、[function_vals.bpf.h#L6](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/internal/ebpf/bpf/include/function_vals.bpf.h#L6)）まで読み、48バイトを超える引数は読まない（[trace.bpf.c#L124-L127](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/internal/ebpf/bpf/trace.bpf.c#L124)）。ポインタ、slice、string は、ポインタの先の先頭48バイトだけを読む（[trace.bpf.c#L29](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/internal/ebpf/bpf/trace.bpf.c#L29)）。`*apps.Deployment` のような大きい構造体の中身や、2回以上たどった先のポインタは読めない。
  - DWARF の型が分からないときは、map、chan、interface、func の値を「not yet supported」として読まない（[helpers.go#L564-L577](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/internal/ebpf/helpers.go#L564)）。
  - スタックトレースは取れない。`--stack` は `--ebpf` のときに無視される（[commands.go#L368](https://github.com/go-delve/delve/blob/v1.27.2/cmd/dlv/cmds/commands.go#L368)）。ローカル変数も取れない。
  - 取れるのは goroutine の ID、関数、引数と戻り値。
- 観測する関数の数: 引数の情報を入れる map の大きさが42（[include/trace.bpf.h#L16-L21](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/internal/ebpf/bpf/include/trace.bpf.h#L16)）で、1つの関数につき入口の1つと return の位置の数だけ使う（[proc_linux.go#L977-L1014](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/native/proc_linux.go#L977)）。1つのプロセスで観測できるのは十数個の関数までの見込み（推測）で、50 と 200 の条件はアタッチの途中でエラーになる見込み。
- 複数プロセス: 案A と同じく、プロセスごとに `dlv` を動かす。eBPF の状態はプロセスごとに持つ（[proc_linux.go#L947-L953](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/native/proc_linux.go#L947)）。
- 手間: `dlv trace --ebpf` と JSON-RPC の `CreateEBPFTracepoint` と `GetBufferedTracepoints` で使える（[service/rpc2/server.go#L154-L163](https://github.com/go-delve/delve/blob/v1.27.2/service/rpc2/server.go#L154)、[#L320-L329](https://github.com/go-delve/delve/blob/v1.27.2/service/rpc2/server.go#L320)）。上の制限は Delve の中にあるので、広げるには Delve を直す必要がある。

### 案B の手順

1. `uname -m` を確かめる。`aarch64` なら、次のコマンドで `eBPF is not supported`（または `unable to set tracepoint`）になることを確かめて記録し、計測は行わない。

   ```sh
   sudo dlv trace --pid "$(pgrep -x kube-scheduler)" --ebpf '^k8s.io/kubernetes/pkg/scheduler.\(\*Scheduler\).ScheduleOne$'
   ```

2. `x86_64` の Linux（Intel の Mac の OrbStack など）が使えるときは、`dlv` を cgo を有効にしてビルドしたものか確かめ（`go version -m "$(which dlv)"` の `CGO_ENABLED`）、root で次を動かして [共通の測り方](#共通の測り方)の手順で測る。

   ```sh
   sudo dlv trace --pid "$(pgrep -x kube-controller-manager)" --ebpf --timestamp '^(関数1|関数2|...)$' 2> kcm-ebpf.log
   ```

3. 観測する関数の数を増やしたときに、何個目でエラーになるかを記録する。

### 案B の計測

- 共通の値に加えて、アタッチできた関数の数と、エラーになった関数とその内容を記録する。
- 試した内容: 未実施
- 結果: 未実施
- 計測した値: 未実施

## 案C: 自作の eBPF（uprobe）

### 案C の仕組み

- 案B と同じく、関数のプロローグの後と各 return の命令に uprobe を置き、BPF のプログラムで値を読んで ring buffer に書く。案B の制限（amd64 だけ、map の大きさ42、値48バイト、スタックなし）を、自分で決められる。
- Go からは cilium/ebpf の `link.OpenExecutable` と `(*Executable).Uprobe` でアタッチする。`UprobeOptions` の `Address` と `Offset` で関数の中の任意の位置に置け、`PID` で1つのプロセスに絞れる（[cilium/ebpf の link パッケージ](https://pkg.go.dev/github.com/cilium/ebpf/link)）。
- uprobe を置く位置、引数の位置（レジスタかスタックのどこか）、型の大きさは DWARF から求める。Delve の `pkg/proc` の `BinaryInfo.LoadBinaryInfo`、`LookupFunc`、`Location`、`FirstPCAfterPrologue` は公開されているので、ライブラリとして使える見込み（[pkg/proc/bininfo.go#L389](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/bininfo.go#L389)、[#L898](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/bininfo.go#L898)、[#L1418](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/bininfo.go#L1418)、[#L2790](https://github.com/go-delve/delve/blob/v1.27.2/pkg/proc/bininfo.go#L2790)）。Delve の eBPF の部分（`pkg/proc/internal/ebpf`）は internal なので使えない。
- arm64 では、goroutine の ID を、R28 の g から DWARF で求めた `runtime.g.goid` のオフセットを足して読む。引数は R0 から R15 か、スタックから読む（[Go の引数の渡し方（ABIInternal）](#go-の引数の渡し方abiinternal)）。

### 案C の見込み

- 取れる情報:
  - goroutine の ID、関数、引数、戻り値は取れる見込み。
  - ポインタの先は、決めた回数と大きさまで `bpf_probe_read_user` で読み、ユーザー空間で DWARF の型に従って解釈する。大きい構造体は BPF のスタック（512バイト）に収まらないので、per-CPU の配列の map を作業用に使う。回数と大きさは BPF の verifier の制限の中で決める（推測）。
  - interface の値は、型の情報へのポインタとデータへのポインタの2語なので、型の情報のアドレスをユーザー空間でバイナリの型の名前に対応させれば、具象型を表示できる見込み（推測）。
  - スタックトレースは、Go の arm64 のフレームポインタ（R29）のつながりを BPF のプログラムの中でたどって PC の列を取り、ユーザー空間で関数名と行に変える方法を試す。Go は arm64 でもフレームポインタを使う（[golang/go#10110](https://github.com/golang/go/issues/10110)）が、フレームポインタをスタックポインタより下に保存する（[golang/go#69032](https://github.com/golang/go/issues/69032)）ので、カーネルの `bpf_get_stack` でたどれるかは実機で確かめる（推測）。
  - ローカル変数は、行ごとの位置に uprobe を置けば、その位置で生きている変数を DWARF の位置から読める見込み。スタックのすべてのフレームの引数とローカル変数（詳しく記録する関数）は、各フレームの位置を求めて読む必要があり、BPF の中で行うのは難しい見込み（推測）。この部分は Delve で一度止めて読む方式に残す。
  - generics の関数（workqueue の `Typed[T]` など）は、シンボルの名前が型の形ごとに分かれ、隠れた辞書の引数が先頭に入る。DWARF の引数の一覧と一致するかを確かめる（推測）。
- arm64: カーネルの uprobe と BPF は arm64 に対応しているので、OrbStack のカーネルで uprobe、BPF の ring buffer、BTF が使えれば動く見込み。OrbStack の公式ドキュメントにはカーネルの eBPF の設定が見当たらなかったので、[計測の前に記録すること](#計測の前に記録すること)の項目で確かめる。
- 複数プロセス: 1つのローダーから、3つのバイナリに uprobe を置ける。uprobe はバイナリのファイルに対して置くので、`PID` で絞るか、同じバイナリを動かすプロセスを1つにする。
- 負荷: 命中してもプロセスは止まらず、カーネルの中の処理で済む。[公開されている参考値](#公開されている参考値)の uprobe の値から、1回の命中は数µsの見込み（推測）。読む値が多いほど増える。
- 手間: 一番大きい。BPF のプログラム、DWARF からの位置と型の計算、値の解釈、スタックのたどり方を自前で持つ。Go のバージョンが上がると、`runtime.g` の形やスタックの作りの変化に合わせて直すことがある。カーネルのバージョンによる BPF の機能の差も気にする必要がある。
- ほかの案との組み合わせ: 軽い追跡に案C、詳しい記録とブレークポイントに Delve を使う場合、同じプロセスに uprobe と ptrace を同時にアタッチする。uprobe は命令をブレークポイントの命令に書き換えるので、Delve がその位置を読んだり逆アセンブルしたりするときに影響があるかを確かめる（推測）。

### 案C の手順

1. カーネルが対応しているかを確かめる。

   ```sh
   uname -m; uname -r
   ls /sys/kernel/btf/vmlinux
   zgrep -E 'CONFIG_(UPROBES|UPROBE_EVENTS|BPF_EVENTS|DEBUG_INFO_BTF)=' /proc/config.gz
   sudo bpftool feature probe | grep -iE 'ringbuf|kprobe|uprobe'
   ```

2. まず、値を読まずに数えるだけの uprobe で、1回の命中の負荷の下限を測る。bpftrace が入れられるなら、Go のシンボルの名前を引用符で囲んで指定する（構文は bpftrace のバージョンで確かめる）。

   ```sh
   sudo bpftrace -e 'uprobe:/path/to/kube-controller-manager:"k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment" { @hits = count(); }'
   ```

3. 最小の試作を Go と cilium/ebpf で作る。試作は次のことだけを行う。
   - Delve の `pkg/proc` で各関数のプロローグの後の PC、return の命令の PC、引数の位置と大きさを求める。
   - BPF のプログラムで、goroutine の ID（R28 から）、関数のアドレス、引数（決めたバイト数まで）、ポインタの先を1回たどった分（決めたバイト数まで）、フレームポインタをたどった PC の列（決めた範囲まで）を ring buffer に書く。
   - ユーザー空間で ring buffer を読み、件数と失われた件数を数え、ファイルに書く。
4. [共通の測り方](#共通の測り方)の手順で、観測する関数の数を 10、50、200 と変えて測る。読むバイト数とスタックのフレームの数も2段階（例: 引数だけ、引数とポインタを1回たどった先とスタック20フレーム）で変える。
5. 結果を、案A の `-v 4` の出力と同じ関数・同じ送信で比べ、引数の値が一致するかを確かめる。

### 案C の計測

- 共通の値に加えて、`bpftool prog show` の `run_time_ns` と `run_cnt`、ローダーのプロセスの CPU とメモリ、ring buffer で失われた件数を記録する。
- 試した内容: 未実施
- 結果: 未実施
- 計測した値: 未実施

## 選んだ案と理由

まだ実機で試していないので、ここには下調べの時点での見立てを書く。実機で測ったあとに書き直す。

- 案A を最初に試し、フェーズ1の追跡の方式の第一候補にする。arm64 で動き、要件の取れる情報（スタック、引数、ローカル変数、ポインタの先、interface の具象型）をすべて満たせる唯一の案で、ブレークポイントと詳しい記録にも同じ仕組みを使える。負荷は命中ごとの停止で決まるので、観測する関数を送信したデータが通る主な関数に絞り、`LoadConfig` を浅くした設定で、閾値を決められる値になるかを測る。
- 案B は、arm64 の OrbStack では使えない（ビルドの条件が linux/amd64 で、BPF のプログラムも x86 を前提にしている）。amd64 で動かせても、観測できる関数の数（map の大きさ42）、値の大きさ（48バイト）、スタックが取れないことが要件に足りない。arm64 ではエラーになることだけを確かめて記録する。
- 案C は、案A の負荷が閾値に収まらないときの置き換えの候補にする。要件の[フェーズ2](../requirements.md#フェーズ2)にある「追跡の速度が足りない場合は、追跡の方式を eBPF に切り替えます」の先行の確かめとして、カーネルの対応と、数えるだけの uprobe の負荷を先に測っておく。全フレームの引数とローカル変数、ブレークポイントは Delve に残し、案C は軽い追跡（goroutine、引数、ポインタを1回たどった先、スタックの PC の列）を受け持つ組み合わせを想定する。
- 案A と案C の組み合わせでは、同じプロセスに uprobe と ptrace を同時にアタッチしたときの影響を、実機で確かめる。
