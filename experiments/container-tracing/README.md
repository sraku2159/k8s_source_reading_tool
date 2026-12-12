# コンテナの中の eBPF、Delve、コアダンプ（#125）

記録: [docs/experiments/0011-container-tracing.md](../../docs/experiments/0011-container-tracing.md)

判断の記録 0006 のフェーズ1の形（コンポーネントごとのコンテナ、箱ごとに PID 1 のエージェント）で、
eBPF の uprobe、Delve、コアダンプに要る権限と、箱をまたいだスナップショットと、ソースのパスを確かめる。
エージェントは本物ではなく、実験用の最小の代役（`cmd/boxagent`）。

## 中身

| ファイル | 役割 |
| --- | --- |
| `cmd/boxagent/` | 箱の PID 1。コンポーネントを子として起動し、HTTP（`:7070`、`X-Token` の照合）で `GET /info`、`POST /run`（道具を自分の子として動かす。`{pid}` をコンポーネントの PID に置き換える）、`POST /stop`（SIGSTOP、止まったのを `/proc` で確かめる）、`POST /dump`（`gcore` か `dlv attach` の `dump`）、`POST /cont` を受ける |
| `cmd/probecheck/` | uprobe を付けられるかを段階ごとに確かめる。BPF のプログラムは cilium/ebpf の asm で組むので clang は要らない。`-tracefs` で、perf の uprobe の PMU の代わりに tracefs の `uprobe_events` で付ける。`-regs` で、最初の引数とその指す先、フレームポインタでたどった戻り先も記録する（amd64 と arm64、[mac-check](../mac-check/README.md) で使う） |
| `cmd/spin/` | 権限を比べるときの対象。`main.tick` を 10 ミリ秒ごとに呼ぶ（`-N -l` でビルドする）。`spin bench <秒数>` は休まず呼び、1秒ごとに1回あたりの時間を出す |
| `Dockerfile` | 箱のイメージ（ubuntu:24.04、gdb、python3） |
| `agentcli.py` | boxagent の HTTP を呼ぶ小さな部品 |
| `matrix.py` | 権限の組み合わせごとに箱を作り、eBPF、Delve の取り付けとブレークポイント、gcore と `dlv core`、Delve の `dump` と `dlv core` を試す |
| `build.sh` | ビルドの箱の代役。公式の Go のイメージで etcd（Go 1.24.13）と Kubernetes（Go 1.26.2）を `-N -l` でビルドする |
| `up.sh` | 5つのコンポーネントの箱と送る側の箱を起動する（`up.sh down` で消す） |
| `snapshot.py` | 送る側の箱で動かす。Deployment を送り続けながら、決めた時刻にすべての箱を同時に止め、ダンプを取り、動かす |
| `hostcap.sh` | ホスト（VM）で `capsh --drop=cap_sys_admin` の下で probecheck を PMU と tracefs で動かす |
| `realprobe.py` | 送る側の箱で動かす。kube-controller-manager の箱で、エージェントの子から `syncDeployment` に uprobe を付ける（PMU と tracefs） |
| `pathcheck.sh` | コアダンプを別の箱で `dlv core` で開き、ソース、GOROOT、GOMODCACHE の下のファイルを `list` で出せるかを見る |
| `summarize.py` | `results/` から記録の値を作り直す |

## results/

| 場所 | 中身 |
| --- | --- |
| `permissions/<組み合わせ>.json` | `matrix.py` の結果。環境（カーネル、BTF、Yama、tracefs、有効な capability）、eBPF の止まった段と当たった回数、Delve とコアダンプの出力 |
| `snapshot/` | `snapshot.py` の2回目の測定（`start.json`、`sends.jsonl`、`snap.jsonl`、`end.json`）。記録の値はこちら |
| `snapshot-run1/` | 1回目の測定の `snap.jsonl` と、kube-controller-manager と kube-scheduler がリースを失ったログの抜き出し。送信の値は使わない（記録に理由） |
| `host-capsh/` | `hostcap.sh` の結果（`pmu.json`、`tracefs.json`） |
| `realprobe-kcm.json` | `realprobe.py` の結果 |
| `paths/` | `pathcheck.sh` の場合ごとの出力と `summary.jsonl` |
| `dwarf-roots/` | `llvm-dwarfdump --show-sources` の、ファイル名の根ごとの数 |

トークン、鍵、kubeconfig、コアダンプは results/ に入れない（作業用の場所に置く）。

## 作り直す手順（Linux）

前提: Docker、Go 1.26 以上、gdb、llvm-dwarfdump、root。ソースは `$KSRC/k8s`（v1.36.0）と `$KSRC/etcd`（v3.6.8）。

