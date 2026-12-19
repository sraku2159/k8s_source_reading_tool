# 0030 Service へのアクセスを、トレースの中でどう持つか

- 状態: 相談中
- 関係する Issue: #642
- 関係する記録: [実験 0025](../experiments/0025-service-access.md)（アクセスの観測）、[0024](0024-pod-sandbox-and-node-runtime.md)（Pod の模擬）、[0003](0003-single-responsibility-interfaces.md)（interface は1つの責務）、[0007](0007-ebpf-main-tracing.md)（eBPF の追跡）、[0012](0012-portable-formats.md)（保存の形式）

## 決めること

Service へのアクセス（実験 0025 の natwatch が取る「元の宛先 → 書き換えた先の Pod」）を、中心のパッケージの型とエージェントの API でどう表すか。決まれば、トレースの保存、関連付けのルール、画面の作り方が決まる。

## 前提と制約

- アクセスの観測はカーネルの netfilter のフックに置く BPF で取る（実験 0025）。BPF は置いたプロセスの network namespace にしか付かない。kube-proxy と同じ network namespace（Node のコンテナ）のエージェントが置く。
- 本人の方針（2026-12-14）: カーネルの側でやることは最低限にする。BPF は「新しい接続の最初のパケットで、元の向きと返事の向きの組（プロトコル、送り元、宛先）を送る」だけにする。当たったルールの名前（iptables の `KUBE-SEP-<ハッシュ>`、nftables の Service の chain）を求めること、kube-proxy の書き込みへのつなぎは、Go の側（関連付けのルール）でやる。
- 今の追跡（`port.Tracer`）は、プロセスに取り付けて Go の関数を観測する。`domain.Event` は関数、goroutine、スタック、値を持つ。関連付けのルール（`port.CorrelationRule`）は `domain.Event` を受け取り、トレースは `domain.Step` の並びとして保存する。
- 時刻: natwatch も今の eBPF の追跡も `bpf_ktime_get_ns`（CLOCK_MONOTONIC）を使う。今の eBPF の追跡は `monotonicToWall` で壁時計に直している（`internal/adapter/tracer/ebpf/tracer.go`）。同じ直し方で同じ時間の軸に並べられる見込み。
- core の interface の変更なので、決めたあとも interface の PR と実装の PR を分け、interface の PR は人が確かめてからマージする（CLAUDE.md）。

## 案

### 案A: アクセスを別の型にし、トレースに別の並びとして持つ

- 内容:
  - `domain.Access`（時刻、コンポーネント、プロトコル、元の向きと返事の向きの組、フック）を足す。`domain.Trace` に `Accesses []Access` を足す。スナップショットや起動し直しのマークと同じく、ステップと同じ時間の軸に並べて出す。
  - port に `AccessObserver`（`Attach(ctx, コンポーネント)` → `AccessSession`、`Events() <-chan domain.Access`、`Detach`）を足す。`port.Tracer` は変えない。
  - アクセスとステップのつなぎは、`CorrelationRule` とは別の関数（アクセスとステップの組を受け取る）で決める。`domain.Link` の片方がアクセスを指せるようにする。
- 要件を満たすか: 満たす。
- 利点: 型が中身に合う（アクセスにスタックや goroutine はない）。`domain.Step` の意味を変えない。
- 欠点: トレースの保存、UI へのイベント、`ui.proto`、関連付け、`Trace.Validate` のどれにも「ステップでないもの」を足すことになり、変更が一番大きい。関連付けが2つの仕組みに分かれる。

### 案B（推し）: 別の port から `domain.Event` として流し、ステップとして持つ。アクセスの中身は型のある項目に入れる

