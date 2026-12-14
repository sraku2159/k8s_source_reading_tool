# 0025 Service へのアクセスを、カーネルの側の観測と kube-proxy のソースにつなげて見せられるか

- 関係する Issue: #530
- 状態: 開発用の Linux の VM で試した（2026-12-14）。作り方は「選んだ案と理由」に候補を書き、本人に決めてほしい点を残した（相談中）。
- 試した環境: 開発用の VM（Firecracker、カーネル 6.18.44、x86_64、4 CPU、メモリ 15GB、IPv6 は無効）。Kubernetes v1.36.0（Go 1.26.2）の kube-apiserver と kube-proxy（kube-proxy は `-gcflags "all=-N -l"`）、etcd v3.6.8、CoreDNS v1.12.4、Delve v1.27.2、iptables v1.8.10（nf_tables）。kaidoku-dev のクラスタ（`up` と `StartCluster`）は使っていない。手順は [experiments/service-access](../../experiments/service-access/README.md)。

本人は Service にアクセスしたときにどんなトレースになり、Service 自体がどう動くかを見たい。今のツールは uprobe で Go の関数を見る。ところが Service へのアクセスでは、リクエストは Kubernetes の Go のコードをほとんど通らない。

- 名前の解決: CoreDNS（Go。Kubernetes のリポジトリの外）が答える。
- 転送: カーネルの netfilter（iptables か nftables）のルールが、どの Pod に送るかを決める。
- ルールを書くのは kube-proxy。kube-proxy は EndpointSlice を見てルールを書く。EndpointSlice は kube-controller-manager が Pod を見て作る。

アクセスの瞬間を見るには、カーネルの側で見る仕組みが要る。それが作れるか、作るなら何が要るかを確かめる。

## 比べる基準

- アクセスごとに、名前の解決の答え、当たったルール、届いた Pod が取れるか。iptables と nftables の両方で。
- 当たったルールから、それを書いた kube-proxy の処理（uprobe で取ったステップ）へつなげられるか。つなぐ鍵は何か。
- 今のエージェント（コンテナの PID 1、0006 と 0007）に足せる形か。必要な権限。
- 対象のプロセスを壊さないか。
- 今のクラスタに何を足せばよいか。実装と保守の手間。

## 今のクラスタの構成

フェーズ1のクラスタ（0018）は etcd、kube-apiserver、kube-controller-manager、kube-scheduler と、模擬の Node（0001 で選んだ、Node と Lease を自前で更新するもの）だけである。kubelet、kube-proxy、CoreDNS、コンテナのランタイム、CNI はない。Pod は Node に割り当てられたあと Pending のままで、IP も持たない。このため、今のクラスタでは次のことが起きない。

- Pod が Ready にならないので、EndpointSlice に endpoint が入らない（kube-controller-manager の EndpointSlice のコントローラーは動くが、空の EndpointSlice を作るだけ）。
- ルールを書く kube-proxy がいない。名前を答える CoreDNS もいない。

Service のアクセスを見るには、少なくとも「IP を持って Ready になる Pod」「kube-proxy」「CoreDNS」の3つが要る。

## カーネルの側で使える方法

| 方法 | 分かること | この VM で | メモ |
| --- | --- | --- | --- |
| kprobe | 任意のカーネルの関数 | 使えない（`CONFIG_KPROBES` なし） | |
| fentry / fexit | 任意のカーネルの関数（BTF） | 読み込みが `EPERM` | `available_filter_functions` も root で読めない。この VM の制限で、一般のカーネルの性質ではない（推測） |
| tracepoint、tp_btf | `net`、`skb`、`sock`、`tcp`、`udp` など | 使える | NAT の結果を持つ tracepoint はない |
| netfilter のフックに置く BPF（`BPF_PROG_TYPE_NETFILTER`、カーネル 6.4 以降、`CONFIG_NETFILTER_BPF_LINK`） | フックを通るパケットと、その conntrack | 使える | **今回使った方法**。network namespace ごとに置く |
| iptables の TRACE、nftables の nftrace | 当たったルールの並び | 使える | 追跡用のルールを足す必要がある。nftables では map のどの要素を選んだかは出ない |
| conntrack のイベント（netlink） | 新しい接続の元の宛先と返事の送り元 | 使える（`conntrack -E`） | BPF でないので、CAP_NET_ADMIN だけで取れる |

OrbStack のカーネル（7.2 系、arm64）で、netfilter の BPF と kprobe が使えるかは確かめていない。手順を README の「Mac での確認」に用意した。

## 試した構成