```sh
cd experiments/container-tracing
export KSRC=/work/src KBIN=/work/bin KSECRETS=/work/secrets KCORES=/work/cores
mkdir -p $KBIN $KCORES $KSECRETS/cluster
# 道具（箱の中で動くので静的にビルドする）
CGO_ENABLED=0 go build -o $KBIN/ ./cmd/boxagent ./cmd/probecheck
CGO_ENABLED=0 go build -gcflags='all=-N -l' -o $KBIN/spin ./cmd/spin
(cd ../node-sim/selfsim && CGO_ENABLED=0 go build -o $KBIN/selfsim .)
GOBIN=$KBIN CGO_ENABLED=0 go install github.com/go-delve/delve/cmd/dlv@v1.27.2
GOBIN=/tmp/d126 CGO_ENABLED=0 go install github.com/go-delve/delve/cmd/dlv@v1.26.3 && mv /tmp/d126/dlv $KBIN/dlv-v1.26.3
docker build -t kaidoku-box:exp .
# ホストの tracefs（tracefs の組み合わせと up.sh で箱に渡す）
mount -t tracefs nodev /sys/kernel/tracing 2>/dev/null || true
# エージェントのトークン
head -c 32 /dev/urandom | base64 > $KSECRETS/agent-token

# 権限（11の組み合わせ）と、ホストで CAP_SYS_ADMIN だけを外したとき
python3 -I matrix.py results/permissions
./hostcap.sh results/host-capsh

# クラスタ: ビルドの箱でビルドし、秘密を作って起動する
./build.sh
#   $KSECRETS/cluster に sa.key と sa.pub（openssl）、tokens.csv（admin のトークン、system:masters）、token、
#   kubeconfig（server: https://apiserver:6443、insecure-skip-tls-verify）、agent-token を置く
./up.sh
# /exp は読み取り専用で渡しているので、結果は箱の /tmp に書いて docker cp で写す
docker exec k-backend python3 -I /exp/snapshot.py /tmp/snapshot 140 21,46,71,96,125 gcore,gcore,gcore,gcore,dlv
docker cp k-backend:/tmp/snapshot results/snapshot
docker exec k-backend python3 -I /exp/realprobe.py /tmp/realprobe-kcm.json
docker cp k-backend:/tmp/realprobe-kcm.json results/
# ソースのパス（コアは boxagent が $KCORES に書いた gcore のもの。名前は <箱>.<箱の中の PID>、例: kcm.12、etcd.13）
mkdir -p $KGOROOT/1.26.2 && docker run --rm -v ${KGOROOT:=/work/goroot}:/g golang:1.26.2 cp -r /usr/local/go/. /g/1.26.2/
./pathcheck.sh results/paths <kcm のコア> <etcd のコア>
llvm-dwarfdump --show-sources $KBIN/kube-controller-manager | ...   # dwarf-roots は根ごとに数えた
python3 -I summarize.py
./up.sh down
```

## Mac で確かめる手順（OrbStack、Apple Silicon）

この手順は Mac で試していない。OrbStack のコンテナは arm64 の Linux の VM の上で動くので、道具を linux/arm64 でビルドする。
OrbStack では、コンテナの IP に macOS から届く（と見込んでいる。届かないときは `matrix.py` を `--network host` の箱の中で動かす）。

```sh
cd experiments/container-tracing
export KBIN=$HOME/kaidoku-exp/bin KSECRETS=$HOME/kaidoku-exp/secrets
mkdir -p $KBIN $KSECRETS
# 1. 道具を linux/arm64 でビルドする
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o $KBIN/ ./cmd/boxagent ./cmd/probecheck
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -gcflags='all=-N -l' -o $KBIN/spin ./cmd/spin
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go install github.com/go-delve/delve/cmd/dlv@v1.27.2
cp $(go env GOPATH)/bin/linux_arm64/dlv $KBIN/dlv
docker build -t kaidoku-box:exp .
head -c 32 /dev/urandom | base64 > $KSECRETS/agent-token

# 2. VM の様子を見る（カーネルの版、BTF、Yama、tracefs、perf の uprobe の PMU）
docker run --rm --privileged --pid host kaidoku-box:exp sh -c '
  uname -r; ls /sys/kernel/btf/vmlinux; cat /proc/sys/kernel/yama/ptrace_scope;
  cat /sys/bus/event_source/devices/uprobe/type; ls /sys/kernel/tracing/uprobe_events || mount | grep -E "tracefs|debugfs"'

# 3. 権限（2. で /sys/kernel/tracing が VM にないときは、tracefs の3つの組み合わせは失敗する。そのまま結果を残す）
python3 matrix.py results/permissions-mac
python3 summarize.py   # permissions-mac を見るときは、summarize.py の results/permissions を書き換える
```

見る点:

- 2. のカーネルの版が 6.16 以上なら、`bpf_perfmon` は付けるところで失敗し、`sys_admin` と `tracefs_bpf_perfmon` で付くはず（このクラウドの VM と同じ）。6.15 以下なら `bpf_perfmon` で付くはず。
- Yama の `ptrace_scope` が 1 以上なら、`default` で Delve の取り付けが断られ、`ptrace`（`SYS_PTRACE`）で通るはず。
- クラスタ（`build.sh`、`up.sh`、`snapshot.py`）も試すときは、`build.sh` の Go のイメージが arm64 で動く。所要時間はビルドを入れて30分ほど。#122 の手順と合わせて行える。
