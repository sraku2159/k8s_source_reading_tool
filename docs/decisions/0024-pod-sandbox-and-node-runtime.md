# 0024 Service のアクセスを見るための Pod の用意と、フェーズ2の Node の動かし方

- 状態: 決めること1は決定（2026-12-14、本人がメインのチャットで案Aを了承した）。決めること2はフェーズ2まで後回し（同じ日、本人が決めた）
- 関係する Issue: #545（実験は #530）
- 関係する記録: [実験 0025](../experiments/0025-service-access.md)、[0006](0006-runtime-topology.md)（実行環境の形）、[実験 0001](../experiments/0001-node-simulation.md)（Node の模擬）

## 決めること

1. フェーズ1で、Pod を network namespace で模擬する（実験 0025 の案1）ときの、差し替えの境目。フェーズ2で本物の kubelet に替えるとき、どこを替えればよいか。
2. フェーズ2で本物の kubelet、コンテナのランタイム、CNI を動かす Node を、どの実行環境で動かすか。OrbStack に頼らずに動かせるか。

1 は2の答えによらず決められるように書く。2は本人と相談する。

## 前提と制約

- 要件: フェーズ1は kubelet を動かさず、Node を模擬する（[要件](../requirements.md)の「クラスタの起動と設定」）。フェーズ2で kubelet とコンテナのランタイムを足し、Pod の起動までを追う（[マイルストーン](../requirements.md#マイルストーン)）。実行環境は「コンテナのほか、OrbStack の Linux マシン、KubeVirt、クラウドの VM など」を足せるようにする（[実装方針](../requirements.md#実装方針)）。
- 本人の決まり: DinD は使わない。システムとして docker compose に依存させない。
- 今の形（0006）: コンポーネントごとにコンテナを1つ置く。バックエンドはエージェント（コンテナの PID 1）越しにビルド、起動、追跡をし、提供者の API（docker.sock など）は使わない。Node は kube-apiserver の上のオブジェクトだけで、Node のコンテナはない。
- 今の NodeSimulator（`internal/core/port/node.go`）は Node と Lease だけを書き、Pod には書かない（トレースが binding で終わるように）。

## 今の構成が OrbStack にどれだけ依存しているか

コードを読んで洗い出した（2026-12-14、main の `3b0546c`）。Mac で動かしたのは OrbStack だけで、ほかのランタイムでは試していない。

| 何に | 依存の中身 | OrbStack でなければならないか |
| --- | --- | --- |
| コンテナのランタイム | `internal/adapter/environment/container` は docker 互換の CLI（`-docker` で変えられる）を呼ぶ。`docker run` の `--cap-add`、`--volume`、`--network`、`-p 127.0.0.1:` を使う | いいえ。Docker Desktop、Colima、Rancher Desktop でも同じ CLI で動く見込み（未確認）。Podman は細かい違いがありうる |
| Linux のカーネル | uprobe と BTF（eBPF の追跡）、CAP_BPF と CAP_PERFMON、書き込めるホストの tracefs（6.16 以降で CAP_SYS_ADMIN なしに uprobe を付ける道）、コアダンプ。Service のアクセスを見るなら `CONFIG_NETFILTER_BPF_LINK`（6.4 以降） | いいえ。必要な機能を持つカーネルならよい。OrbStack のカーネル 7.2 の不具合（実験 0023）は、uprobe の名前を重ねない回避で、ほかのカーネルでも害はない |
| CPU の種類 | Apple Silicon では arm64。ビルドも追跡も arm64 で確かめた（実験 0019） | いいえ |
| ネットワーク | コンテナ同士は内側のネットワークで、コンテナの名前でつなぐ。外に出すのは UI のポートだけで、Mac の 127.0.0.1 に出す。Mac の kubectl も localhost でつなぐ | いいえ。docker 互換のランタイムの機能 |
| イメージとボリューム | リポジトリの Dockerfile でイメージを作り、docker の volume にソースとビルドを置く | いいえ |
| 構成の定義 | `Provider` の値に `orbstack` を使うのはテストだけ。OrbStack のマシンの提供者（`internal/adapter/environment/orbstack`）は 2026-12-14 に消した | いいえ |

フェーズ1のコードは OrbStack の固有の機能を使っていない。依存しているのは「docker 互換の CLI」と「必要な機能を持つ Linux のカーネル」の2つで、要件と記録の文章が OrbStack を名指ししているだけである。

## 決めること1: Pod の用意の境目

### 案A（推し）: Pod の模擬を Node の模擬と別の port にし、Node の動かし方を構成の定義で選ぶ

- 内容:
  - core の port に `PodSimulator` を足す。`Sync(ctx)` は、模擬する Node に割り当てられた Pod について、Node のコンテナのエージェントに Pod のサンドボックス（network namespace、veth、Node の podCIDR からの IP、Pod のコンテナのポートで待つプログラム）を作らせ、Pod の status（podIP、Running、Ready）を書く。消えた Pod のサンドボックスは消す。何度呼んでも同じ状態になる。`NodeSimulator` は今のまま Node と Lease だけを書く。
  - サンドボックスで動かすプログラムは、イメージの名前から引く表で決める。デフォルトは自分の名前を返す小さなサーバー。CoreDNS のイメージなら、ソースからビルドした CoreDNS を動かす（`kube-system/kube-dns` を本物の Deployment と Service のまま使うため）。
  - エージェントの API に、サンドボックスを作る、消す、一覧するの3つを足す（`.proto` の変更）。
  - Node のコンテナを1つ足し、kube-proxy をそこでコンポーネントとして動かす。この Node のコンテナには network namespace を作るための権限（CAP_SYS_ADMIN、CAP_NET_ADMIN）を持たせる。`domain.Permission` に用途の名前（例: `pod-network`）を足す。
  - アクセスの観測（実験 0025 の natwatch の形）は、Node のコンテナのエージェントの観測として足す。
  - 構成の定義に、Node の動かし方（`simulated` か `kubelet`）を持たせる。`kubelet` のときは `NodeSimulator` と `PodSimulator` を使わず、kubelet、コンテナのランタイム、CNI を Node の Box のコンポーネントとして動かす。kube-proxy と CoreDNS はどちらでも同じコンポーネントのまま使う。
- 要件を満たすか: フェーズ1の「kubelet を動かさない」を守ったまま、Service、Deployment、Job などで Pod が Running になる先まで追える。フェーズ2では Node の動かし方を `kubelet` に替えるだけで、kube-proxy、CoreDNS、アクセスの観測、関連付けのルールはそのまま使える。
- 手間: 実験 0025 の見積もりのとおり、PR 10〜13 本。そのうち core の interface の変更（`PodSimulator`、エージェントの API、`Permission`、構成の定義）は人の確認が要る。

### 案B: 今の NodeSimulator に Pod のサンドボックスまで持たせる

- 内容: `NodeSimulator.Sync` が Node、Lease に加えて Pod のサンドボックスと status も扱う。
- 要件を満たすか: 満たす。
- 手間: port が1つで済むが、「Pod には書かない」という今の約束と契約テストを変える。Node だけを模擬したい場合（トレースを binding で終えたい場合）と分けにくい。フェーズ2で外すとき、Node の模擬と Pod の模擬を一緒に外すことになる。

### 案C: 小さな CRI を自作し、kubelet だけ本物にする

- 内容: kubelet を Node のコンテナで本物として動かし、CRI の API に、network namespace と小さなサーバーを作るだけの自作のランタイムをつなぐ。
- 要件を満たすか: kubelet の中を追えるが、フェーズ1の「kubelet を動かさない」に反する。kubelet は cgroup、mount、volume の扱いで Node のコンテナに強い権限を求める（未確認）。
- 手間: 一番大きい。CRI の API の多くを実装する必要がある。

推しは案A。理由はフェーズ2で替える範囲が「Node の動かし方」の1か所にまとまり、kube-proxy、CoreDNS、アクセスの観測は替えずに使えるからである。

未確認の点は次のとおり。

- Node のコンテナで network namespace を作り、veth を張れるか（OrbStack と、ほかのランタイムで）。
- Node のコンテナから、ほかのコンテナ（kube-apiserver など）へ、Pod の IP の送り元でつなげるか（経路と SNAT の要否）。
- コントロールプレーンのコンテナから Pod の IP へ届くか（kube-apiserver のプロキシ、webhook を使う場合）。

## 決めること2: フェーズ2の Node の実行環境

本物の kubelet、containerd、CNI は Node に cgroup、mount、network namespace の強い権限を求める。コンテナの中で動かすと DinD に近くなる。

### 案1: Node をコンテナのまま、privileged で kubelet と containerd を動かす（kind と同じ形）

- 利点: 提供者を増やさずに済む。kind の実績がある。OrbStack、Docker Desktop、Colima のどれでも同じ形。
- 欠点: コンテナの中でコンテナを動かすので、本人の「DinD は使わない」に当たる。privileged が要る。
- 手間: 中くらい。

### 案2: Lima の VM を Node にする（Mac は Apple の Virtualization framework、Linux は QEMU）

- 内容: Environment の実装として Lima の提供者を足し、Node の Box を VM にする。コントロールプレーンはコンテナのまま。Mac でコンテナのランタイムに Colima（Lima の上の docker）を選べば、ツールを Lima にそろえられる。
- 利点: OrbStack に頼らない。Ubuntu などの普通のカーネルを選べ、カーネルのバージョンを自分で決められる。Mac と Linux の両方で動く。OSS。
- 欠点: VM の起動とディスクの用意に時間がかかる。コンテナの内側のネットワークと VM をつなぐ必要がある（kubelet → kube-apiserver、kube-apiserver → kubelet、バックエンド → エージェント）。
- 手間: 大きい。提供者の実装、ネットワークのつなぎ方、VM の中のエージェントの起動。

### 案3: OrbStack の Linux マシンを Node にする

- 利点: 起動が速く、OrbStack のコンテナと同じネットワークに置きやすい。
- 欠点: Mac と OrbStack に縛られる。カーネルは OrbStack のもので、バージョンを選べない（実験 0023 の不具合のような件を待つしかない）。
- 手間: 中くらい（2026-12-14 に消した実装を一から作る）。

### 案4: Linux のホストで、Node をホストのプロセスとして動かす

- 利点: Mac がない人も使える。VM の手間がない。
- 欠点: ホストの設定を変える（cgroup、iptables）。Mac の要件は満たさないので、ほかの案と並べて足す形になる。
- 手間: 中くらい。

案1〜4 は Environment の提供者を足す形でどれも足せる（0006 の拡張点）。推しは案2。理由は、OrbStack に頼らずに Mac と Linux の両方で動き、カーネルを選べるからである（実験 0023 のような OrbStack のカーネルの不具合を待たずに済む）。ただし、VM とコンテナのネットワークのつなぎ方を先に実験で確かめる必要がある。

未確認の点は次のとおり。

- Lima の VM と docker の内側のネットワークのつなぎ方（Mac の Virtualization framework と Linux の QEMU で）。
- Lima の VM の普通のカーネル（例: Ubuntu 24.04 の 6.8）で、uprobe、tracefs、`CONFIG_NETFILTER_BPF_LINK` が使えるか。
- Colima や Docker Desktop で、今のフェーズ1の `kaidoku-dev up` がそのまま通るか。

## 決めたこと

- 決めること1: 案A。Pod の模擬を Node の模擬とは別の port（`PodSimulator`）にし、構成の定義で Node の動かし方（`simulated` か `kubelet`）を選ぶ。理由は、フェーズ2で替える範囲が Node の動かし方の1か所にまとまり、kube-proxy、CoreDNS、アクセスの観測を替えずに使えるから。core の interface の PR と実装の PR は分け、interface の PR を先にマージする。
- 決めること2: フェーズ2まで後回しにする。案と調べた結果はこの記録に残す。フェーズ2のどの案も、Environment の提供者と構成の定義の Node の動かし方（`kubelet`）を足す形で入れられるので、今決めなくてよい。