network namespace「node」を Node に見立て、kube-proxy をそこで動かした。Pod の代わりに network namespace を4つ作り、node と veth でつないだ（ブリッジを使わず、Pod ごとに /32 の経路を引く。Calico と同じ形で、br_netfilter が要らない）。

| 名前 | IP | 中身 |
| --- | --- | --- |
| pod-a、pod-b | 10.244.0.11、10.244.0.12 | 自分の名前を返す HTTP のサーバー（8080） |
| pod-dns | 10.244.0.10 | CoreDNS（kubernetes のプラグイン） |
| pod-c | 10.244.0.20 | アクセスする側 |

Service `default/web`（ClusterIP 10.96.0.100:80 → 8080）と `kube-system/kube-dns`（10.96.0.10:53）を作り、EndpointSlice は kube-controller-manager の代わりに手で作った（中身はコントローラーが作るものと同じ形）。

カーネルの側の観測には自作の [natwatch](../../experiments/service-access/natwatch/main.go) を使った。netfilter の PREROUTING と LOCAL_OUT に、DNAT（優先度 -100）のすぐあとの優先度 -99 で BPF のプログラムを置く。新しい接続の最初のパケットで conntrack を読み、宛先が書き換わっていれば、元の向き（送り元 → ClusterIP:port）と返事の向き（Pod の IP:port → 送り元）を送る。kprobe も fentry も使わない。

## 結果

### アクセスごとの届いた Pod

| モード | アクセス | natwatch のイベント | サーバーの答えとの一致 |
| --- | --- | --- | --- |
| iptables | node から6回、pod-c から6回 | TCP 12（node は LOCAL_OUT、pod-c は PREROUTING）、DNS の UDP 1 | 12 件すべて一致 |
| nftables | 同じ | 同じ | 12 件すべて一致 |

正しさの根拠は Pod の代わりのサーバーが返した自分の名前（`results/<モード>/access.txt`）で、natwatch の入力とは別の観測である。iptables では、届いた Pod の endpoint から kube-proxy と同じ計算で `KUBE-SEP-<ハッシュ>` の名前を作ると、`rules.txt` にその endpoint への DNAT の chain があった。nftables では、ClusterIP:port から `services` の map で行き先の chain を読むと、その chain の map に届いた Pod の endpoint があった（どの要素に当たったかは決まらない）。確かめ直しは `python3 -I verify.py`。Pod の IP と名前の対応を入れ替える `--mutate`、ルールの名前の計算の入力を変える `--mutate-name` では落ちる。

### 当たったルール

- **iptables:** TRACE で、`KUBE-SVC-CDGGSHYLG3RE2FKL` の確率のルール（コメント `default/web:http -> 10.244.0.11:8080`）から `KUBE-SEP-QZSIC2ZS53EHPBVZ` の DNAT へ進むのが見えた。3回のアクセスで、当たった KUBE-SEP とサーバーの答えが一致した（`results/iptables/trace.txt`）。
- **nftables:** nftrace で、`services` の vmap から `service-SUSTUHLJ-default/web/tcp/http` の `dnat ip to numgen random mod 2 map { 0 : 10.244.0.11 . 8080, 1 : 10.244.0.12 . 8080 }` に当たったのが見えた。ただし、map のどの要素を選んだかは出ない（`results/nftables/trace.txt`）。選んだ Pod は conntrack にしかない。

ルールの名前の決まり方はモードで違う。

- **iptables:** endpoint ごとの chain の名前は「Service のポートの名前、プロトコル、endpoint」のハッシュから決まる（`pkg/proxy/iptables/proxier.go` の `servicePortEndpointChainName`）。natwatch で取った「ClusterIP:port → Pod の IP:port」から、当たった KUBE-SEP のルールまで一意に決められる。TRACE のようにルールを足さなくてよい。
- **nftables:** chain の名前は「名前空間、Service の名前、プロトコル、ポートの名前」のハッシュから決まり、endpoint は入らない（`pkg/proxy/nftables/proxier.go` の `servicePortChainNameBase`）。natwatch から決まるのは Service の chain までで、その中の map のどの要素に当たったかは決まらない。届いた Pod の endpoint がその map にあることは確かめられる。

### 名前の解決

2つの取り方を確かめた。

1. **CoreDNS の dnstap プラグイン（追跡なし）:** Corefile に `dnstap unix://<ソケット> full` を足すと、問い合わせと答えが丸ごと届いた。`web.default.svc.cluster.local. A 10.96.0.100`（NOERROR）と、ない名前の NXDOMAIN が取れた（`results/dns/dnstap.yaml`）。送り元は pod-c の IP のまま（DNAT だけで、送り元は書き換わらない）。
2. **natwatch:** pod-c → 10.96.0.10:53 の UDP が pod-dns の 10.244.0.10:53 に書き換わったのが見えた。名前と答えの中身は見えない。

