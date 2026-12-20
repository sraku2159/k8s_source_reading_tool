# service-access: Service へのアクセスを、カーネルの側の観測と kube-proxy のソースにつなげる

[実験の記録 0025](../../docs/experiments/0025-service-access.md)（Issue #530）の道具とデータです。kaidoku-dev のクラスタは使わず、開発用の Linux の VM で、etcd、kube-apiserver、kube-proxy、CoreDNS を単体のプロセスとして動かしました。

## 中身

| ファイル | 役割 |
| --- | --- |
| `natwatch/` | netfilter の PREROUTING と LOCAL_OUT に BPF のプログラム（`BPF_PROG_TYPE_NETFILTER`、優先度 -99。DNAT のすぐあと）を置き、宛先が書き換わった新しい接続について、元の向きと返事の向きを JSON Lines で出す道具。独立した Go のモジュール |
| `natwatch/bpf/natwatch.bpf.c` | BPF の側。`natwatch.bpf.o` はこれを clang でビルドしたもので、Go に埋め込む |
| `setup.sh` | network namespace で Node と Pod の代わりを作り、etcd、kube-apiserver、Pod の代わりのサーバー、CoreDNS を動かし、`objects.yaml` を送る |
| `objects.yaml` | Node、Service `default/web` と `kube-system/kube-dns`、その EndpointSlice（kube-controller-manager の代わりに手で作る） |
| `podserver.py` | Pod の代わりの HTTP のサーバー。自分の名前を返す |
| `Corefile` | CoreDNS の設定（kubernetes のプラグイン） |
| `kubectl.sh` | 作業用の kubeconfig で kubectl を動かす |
| `run.sh` | kube-proxy を `MODE`（iptables か nftables）で動かし、ルールを保存し、natwatch を付けて node と pod-c から Service にアクセスする |
| `trace-rules.sh` | 追跡用のルール（iptables の TRACE か nftables の nftrace）を足してアクセスし、当たったルールを記録する。終わったら足したルールを消す |
| `link-write.sh` | Delve の `dlv trace` を kube-proxy のルールを書く関数に付け、EndpointSlice から pod-b を外して、呼び出しとそのあとのアクセスを記録する。最後に EndpointSlice を元に戻す |
| `dns-tap.sh` | CoreDNS を dnstap つきで動かし直し、問い合わせと答えを記録する |
| `verify.py` | `results/` の記録を、サーバーの答え（別の観測）と kube-proxy のルールの名前の計算に照らす。`--mutate` で Pod の IP と名前の対応を入れ替え、`--mutate-name` でルールの名前の計算の入力を変え、落ちることを確かめる |
| `teardown.sh` | 動かしたものを止め、network namespace を消す |
| `clock-skew.sh` | 製品の eBPF の Tracer と NetObserver の時刻のずれを測る（0030 の「未確認の点」）。`internal/adapter/netobserver/ebpf/clockskew_experiment_linux_test.go` を回数ぶん動かす。結果は `results/clock-skew/` |
| `results/` | このときの記録。kubeconfig、証明書、トークンは入れていない（作業用のディレクトリに残る） |

## 作り直す手順

前提: Linux（このときはカーネル 6.18.44、x86_64）、root、clang、libbpf の開発用ヘッダー、Go 1.26.2、iproute2、iptables（nf_tables）、nft、conntrack、dig、curl、python3。カーネルに `CONFIG_NETFILTER_BPF_LINK`、`CONFIG_DEBUG_INFO_BTF`、`CONFIG_NETFILTER_XT_TARGET_TRACE`、`CONFIG_NF_TABLES` が要る。バイナリの置き場は `BIN`（デフォルトは `/home/claude/bin`）、作業用のディレクトリは `WORK`（デフォルトは `/home/claude/svc-work`）。

