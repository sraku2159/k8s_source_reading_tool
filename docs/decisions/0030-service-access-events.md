# 0030 Service へのアクセスを、トレースの中でどう持つか

- 状態: 決定（2026-12-19、本人が「意味論、独立性、拡張性を確かめて問題がなければ案B」と答えた。確かめたところ案B は意味論と独立性に問題があったので、利点を残して意味を分けた案D にした）
- 関係する Issue: #642
- 関係する記録: [実験 0025](../experiments/0025-service-access.md)（アクセスの観測）、[0024](0024-pod-sandbox-and-node-runtime.md)（Pod の模擬）、[0003](0003-single-responsibility-interfaces.md)（interface は1つの責務）、[0007](0007-ebpf-main-tracing.md)（eBPF の追跡）、[0012](0012-portable-formats.md)（保存の形式）

## 決めること

Service へのアクセス（実験 0025 の natwatch が取る「元の宛先 → 書き換えた先の Pod」）を、中心のパッケージの型とエージェントの API でどう表すか。決まれば、トレースの保存、関連付けのルール、画面の作り方が決まる。

## 前提と制約

- アクセスの観測はカーネルの netfilter のフックに置く BPF で取る（実験 0025）。BPF は置いたプロセスの network namespace にしか付かない。kube-proxy と同じ network namespace（Node のコンテナ）のエージェントが置く。
- 本人の方針（2026-12-14）: カーネルの側でやることは最低限にする。BPF は「新しい接続の最初のパケットで、元の向きと返事の向きの組（プロトコル、送り元、宛先）を送る」だけにする。当たったルールの名前（iptables の `KUBE-SEP-<ハッシュ>`、nftables の Service の chain）を求めること、kube-proxy の書き込みへのつなぎは、Go の側（関連付けのルール）でやる。
- 今の追跡（`port.Tracer`）は、プロセスにアタッチして Go の関数を観測する。`domain.Event` は関数、goroutine、スタック、値を持つ。関連付けのルール（`port.CorrelationRule`）は `domain.Event` を受け取り、トレースは `domain.Step` の並びとして保存する。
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

### 案B: 別の port から `domain.Event` として流し、ステップとして持つ。アクセスの中身は型のある項目に入れる

- 内容:
  - port に `NetObserver`（名前は仮）を足す。`Attach(ctx, コンポーネント)` → `NetSession`。`Events() <-chan domain.Event` と `Detach` を持つ。`port.Tracer` は変えない（アタッチする相手がプロセスでなく network namespace なので、別の port にする。0003 の1つの責務）。
  - `domain.Event` と `domain.Step` に、型のある項目 `Flow *FlowFacts`（プロトコル、元の向きと返事の向きの組、フック）を足す。アクセスのイベントは Flow を持ち、Function、Goroutine、Stack、Values は空にする。Probe とステップの種類（`service-access`）は観測する箇所の定義から決める。
  - 関連付けのキーの種類に `service-port`（ClusterIP:port）と `endpoint`（Pod の IP:port）を足す。kube-proxy の書き込みのステップは観測する箇所の Extract でこの2つを取り出し、アクセスのステップは Flow から作る。つなぐのは今の `CorrelationRule` の1つとして足す。
  - エージェントの API に、アタッチする、イベントを受け取る、外すの3つを足す（`agent.proto` の変更。`Event` に `flow` の項目を足す）。
  - トレースの保存（`api/trace/v1/trace.proto` の `Step`）に `flow` を足し、保存のバージョンを 4 から 5 に上げる。読むときは知らない項目を捨てる（`internal/adapter/tracestore/file/codec.go` の `unmarshalOptions`）ので、バージョン 4 までの記録はそのまま読める。
  - `FlowFacts` の中身の案:

    | 項目 | 中身 |
    | --- | --- |
    | Protocol | `tcp`、`udp`、`sctp` |
    | Hook | `prerouting` か `local-out`（Node に入ってきたか、Node の中のプロセスから出たか。Node の上の Pod から送った接続も、veth を通って Node に入るので prerouting になる） |
    | Original | 元の向きの組（送り元の IP:port → 宛先の IP:port）。宛先が ClusterIP:port |
    | Reply | 返事の向きの組（送り元の IP:port → 宛先の IP:port）。送り元が届いた Pod の IP:port |

    当たったルールの名前は入れない。kube-proxy のモードとルールの名前の決まり方（実験 0025 の「当たったルール」）は関連付けのルールが知っていればよく、カーネルの側と型は知らなくてよい。
