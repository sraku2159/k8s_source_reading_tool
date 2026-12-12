# 0011 コンテナの中の eBPF、Delve、コアダンプ（権限、箱をまたいだスナップショット、ソースのパス）

- 関係する Issue: #125（#122 と同じ環境で行える。#118、#121 に関係する）
- 状態: Linux のコンテナで試した（2026-12-12）。Mac（OrbStack、Apple Silicon）は試していない（[Mac で確かめる手順](#mac-で確かめる手順)）。判断の記録と要件の変更は[提案](#提案)に書いた（この記録では決めていない）
- 試した環境: クラウドの作業環境の Linux の VM（Firecracker、カーネル 6.18.44、Ubuntu 24.04、x86_64、4 CPU、メモリ 15GB）。Docker 29.10.1（runc、cgroup v1、既定の seccomp のプロファイル。AppArmor と Yama はこのカーネルにない）。箱のイメージは ubuntu:24.04 に gdb 15.1 と python3 を入れたもの。Kubernetes v1.36.0（コミット `ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）を Go 1.26.2、etcd v3.6.8（`4e814e2`）を Go 1.24.13 で、どちらも `-N -l` でビルドした。cilium/ebpf v0.22.0、Delve v1.27.2 と v1.26.3。手順とデータは [experiments/container-tracing](../../experiments/container-tracing/)。

判断の記録 [0006](../decisions/0006-runtime-topology.md) で、フェーズ1をコンポーネントごとのコンテナにし、どの箱にもエージェントを1つ置くことにした。追跡の主な方式は eBPF（[0007](../decisions/0007-ebpf-main-tracing.md)）で、[0010](0010-ebpf-uprobe.md) は1台の VM のプロセスで試した。ここでは、0006 の形で、エージェントが自分の箱の中のコンポーネントに eBPF、Delve、コアダンプを使えるかと、要る権限、箱をまたいだスナップショット、ソースのパスを確かめた。

## 比べる基準

- 権限: 箱に足す権限が最も少ない組み合わせで、eBPF の uprobe、Delve のブレークポイント、コアダンプが動くか。0006 の「箱ごとの権限」の型に入れる値。
- スナップショット: 各箱のエージェントに同時に止める指示を送ったときの、止まる時刻のずれと止まっていた時間。リースが替わらないか。0010 の1台の VM（0.69〜0.74 秒）と比べる。
- ソースのパス: ビルドの箱でビルドしたバイナリのデバッグ情報のパスを、ほかの箱でそのまま開けるか。

## 作ったもの

- [boxagent](../../experiments/container-tracing/cmd/boxagent/): エージェントの最小の代役。箱の PID 1 として動き、コンポーネントを子として起動し、HTTP で、道具（probecheck、dlv、gcore）を自分の子として動かす、止める（SIGSTOP）、ダンプを取る、動かす（SIGCONT）を受ける。本物のエージェントの API ではない。
- [probecheck](../../experiments/container-tracing/cmd/probecheck/): 箱の中で uprobe を付けられるかを、段階ごと（map を作る、BPF のプログラムを読み込む、付ける、当たる）に確かめる。BPF のプログラムは cilium/ebpf の asm で組むので、clang なしで arm64 にもビルドできる。付け方は2つ: perf の uprobe の PMU（cilium/ebpf の `link.Uprobe`、0010 の uprobe-rec と同じ）と、tracefs の `uprobe_events`。
- [spin](../../experiments/container-tracing/cmd/spin/): 権限を比べるときの対象。`main.tick` を 10 ミリ秒ごとに呼ぶ。
- 箱の構成（[up.sh](../../experiments/container-tracing/up.sh)）: etcd、kube-apiserver、kube-controller-manager、kube-scheduler、Node の模擬（[selfsim](../../experiments/node-sim/selfsim/)）を別々の箱にし、どれも boxagent の子として動かす。送る側（バックエンドの代役）も箱にした。バイナリは共有の置き場を読み取り専用で渡す。ビルドは[ビルドの箱](../../experiments/container-tracing/build.sh)（公式の Go のイメージ、ソースは `/src`、モジュールのキャッシュは名前付きのボリューム）で行った。

## 結果

値は [summarize.py](../../experiments/container-tracing/summarize.py) で `results/` から作り直せる。

### 権限

spin を boxagent の子として動かし、道具も boxagent の子として動かした（0006 のエージェントの形）。Docker の既定の権限から足していった（`results/permissions`）。

| 箱に足したもの | eBPF（uprobe） | 止まった段 | Delve の取り付けとブレークポイント | gcore | `dlv core` | Delve の `dump` |
| --- | --- | --- | --- | --- | --- | --- |
| なし（Docker の既定） | 不可 | map を作る | 可 | 可 | 可 | 可 |
| `SYS_PTRACE` | 不可 | map を作る | 可 | 可 | 可 | 可 |
| seccomp を外す | 不可 | map を作る | 可 | 可 | 可 | 可 |
| `BPF`、`PERFMON` | 不可 | 付ける | 可 | 可 | 可 | 可 |
| `BPF`、`PERFMON`、`SYS_PTRACE` | 不可 | 付ける | 可 | 可 | 可 | 可 |
| `BPF`、`PERFMON`、seccomp を外す | 不可 | 付ける | 可 | 可 | 可 | 可 |
| `SYS_ADMIN` | 可 | | 可 | 可 | 可 | 可 |
| `--privileged` | 可 | | 可 | 可 | 可 | 可 |
| tracefs（ホストのものを渡す） | 不可 | map を作る | 可 | 可 | 可 | 可 |
| tracefs、`PERFMON` | 不可 | map を作る | 可 | 可 | 可 | 可 |
| tracefs、`BPF`、`PERFMON`（付け方は tracefs の `uprobe_events`） | 可 | | 可 | 可 | 可 | 可 |

**eBPF。** `CAP_BPF` と `CAP_PERFMON` で、map を作り BPF のプログラムを読み込むところまでは通ったが、perf の uprobe の PMU で付けるところで `permission denied`（EACCES）になった。ホスト（VM）で `capsh --drop=cap_sys_admin` の下で動かしても（ほかの capability は持ったまま）、同じく付けるところで EACCES だった（`results/host-capsh/pmu.json`、[hostcap.sh](../../experiments/container-tracing/hostcap.sh)）。カーネルのソースを見ると、`perf_uprobe_event_init` は v6.15 まで `perfmon_capable()`（`CAP_PERFMON` か `CAP_SYS_ADMIN`）を求めていたが、v6.16 から `capable(CAP_SYS_ADMIN)` を求める（`kernel/events/core.c`、v6.1、v6.15、v6.16、v6.18 のタグで確かめた）。変えたのはコミット「perf: Revert to requiring CAP_SYS_ADMIN for uprobes」で、v6.16-rc5 のマージ（[a1639ce](https://github.com/torvalds/linux/commit/a1639ce5e590300af45bebedfbacf8fabc1777ed)）の説明は「uprobes can destructively modify kernel code from an unprivileged process」。kprobe の PMU は v6.18 でも `perfmon_capable()` のまま。

cilium/ebpf v0.22.0 の `link.Uprobe` は PMU で付け、EACCES では tracefs に切り替えなかった。tracefs の `uprobe_events` に書いて uprobe を作り、その tracepoint の perf event に BPF を付ける道（probecheck の `-tracefs`）なら、`CAP_SYS_ADMIN` なしで付いた（箱の中で 196 回、ホストで `CAP_SYS_ADMIN` を外して 98 回。`results/host-capsh/tracefs.json`）。箱には、ホスト（VM）の tracefs を書き込めるように渡す必要がある（`-v /sys/kernel/tracing:/sys/kernel/tracing`）。tracefs を渡すと、箱からホスト全体の tracing（ほかのプロセスへの uprobe、記録の読み出し）を操作できる。

本物の kube-controller-manager の箱（`BPF`、`PERFMON`、tracefs）でも、エージェントの子から `syncDeployment` に付け、Deployment を3つ送ると19回当たった。PMU で付けると同じく EACCES だった（`results/realprobe-kcm.json`）。

**PID の名前空間。** BPF の中の `bpf_get_current_pid_tgid` は、ホストの最上位の名前空間の値（例: 29409）を返し、箱の中の PID（13）とは違った。付ける対象を PID で絞るのは、箱の中の PID で動いた（perf_event_open の pid は呼んだ側の名前空間で解かれる）。

**Delve とコアダンプ。** Docker の既定の権限で、エージェントの子の dlv が、エージェントの別の子（spin）に取り付けてブレークポイントで止め、変数を読めた。gcore、Delve の `dump`、`dlv core` も既定で動いた。Docker の既定の seccomp のプロファイルは ptrace を許していて、Delve の FAQ の `--security-opt=seccomp:unconfined` は、取り付ける（`dlv attach`）だけなら要らなかった。このカーネルには Yama がない（`/proc/sys/kernel/yama/ptrace_scope` がない）。Yama の ptrace_scope が 1 のカーネルでは、取り付ける側（dlv、gdb）がコンポーネントの祖先でないと断られるので、`SYS_PTRACE` が要るはず（推測、確かめていない）。

**エージェントが PID 1 であること。** `dlv attach` のあと、箱の中に `[dlv] <defunct>` が残った。PID 1 の boxagent が、自分が待たない孫のプロセスを刈り取っていないため（推測）。

### 箱をまたいだスナップショット

5つの箱でクラスタを動かし、送る側の箱から2秒ごとに Deployment を送り続けながら、決めた時刻に5つの boxagent へ同時に「止める」（SIGSTOP）を送り、止めたまま各箱でダンプを取らせ、最後に同時に「動かす」（SIGCONT）を送った（`results/snapshot`）。止める指示のずれは、各 boxagent が SIGSTOP を送った時刻（同じカーネルの時計）の最大と最小の差。

| 回 | ダンプの取り方 | 止める指示のずれ | 止まったのを確かめた時刻のずれ | 5つとも止まっていた時間 | 箱ごとのダンプ（秒、ディスクの上の大きさ） | ダンプのあとの状態 |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | gcore | 1.76 ms | 0.90 ms | 1.24 秒 | etcd 0.70/41MB、apiserver 1.18/302MB、kcm 1.23/115MB、sched 0.86/68MB、selfsim 0.71/18MB | 5つとも止まったまま（T） |
| 2 | gcore | 1.01 ms | 0.87 ms | 1.02 秒 | 0.43〜1.02 秒 | 止まったまま |
| 3 | gcore | 1.16 ms | 1.82 ms | 0.74 秒 | 0.39〜0.73 秒 | 止まったまま |
| 4 | gcore | 0.86 ms | 1.09 ms | 0.67 秒 | 0.39〜0.66 秒 | 止まったまま |
| 5 | Delve の `dump` | 1.30 ms | 2.46 ms | 10.27 秒（etcd） | etcd 10.26/10,844MB、apiserver 2.63/445MB、kcm 2.39/249MB、sched 1.61/182MB、selfsim 0.87/111MB | 5つとも動いていた（S） |

- 送信は60回で、返らなかったものは 0。スナップショットの前の送信（Pod 3つの割り当てまで）は 0.12〜0.14 秒で、スナップショットに重なった回は 0.55 秒、0.80 秒（gcore）、9.31 秒（Delve の `dump`）だった。kube-controller-manager と kube-scheduler のリースの持ち主は替わらず、交代の回数は 0 のまま。5つのプロセスは終わらなかった。
- gcore で止めたまま取る形では、止める時刻のずれは2ミリ秒以下で、0010 の1台の VM（1回の kill で 1.3〜1.7 ミリ秒）と同じ程度だった。止まっていた時間は、いちばん重い kube-apiserver のダンプで決まり、1回目（1.24 秒）のあとは 0.67〜1.02 秒で、0010（0.69〜0.74 秒）に近い。
- Delve の `dump` は、2つの理由でスナップショットに使えなかった。
  1. 取り外す（detach）と、その箱のプロセスが動き出した（ダンプのあとの状態が S）。箱ごとにダンプが終わった順に動き出すので、同じ瞬間にそろわない。
  2. 割り当てただけで使っていない領域も書き出す。etcd は bbolt の mmap の分で 10.8GB をディスクに書き、10秒かかった。gcore は同じ etcd で 41〜47MB だった。
- 1回目の測定（`results/snapshot-run1`）では、Delve の `dump` を2回続けた。2回目の etcd が止まっていたあいだに、kube-controller-manager と kube-scheduler がリースを更新できず（`Failed to renew lease`、`leaderelection lost`）、2つとも終わった。この回は、送る側が割り当て済みの Pod を消し残し、Node の上限（110）に届いて送信が返らなくなる不備があったので、送信の値は使わない（2回目の測定で直した）。

### ソースのパス

ビルドの箱では、ソースを `/src`、モジュールのキャッシュを `/go/pkg/mod`（名前付きのボリューム）に置き、GOROOT は公式のイメージの `/usr/local/go` のままビルドした。デバッグ情報のファイル名の根は3つだった（`results/dwarf-roots`、`llvm-dwarfdump --show-sources`）。

| バイナリ | `/src/...` | `/usr/local/go`（GOROOT） | `/go/pkg/mod`（GOMODCACHE） | その他（`./<autogenerated>` など） |
| --- | --- | --- | --- | --- |
| kube-controller-manager（vendor を使う） | 7,226 | 1,228 | 0 | 11 |
| etcd（vendor を使わない） | 358 | 1,099 | 1,127 | 6 |

コンポーネントの箱で取ったコアダンプを、送る側の箱で `dlv core` で開き、`list` でソースを出せるかを見た（`results/paths`）。

| 場合 | ソースが出たか |
| --- | --- |
| `/src` を同じパスで渡す（kube-controller-manager の関数） | 出た |
| `/src` を渡さない | 出ない（`open /src/k8s/pkg/controller/deployment/deployment_controller.go: no such file or directory`） |
| 別のパスに置き、`config substitute-path /src /work/src` | 出た |
| 送る側の箱に Go がない（`runtime.gopark`） | 出ない（`open /usr/local/go/src/runtime/proc.go`） |
| ビルドに使った版の GOROOT を `/opt/go/1.26.2` に置き、`substitute-path` | 出た |
| etcd の依存（bbolt）、モジュールのキャッシュを渡さない | 出ない（`open /go/pkg/mod/go.etcd.io/bbolt@v1.4.3/db.go`） |
| モジュールのキャッシュのボリュームを同じパスで渡す | 出た |

- 3つの根（ソース、GOROOT、GOMODCACHE）を、ビルドの箱と同じパスで渡せば、パスの対応は要らなかった。
- ただし、GOROOT はビルドに使った Go の版のソースでなければならない。etcd（Go 1.24.13）と Kubernetes（Go 1.26.2）を公式のイメージでビルドすると、どちらの GOROOT も `/usr/local/go` になり、1つの箱に同じパスで両方を置けない。版ごとに別のパスにするか、バイナリごとに `substitute-path` を使う必要がある。
- etcd（Go 1.24）のコアダンプは、Delve v1.27.2 では開けず（`Go version go1.24.13 is too old for this version of Delve`）、v1.26.3 で開けた。[0005](../decisions/0005-rebuild-tool-versions-delve.md) の「Delve の版は Go の版で選ぶ」は `dlv core` にも当てはまる。

## 見立てと照らした結果

| 0006 の「確かめていないこと」と #125 の見立て | 結果 |
| --- | --- |
| eBPF には `CAP_BPF`、`CAP_PERFMON` などと tracefs が要る | このカーネル（6.18）では `CAP_BPF` と `CAP_PERFMON` だけでは付かなかった。`CAP_SYS_ADMIN` か、`CAP_BPF`、`CAP_PERFMON` とホストの tracefs で付いた（確かめた）。Linux 6.15 までは `CAP_BPF` と `CAP_PERFMON` で付くはず（カーネルのソースから。確かめていない） |
| Delve は seccomp を外し、Yama しだいで `SYS_PTRACE` も要る | Docker の既定で動いた（確かめた）。Yama のあるカーネルでは `SYS_PTRACE` が要るはず（推測） |
| コアダンプを取り、`dlv core` で開ける | 既定の権限で、gcore で取って開けた（確かめた） |
| 箱をまたぐと、止める時刻のずれと止める時間が広がるかもしれない | ずれは2ミリ秒以下、止める時間は 0.67〜1.24 秒で、1台の VM と同じ程度だった（確かめた） |
| ソースを同じパスに置けば対応は要らない | ソースのほかに、GOROOT（版ごと）と GOMODCACHE も同じパスに置く必要があった（確かめた） |

## 確かめていないこと

- Mac（OrbStack、Apple Silicon）のコンテナで動くか。OrbStack の Linux のカーネルの版（6.16 より前か後か）、tracefs が VM にあるか、Yama の ptrace_scope、arm64 のバイナリへの uprobe。下の手順で確かめる。#122 と同じ。
- Yama の ptrace_scope が 1 以上のカーネルで、Delve と gcore に `SYS_PTRACE` が要るか。
- 箱の中で root でないユーザーで動かしたとき、user namespace を使うコンテナのランタイム（rootless）のとき。
- 0010 の uprobe-rec（ring buffer、スタック、構造体の読み出し）を tracefs の付け方で動かすこと。probecheck は当たった回数と PID だけを数える。
- gdb に頼らないダンプの取り方（自前で `/proc/<pid>/mem` から書き出すなど）。
- 複数のマシンにまたがる箱（ネットワーク越しの時計のずれ）。この実験の箱は同じカーネルの上にある。

## Mac で確かめる手順

Mac が要るので、本人に頼む。#122 と 0012 の Mac の項目とまとめた手順は [mac-check](../../experiments/mac-check/README.md)。所要時間は権限の比較だけなら10分ほど。手順は [README の Mac の節](../../experiments/container-tracing/README.md#mac-で確かめる手順orbstackapple-silicon)。結果の `results/permissions-mac/` と、最初の確認のコマンドの出力（カーネルの版、BTF、Yama、tracefs）を PR かこの記録に足す。

## 提案

この記録では決めず、提案として書く。判断の記録と要件は、この PR では変えていない。

- **0006 の「箱ごとの権限」の値（コンポーネントの箱）。** eBPF の記録には、Linux 6.16 以降では `CAP_SYS_ADMIN` か、`CAP_BPF`、`CAP_PERFMON` とホストの tracefs（書き込み可）のどちらかが要る。Delve とコアダンプには、Docker の既定に加えて、Yama のあるカーネルでは `SYS_PTRACE` を足す。tracefs を渡す形は `CAP_SYS_ADMIN`（mount なども許す）より狭いが、ホスト全体の tracing を操作できる点では強い権限であることを、0006 の「箱ごとの権限」に書く。どちらを既定にするかは、Mac での結果（OrbStack で tracefs を渡せるか）を見てから決める。
- **eBPF の Tracer（#118）。** perf の uprobe の PMU で付けて EACCES のときは、tracefs の `uprobe_events` で付ける道を持つ（cilium/ebpf v0.22.0 は切り替えない）。tracefs に作った uprobe は、エージェントが落ちると残るので、起動のときに自分の名前のグループの uprobe を消す。BPF の中の PID はホストの名前空間の値なので、エージェントが箱の中の PID に直す（`/proc/<pid>/status` の NSpid、または `bpf_get_ns_current_pid_tgid`）。
- **スナップショットの実装（#121）。** すべての箱のエージェントに止める指示を送り、止めたまま gcore の形（使っていない領域を書かないダンプ）で取り、すべて取れてから動かす。Delve の `dump` は使わない（取り外すと動き出し、領域を全部書く）。止める指示は HTTP で並べて送っても、ずれは2ミリ秒以下だった。
- **ビルドの箱と共有の置き場（#128）。** ソース、GOMODCACHE、GOROOT を、どの箱でも同じパスに置く。GOROOT は Go の版ごとのパス（例: `/opt/go/1.26.2`）にし、ビルドの箱でそのパスの Go でビルドする。そうすれば、送る側の箱で `substitute-path` を使わずに、版の違うバイナリのソースを同時に開ける。
- **エージェント（#127）。** PID 1 として、待たない子孫のプロセスを刈り取る。`dlv core` は、ビルドに使った Go の版に合わせて Delve の版を選ぶ（0005）。