```sh
# バイナリ（Kubernetes v1.36.0、etcd v3.6.8、CoreDNS v1.12.4、Delve v1.27.2、dnstap v0.4.0）
# kube-proxy は関数の引数を読むため最適化を外す
(cd <kubernetes> && go build -gcflags "all=-N -l" -o $BIN/kube-proxy ./cmd/kube-proxy)
(cd <kubernetes> && go build -o $BIN/kube-apiserver ./cmd/kube-apiserver && go build -o $BIN/kubectl ./cmd/kubectl)
(cd <etcd>/server && go build -o $BIN/etcd .)
GOBIN=$BIN go install github.com/coredns/coredns@v1.12.4
GOBIN=$BIN go install github.com/go-delve/delve/cmd/dlv@v1.27.2
GOBIN=$BIN go install github.com/dnstap/golang-dnstap/dnstap@v0.4.0

# natwatch
clang -O2 -g -target bpf -D__TARGET_ARCH_x86 -I/usr/include/x86_64-linux-gnu \
  -c natwatch/bpf/natwatch.bpf.c -o natwatch/natwatch.bpf.o
(cd natwatch && go build -o $BIN/natwatch .)

./setup.sh

# iptables のモード
MODE=iptables ./run.sh
MODE=iptables ./trace-rules.sh
MODE=iptables ./link-write.sh

# nftables へ移る前に、iptables のルールを消す（run.sh は残っていると止まる）
kill $(cat $WORK/kube-proxy.pid); ip netns exec node $BIN/kube-proxy --cleanup
MODE=nftables ./run.sh
MODE=nftables ./trace-rules.sh
MODE=nftables ./link-write.sh   # dlv が終わるとき kube-proxy も終わる（記録の「対象のプロセスへの影響」）

./dns-tap.sh

python3 -I verify.py            # すべて通る
python3 -I verify.py --mutate        # AssertionError で落ちる
python3 -I verify.py --mutate-name   # AssertionError で落ちる

./teardown.sh
```

`link-write.sh` は Delve が kube-proxy を終わらせるので、nftables の `link-write.sh` のあとに `run.sh` と `trace-rules.sh` をもう一度動かすと、`verify.py` が見る記録がそろう。

### eBPF の uprobe で書き込みを取る（`results/nftables/link-uprobe.*`）

[framerec](../all-frames/README.md) を nftables のモードの kube-proxy に付け、EndpointSlice を変えた。

```sh
$BIN/framerec -mode kernel -bin $BIN/kube-proxy -pid $(cat $WORK/kube-proxy.pid) \
  -sym 'k8s.io/kubernetes/pkg/proxy/nftables.(*Proxier).writeServiceToEndpointDNATs' \
  -dur 25s -out results/nftables/link-uprobe.jsonl 2> results/nftables/link-uprobe.log &
sleep 5
./kubectl.sh patch endpointslice web-abcde --type=json -p '[{"op":"remove","path":"/endpoints/1"}]'
wait
./kubectl.sh delete endpointslice web-abcde && ./kubectl.sh apply -f objects.yaml   # 元に戻す
```

`kubectl apply` だけでは外した endpoint が戻らなかったので、消してから送り直す。

### 製品の Tracer と NetObserver の時刻のずれ（`results/clock-skew/`）

ここだけは上のクラスタを使わない。テストのプロセスが自分で新しい network namespace を作り、nft で DNAT のルールを置く。リポジトリの直下で root で動かす。

```sh
experiments/service-access/clock-skew.sh experiments/service-access/results/clock-skew 3
```

## Mac（OrbStack）での確認

OrbStack のカーネルで同じことができるかは確かめていない。確かめるには、Node のコンテナ（またはマシン）の中で次を見る。Mac に何かを入れるときは本人の承認が要る。

```sh
uname -r
zcat /proc/config.gz | grep -E 'NETFILTER_BPF_LINK|DEBUG_INFO_BTF|KPROBES=|NF_TABLES=|XT_TARGET_TRACE'
```

`CONFIG_NETFILTER_BPF_LINK=y` なら、arm64 用に natwatch をビルドし直して（`-D__TARGET_ARCH_arm64`、`GOARCH=arm64`）、CAP_BPF と CAP_NET_ADMIN を持つコンテナで動かせる見込み（未確認）。