- 要件を満たすか: 満たす。
- 手間: 手元で interface の形だけ書いてみた（2026-12-19、push していない）。`domain` に `FlowFacts`（約40行）と `Event.Flow`、`Step.Flow`、`port` に `NetObserver` と `NetSession`（約20行）、記録でイベントからステップを作る所に1行。今のテストはそのまま通る。ほかに要るのは、`internal/archtest` の約束どおり契約テスト（`contract.RunNetObserver`）と fake（`internal/adapter/netobserver/fake`）、`NetSession` を `NetObserver` の組に足すこと。interface の PR は1本で済む見込み。
- 利点: 保存、UI へのイベント、捨てたイベントの扱い（`Lost`）、関連付け、時間の軸の表示を今の仕組みのまま使える。core の型の変更は項目を1つ足すことだけで、バージョン 4 までの保存した記録もそのまま読める。
- 欠点: ステップの中に「ソースの位置がないステップ」ができる。画面は Flow を持つステップをソースの代わりにアクセスとして表示する分けが要る。`Step` の項目のうち、アクセスでは空になるものが多い。

### 案C: 今の `port.Tracer` の観測する箇所の1つにする

- 内容: `domain.Probe` に netfilter のフックを指す位置を足し、Node のコンテナの kube-proxy のプロセスにアタッチした追跡が、そのプロセスの network namespace にアクセスの観測も置く。
- 要件を満たすか: 満たすが、Tracer の契約（プロセスの Go の関数を観測する）を広げる。
- 利点: port も API も増えない。
- 欠点: アクセスは kube-proxy のプロセスとは関係がない（同じ network namespace にいるだけ）。kube-proxy を観測しないときもアクセスを見たい場合に困る。Delve の実装はこの位置を持てない。`RunTracer` の契約テストを分ける必要がある。

### 案D: アクセスは別の型にし、関連付けはトレースの要素の和型の上でまとめて行う

案B の利点（関連付けの仕組みを1つに保つ、時間の軸に並べる）を残し、`Step` の意味を変えないように分けた案。

- 内容:
  - ドメイン: `domain.Access`（コンポーネント、時刻、`FlowFacts`）を足す。`Step` と `Event` は変えない（ソースの実行の一点のまま）。`FlowFacts` の中身は案B の表のまま。関連付けのキー（`service-port` は Original の宛先、`endpoint` は Reply の送り元）は `FlowFacts` から純粋な関数で求める。
  - port: `NetObserver`（`Attach(ctx, コンポーネント)` → `NetSession`）。`NetSession.Events()` は `domain.NetEvent`（アクセスか、捨てた数の通知のどちらか1つだけを持つ）を流す。`port.Tracer` は変えない。
  - トレース: `Trace.Accesses` にアクセスを持つ。ID はステップと同じ `StepID` の空間に置き、`Link`、`Uncorrelated`、`Unrelated` はアクセスも指せる。`TraceStore` に `AppendAccess` を足す。スナップショットと起動し直しのマーク（`Trace.Snapshots`、`Trace.Restarts`）と同じく、別の並びを同じ時間の軸に並べる。保存の形式（`trace.proto`）は外側の詳細なので、どう書くかは保存の PR で決める（バージョン 4 までの記録は読めるようにする）。保存の PR では、`restarts.jsonl` と同じくバージョン 4 のまま `accesses.jsonl` を足す形にした（ないトレースはアクセスがないものとして読むので、バージョンを上げなくてよい）。
  - 関連付け: `CorrelationRule` の入力を、トレースの要素の和型 `domain.Observation`（ステップのイベントかアクセスのどちらか1つ。共通の項目はコンポーネントと時刻）にする。今の宣言的なルールはステップのイベントだけを見て、アクセスには何も返さない。アクセスと kube-proxy の書き込みをつなぐルールを1つ足す。ルールの名前（`KUBE-SEP-<ハッシュ>` など）を求めるのはこのルール。
- 要件を満たすか: 満たす。
- 利点: `Step` と `Probe` の意味を変えない。ソースの位置が要る処理（ソースへの移動、行の観測、スナップショット、`ObjectIdentifier`）はステップだけを受け取り、アクセスの場合を考えなくてよい。関連付けの仕組みは1つのまま。
- 欠点: 案B より変更が大きい。`TraceStore` に1つ、`CorrelationRule` の入力の型の変更（今のルール、fake、契約テストの書き換え）が増える。

## 3つの点での評価（2026-12-19）

本人の基準（意味論、独立性、拡張性）で案を確かめた。

### 意味論

- 今の `Step` と `Event` は「プロセスがソースのある位置を実行した」ことを表す。`Event.Function` とスタックの先頭は `Probe` から決まり、`Probe` は関数、ファイル、行で位置を指す（`domain.Probe`、`ValidatePoint`）。
- 案B のアクセスには、ソースの位置、goroutine、スタック、値がない。`Step` の意味が「時間の軸のどれか」に広がり、`Probe` もソースの位置のない定義を持つことになる。
- 同じ形の前例として、捨てたイベントの通知（`Event.Lost`、`Step.Lost`）が項目の有無で別の種類を表している。その結果、`Lost > 0` の確かめが中心と外側の約10のファイルに散っている（`usecase/correlate.go`、`relevance.go`、`events.go`、`capture.go`、`objectidentifier`、`correlationrule/builtin`、`contract` など）。案B は2つ目の隠れた種類を足し、使う側がみな「アクセスの場合」を扱う形になる。置き換え可能性（どのステップでも同じに扱える）が崩れる。
- 案D と案A は、アクセスを別の型にするので問題がない。