CoreDNS は Go なので、今の uprobe でも関数は見られる。ただしソースは Kubernetes のリポジトリの外にあるので、etcd と同じく取得の定義が要る。答えの中身は dnstap の方が確実に取れる（uprobe で取るなら、答えを組み立てる関数と式を決める必要がある。未確認）。

### ルールを書いた kube-proxy の処理へつなぐ

EndpointSlice から pod-b を外し、kube-proxy がルールを書き直すところを関数の入口で取った。

| モード | 関数 | 取れたこと |
| --- | --- | --- |
| iptables | `(*Proxier).writeServiceToEndpointRules` | 1回の同期で4つの Service すべてについて呼ばれた。書き直した `default/web:http` だけ1つ目の引数（LineBuffer）が `realLineBuffer`、ほかの3つは `discardLineBuffer` だった（`results/iptables/link-dlv.txt`） |
| nftables | `(*Proxier).writeServiceToEndpointDNATs` | 書き直した `service-SUSTUHLJ-default/web/tcp/http` についてだけ呼ばれ、endpoints は1つだった（`results/nftables/link-dlv.txt`） |

そのあとのアクセスは4回とも pod-a に届いた（`link-natwatch.jsonl` と `link-access.txt`）。

eBPF の uprobe でも、nftables のモードの `writeServiceToEndpointDNATs` に付けて、EndpointSlice の変更で1回だけ呼ばれるのを取れた。[framerec](../../experiments/all-frames/framerec/main.go)（実験 0012 の道具）の kernel のモードで、`svcChain` の長さ 37（`service-SUSTUHLJ-default/web/tcp/http` の長さ）と `endpoints` の長さ 1 が読めた。文字列の中身は framerec のこのモードでは読んでいない（`results/nftables/link-uprobe.jsonl`）。

つなぐ鍵は次のとおり。

- **アクセス → ルール:** natwatch の「ClusterIP:port → Pod の IP:port」。iptables では endpoint の chain まで、nftables では Service の chain まで、上のハッシュで決まる。
- **ルール → kube-proxy の書き込み:** Service のポートの名前と endpoint。アクセスより前で最も近い書き込みを選ぶ。iptables では、`discardLineBuffer` の呼び出し（書いていない）を除く必要がある。そのために、引数の interface の動的な型を記録に残す必要がある。
- **kube-proxy の書き込み → EndpointSlice:** kube-proxy の `OnEndpointSliceUpdate` などで受け取った watch のイベント。今の関連付け（キーと resourceVersion、0009）と同じ考えで、kube-apiserver と kube-controller-manager の EndpointSlice のコントローラーへつなげる見込み（未確認）。

natwatch の時刻は `bpf_ktime_get_ns`（CLOCK_MONOTONIC）で、uprobe の記録と同じカーネルなら並べられる見込み（突き合わせは未確認）。

### 対象のプロセスへの影響

- Delve の `dlv trace --pid` は終わるとき（timeout で止めたとき）に kube-proxy も終わらせた。iptables と nftables の両方で起きた。
- eBPF の uprobe（framerec）を外したあとも、kube-proxy は動き続けた。
- natwatch は、宛先が書き換わった新しい接続の最初のパケットでだけイベントを出す。それ以外のパケットでは conntrack の状態を見てすぐに通す。負荷は測っていない。

## 作るときに要るもの

### エージェント

- netfilter の BPF を置くには、CAP_BPF と、その network namespace での CAP_NET_ADMIN が要る。BPF は置いたプロセスの network namespace のフックにしか付かない。kube-proxy と同じ network namespace（Node のコンテナ）のエージェントが置く形になる。
- 今の追跡のイベントは「Go の関数の入口、行、戻り」で、ソースの位置を持つ。アクセスのイベントはソースの位置を持たず、代わりに「当たったルール」と「書いた処理へのつながり」を持つ。中心のパッケージの型（domain.Event、Step）とエージェントの API に、新しい種類のイベントを足す必要がある。interface の変更なので、判断の記録にしてから進める。

### クラスタ

Service のアクセスを見るには、IP を持って Ready になる Pod、kube-proxy、CoreDNS が要る。Pod の作り方に3つの案がある（下の「選んだ案と理由」）。

## 選んだ案と理由

アクセスの瞬間の観測は **netfilter のフックに置く BPF（natwatch の形）で取れる**。iptables と nftables の両方で届いた Pod を取れ、ルールを書いた kube-proxy の関数にもつなげられた。当たったルールは、iptables では endpoint の chain まで、nftables では Service の chain まで、ルールの名前から決められる。名前の解決の答えは CoreDNS の dnstap で取れる。kprobe と fentry は使わない（この VM では使えず、使わなくても足りた）。