- 内容:
  - port に `NetObserver`（名前は仮）を足す。`Attach(ctx, コンポーネント)` → `NetSession`。`Events() <-chan domain.Event` と `Detach` を持つ。`port.Tracer` は変えない（取り付ける相手がプロセスでなく network namespace なので、別の port にする。0003 の1つの責務）。
  - `domain.Event` と `domain.Step` に、型のある項目 `Flow *FlowFacts`（プロトコル、元の向きと返事の向きの組、フック）を足す。アクセスのイベントは Flow を持ち、Function、Goroutine、Stack、Values は空にする。Probe とステップの種類（`service-access`）は観測する箇所の定義から決める。
  - 関連付けのキーの種類に `service-port`（ClusterIP:port）と `endpoint`（Pod の IP:port）を足す。kube-proxy の書き込みのステップは観測する箇所の Extract でこの2つを取り出し、アクセスのステップは Flow から作る。つなぐのは今の `CorrelationRule` の1つとして足す。
  - エージェントの API に、取り付ける、イベントを受け取る、外すの3つを足す（`agent.proto` の変更。`Event` に `flow` の項目を足す）。
  - トレースの保存（`api/trace/v1/trace.proto` の `Step`）に `flow` を足し、保存の版を 4 から 5 に上げる。読むときは知らない項目を捨てる（`internal/adapter/tracestore/file/codec.go` の `unmarshalOptions`）ので、版 4 までの記録はそのまま読める。
  - `FlowFacts` の中身の案:

    | 項目 | 中身 |
    | --- | --- |
    | Protocol | `tcp`、`udp`、`sctp` |
    | Hook | `prerouting` か `local-out`（Node の外から来たか、Node の中から出たか） |
    | Original | 元の向きの組（送り元の IP:port → 宛先の IP:port）。宛先が ClusterIP:port |
    | Reply | 返事の向きの組（送り元の IP:port → 宛先の IP:port）。送り元が届いた Pod の IP:port |

    当たったルールの名前は入れない。kube-proxy のモードとルールの名前の決まり方（実験 0025 の「当たったルール」）は関連付けのルールが知っていればよく、カーネルの側と型は知らなくてよい。
- 要件を満たすか: 満たす。
- 手間: 手元で interface の形だけ書いてみた（2026-12-19、push していない）。`domain` に `FlowFacts`（約40行）と `Event.Flow`、`Step.Flow`、`port` に `NetObserver` と `NetSession`（約20行）、記録でイベントからステップを作る所に1行。今のテストはそのまま通る。ほかに要るのは、`internal/archtest` の約束どおり契約テスト（`contract.RunNetObserver`）と fake（`internal/adapter/netobserver/fake`）、`NetSession` を `NetObserver` の組に足すこと。interface の PR は1本で済む見込み。
- 利点: 保存、UI へのイベント、捨てたイベントの扱い（`Lost`）、関連付け、時間の軸の表示を今の仕組みのまま使える。core の型の変更は項目を1つ足すことだけで、版 4 までの保存した記録もそのまま読める。
- 欠点: ステップの中に「ソースの位置がないステップ」ができる。画面は Flow を持つステップをソースの代わりにアクセスとして表示する分けが要る。`Step` の項目のうち、アクセスでは空になるものが多い。

### 案C: 今の `port.Tracer` の観測する箇所の1つにする

- 内容: `domain.Probe` に netfilter のフックを指す位置を足し、Node のコンテナの kube-proxy のプロセスに取り付けた追跡が、そのプロセスの network namespace にアクセスの観測も置く。
- 要件を満たすか: 満たすが、Tracer の契約（プロセスの Go の関数を観測する）を広げる。
- 利点: port も API も増えない。
- 欠点: アクセスは kube-proxy のプロセスとは関係がない（同じ network namespace にいるだけ）。kube-proxy を観測しないときもアクセスを見たい場合に困る。Delve の実装はこの位置を持てない。`RunTracer` の契約テストを分ける必要がある。

## 未確認の点

- OrbStack のカーネル（arm64）で netfilter の BPF が使えるか（Mac での確認待ち）。使えなければ、conntrack のイベント（netlink）で同じ組を取る形に替える。どの案でも port の形は変わらない。
- natwatch の時刻と uprobe の記録を同じ軸に並べたときのずれ。
- IPVS のモード、IPv6、NodePort と LoadBalancer（SNAT が入る）、hairpin。返事の向きの組を持てば SNAT も表せる見込み。

## 決めたこと

（決まるまでは空にしておく）