### 独立性

- 案B では `NetObserver` が `domain.Event` を流すので、プロセスの観測の型（スタック、値、goroutine）の変更が `NetObserver` の契約にも及ぶ。契約テストも「Function と Stack が空」を確かめる形になる。
- 案D では `NetObserver` は自分の型（`domain.NetEvent`）だけを流し、`Tracer` とは型を共有しない。2つの観測は別々に差し替えられる（0003 の1つの責務）。
- 案C は `Tracer` の契約を広げるので、Delve の実装と分かれ、問題が大きい。

### 拡張性

- ソースの位置がない出来事は、この先も増える見込み。予定にあるものでは CoreDNS の応答（dnstap、0025 の残りの作業）がある。conntrack のイベントは、natwatch が動かないときの別の取り方で、同じ `Access` の別の実装になる。etcd の書き込みやスケジューリングは、各コンポーネントのソースに観測する箇所を置くので、ソースの実行のステップのまま。
- 案B では、新しい種類のたびに `Event`、`Step`、保存の形式に項目が増え、空の項目の組み合わせが増える。
- 案A では、要素の組ごとに関連付けの仕組みが要る。DNS の応答 → アクセス → kube-proxy の書き込みのように、ソースの位置のない要素どうしもつなぐので、組の数だけ仕組みが増える。
- 案D では、新しい種類は和型の変種を1つ足し、つなぐルールを足すだけで済む。関連付けの仕組みは1つのまま。

### まとめ

| | 意味論 | 独立性 | 拡張性 | 変更の大きさ |
| --- | --- | --- | --- | --- |
| 案A | 問題なし | 問題なし | 関連付けが組ごとに増える | 大 |
| 案B | `Step` と `Probe` の意味が広がる | 観測の型を共有する | 項目が増え続ける | 小 |
| 案C | `Tracer` の契約が広がる | Delve と分かれる | 種類ごとに `Tracer` が広がる | 小 |
| 案D | 問題なし | 問題なし | 変種とルールを足すだけ | 中 |

## 未確認の点

- ~~OrbStack のカーネル（arm64）で netfilter の BPF が使えるか~~: 使えた（2026-12-19、Mac、main d93ecdd）。natwatch は prerouting と output に付き、ClusterIP:80 → Pod の IP:8080 の書き換えを記録した。conntrack への切り替えは要らない。コンテナと Mac の時計のずれは 0.06 秒以内だった。
- ~~natwatch の時刻と uprobe の記録を同じ軸に並べたときのずれ~~: 測った（2026-12-21、クラウドの作業環境、Linux 6.18.44、x86_64）。どちらの時刻も `bpf_ktime_get_ns` を、アタッチしたときに求めた壁時計との差で直す。関数の入口のイベントと、その直後のつなぎのアクセスの差は、3回 × 200 件のすべてで、0 以上、プログラムが測った「呼ぶ直前からつなぎ終わるまで」以下だった。そこから求めたずれの範囲は、3回とも -100〜+60 µs の中だった（`experiments/service-access/results/clock-skew/`、`clock-skew.sh`）。並べる順を取り違えるのは、100 µs より近い2つだけ。Mac（arm64）は未確認。
- IPVS のモード、IPv6、NodePort と LoadBalancer（SNAT が入る）、hairpin。返事の向きの組を持てば SNAT も表せる見込み。

## 決めたこと