決めてほしい点は Pod をどう用意するかである。

1. **Pod を network namespace で模擬する（推し）:** 今の模擬の Node を広げ、Pod が割り当てられたら、Node のコンテナの中に network namespace と veth と小さなサーバーを作り、Pod の status に IP と Ready を書く。kube-proxy と CoreDNS は同じ Kubernetes と CoreDNS のソースからビルドして、Node のコンテナで動かす。
   - 利点: この実験と同じ形で動く。EndpointSlice のコントローラー、kube-proxy、CoreDNS は本物で、ソースも本物。DinD を使わない。Deployment や Job などで Pod が Running になるので、ほかのリソースの動きも先へ進む。
   - 欠点: Pod のイメージとコマンドは動かない（どの Pod も同じ小さなサーバー）。kubelet、CRI、CNI は追えない。Node のコンテナに CAP_NET_ADMIN と CAP_SYS_ADMIN（network namespace を作る）が要る。
2. **本物の kubelet、containerd、CNI を Node のコンテナで動かす:** コンテナの中でコンテナを動かすことになり、本人の「DinD は使わない」に当たる。privileged も要る。
   - 利点: Pod の起動まで本物。
   - 欠点: 決めた制約に反する。重い。
3. **Node を VM にする（0006 の「全部 VM」の提供者）:** OrbStack のマシンで、本物の kubelet、containerd、CNI、kube-proxy を動かす。
   - 利点: Pod の起動（kubelet、CRI、CNI、runc。どれも Go）まで追える。
   - 欠点: フェーズ1の範囲（コンテナだけ）の外。手間が一番大きい。Mac の OrbStack に依存する。

推しは1。理由は、本人が一番最初に見たい「Service へのアクセス」が、DinD なしで、今のコンテナの構成の延長で作れるからである。Pod の起動の中身（kubelet、CRI、CNI）は、あとで3を足して見る形にする（0001 で kubelet はフェーズ2に回している）。

未確認の点は次のとおり。

- OrbStack のカーネル（7.2 系、arm64）で netfilter の BPF が使えるか（`CONFIG_NETFILTER_BPF_LINK`）。
- Node のコンテナの中で network namespace を作れるか（権限とマウント）。
- IPVS のモード、IPv6、session affinity、NodePort と LoadBalancer（SNAT が入る）、Pod から自分の Service へのアクセス（hairpin）。
- natwatch の負荷。

### 手間の見積もり（推測）

案1で作る場合の PR の数の目安。

| 作業 | PR |
| --- | --- |
| 模擬の Node で Pod の network namespace と status を作る | 2〜3 |
| kube-proxy と CoreDNS をコンポーネントに足す（取得、ビルド、起動、観測する箇所） | 2〜3 |
| アクセスのイベントの型とエージェントの API（判断の記録、interface、実装、契約テスト） | 3 |
| アクセス → ルール → kube-proxy → EndpointSlice の関連付け | 2 |
| 画面に、アクセスと Service の動きを並べて出す | 1〜2 |

合わせて 10〜13。

## ほかのリソースへ広げる案

同じ考え（Go のコンポーネントは uprobe、カーネルの中の動きは netfilter のフックなどの BPF、外の仕組みはそのプラグインが出す記録）で、次のように広げられる。

| リソース | 中で動くもの | 今のクラスタ | 案1のあと | 案3のあと |
| --- | --- | --- | --- | --- |
| Service（ClusterIP） | ClusterIP の割り当て（kube-apiserver）、EndpointSlice のコントローラー、kube-proxy、netfilter、CoreDNS | 割り当てだけ | すべて | すべて |
| Deployment、ReplicaSet、Job、StatefulSet | kube-controller-manager | Pod の作成まで | Pod が Running になったあとの処理まで | 同じ |
| PersistentVolume と PVC | PV のコントローラー（バインド）、attach/detach のコントローラー | バインドまで（未確認） | 同じ | kubelet のマウントまで |
| Pod の起動 | kubelet、CRI（containerd）、CNI のプラグイン、runc | 割り当てまで | 模擬の作成だけ | すべて。CNI のプラグインは呼ばれるたびに起動する短いプロセスなので、プロセスを決めずにバイナリに付ける uprobe が要る |
| NetworkPolicy | CNI の実装 | なし | なし | CNI による |

Service と、Pod が Running になる前提のリソースは案1で、Pod の起動の中身は案3で見られるようになる。