1. 案D にする。案B は本人の基準のうち意味論と独立性に問題があった（「3つの点での評価」）。案A は関連付けが要素の組ごとに分かれ、拡張性で劣る。案C は `Tracer` の契約を広げる。
2. カーネルの側でやることは、案B と同じく接続の組を送ることだけにする。ルールの名前を求めること、kube-proxy の書き込みや EndpointSlice へのつなぎは Go の側（関連付けのルール）でやる。
3. 小さな PR に分け、毎回動く状態でマージする。interface の PR（中心のパッケージ）は人が確かめてからマージする。
   1. `domain.Access`、`FlowFacts`、`NetEvent` と `port.NetObserver`、`NetSession`。契約テスト、fake、依存の向きのテスト。
   2. `Trace.Accesses` と `TraceStore.AppendAccess`。保存の形式とバージョン。
   3. `CorrelationRule` の入力を `domain.Observation` にする（今のルールはステップのイベントだけを見る）。
      `Observation` は `NetEvent` と同じ形（`Event` と `Access` のどちらか1つを指す）にし、共通の項目は `Component()` と `Time()` で読む。添字が観測を指すので、`EventLink` と `EventGroup` は `ObservationLink` と `ObservationGroup` に名前を変えた。ルールは扱う変種だけを見て、ほかの変種には何も返さない。
   4. 記録のユースケースで `NetObserver` を使う。エージェントの API（`agent.proto`）。
      記録のユースケースは、Start のときに記録の対象のコンポーネントすべてにアタッチ（関数の観測する箇所の定義があるかとは関係なく付ける。#668。アタッチする先のないものは飛ばし、どれにも付かなければ知らせる）、アクセスをステップと同じ ID の並びで保存して関連付けに渡す。アクセスは静かな時間を測るステップに数えず、記録の途中に起動し直したコンポーネントにもアタッチし直さない（network namespace はコンテナのもので、プロセスの起動し直しでは変わらない）。捨てた数の通知は、捨てたイベントのステップにする。エージェントの API は別の PR。
   5. natwatch を `internal/adapter/netobserver/ebpf` に移す。アクセスと kube-proxy の書き込みをつなぐルール。
      2026-12-19 追記（#674）: kube-proxy のモード（`--proxy-mode`）は設定の画面で選べるので、観測する箇所を両方のモードの関数に置く（iptables は `(*Proxier).writeServiceToEndpointRules`、nftables は `(*Proxier).writeServiceToEndpointDNATs`。動くのは選んだモードの関数だけ）。モードの違いは観測する箇所の定義で吸収し、取り出す値の名前をそろえて、ルール（`correlationrule/builtin` の `service-access`）は1つにした（本人の判断）。ルールは、アクセスの元の宛先と、書き込みの Service の ClusterIP:port が同じ `service-port` のキーなら、アクセスより前でいちばん近い書き込みにつなぐ。ClusterIP は `net.IP` のバイト列で、式では文字列の表記にできないので、IPv4 の4バイトを数で取り出してルールの側で表記にする。iptables では、書き直さない Service の呼び出し（`discardLineBuffer`）を、`realLineBuffer` の型の確かめの条件で外す。届いた Pod までは、引数のスライスを式で全部読めないのでつながない。nftables のモードが OrbStack で動くかは未確認。
   6. 画面でアクセスを出す（`ui.proto` を変える前に UI の担当に知らせる）。
      2026-12-19 追記（#680）: 関係する処理だけの表示（0016）でアクセスを出すため、アクセスを届いた先の Pod につなぐ。Pod の IP と Pod を結ぶ観測が記録になかったので、kube-apiserver の `podStatusStrategy.PrepareForUpdate`（Pod の IP、名前、uid、所有者の uid）と、削除の `OptimisticDelete` の戻りを観測する箇所に足した。ルール `pod-endpoint` は、アクセスの届いた先の IP と同じ IP の Pod の status の更新のうち、アクセスより前でいちばん近いものにつなぐ。Pod の IP は使い回されうるので、その Pod の削除を更新とアクセスのあいだに観測したらつながない（テストで固定した）。
      2026-12-19 追記: Mac での確かめで、関係する Pod の status の更新が「関連付けられなかった処理」に出た。更新の前の処理（Node の側が Pod を動かすところ）は観測しないので、送ったデータから関連付けでたどれず、所有者の UID で関係するとしたステップ（0016 の決まり 2）になっていた。ルール `pod-bound-status` で、更新をその Pod の kube-scheduler の bind（`DefaultBinder.Bind`）に Pod の UID でつなぎ、たどれるステップにした。Node の側は `spec.nodeName` の決まった Pod だけを動かすので、更新は bind のあとに起きる。所有者の UID で関係するとしたステップを、たどれたステップに数える変え方は採らなかった。所有者の UID は「関係するオブジェクトか」は示すが、鎖のどこにつながるかは示さないので、観測する箇所を外して鎖が切れたことが画面で見えなくなる（0016 の受入条件の「観測する箇所を1つ外して」）。
4. 捨てたイベントの通知（`Event.Lost`、`Step.Lost`）も同じ問題を持つ。案D の和型ができたあと、変種に移すかを別の Issue で相談する。この記録の範囲ではない。2026-12-21 追記: #721 で変種に移すと決めた（[0032](0032-lost-events-sum-type.md)）。
5. 書き換えた先がループバック（127.0.0.0/8）の接続は、アクセスとして記録しない（2026-12-26）。Docker がコンテナの中に置く名前解決のサーバー（127.0.0.11:53）への問い合わせが、1つのトレースに24行並んだ。Kubernetes は Endpoint の IP にループバックを受け付けないので、Service へのアクセスは落とさない。前に保存したトレースの行はそのまま残る。
