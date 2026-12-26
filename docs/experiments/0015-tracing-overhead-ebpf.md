# 0015 eBPF の Tracer の追跡の負荷（送信から binding の POST まで）

- 関係する Issue: #5（0004、0007、0010、#118）
- 状態: Linux の VM で試した（2026-12-13）。このツールの eBPF の Tracer で4つのコンポーネントに組み込みの観測箇所を置くと、送信から binding の POST までの中央値は追跡なしより約3〜4ms（約15%、同じ回の番号どうしで比べた値）延びた。95パーセンタイルの差は揺れの範囲。リースは失わず、取りこぼしは 0。Tracer のプロセスのメモリが約 2.2GB と大きい
- 試した環境: クラウドの作業環境の Linux の VM（Firecracker、カーネル 6.18.44、x86_64、4 CPU、メモリ 15GB、`CLK_TCK` 100）。Kubernetes v1.36.0（コミット `ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）と etcd v3.6.8 を Go 1.26.2 の `-N -l` でビルドしたバイナリ。追跡はこのツールの eBPF の Tracer（`internal/adapter/tracer/ebpf`）と組み込みの観測箇所（`probecatalog/builtin`）。手順とデータは [experiments/tracing-overhead-ebpf](../../experiments/tracing-overhead-ebpf/)。

0004 では、追跡の方式を選ぶために案A（Delve の tracepoint）、案B（`dlv trace --ebpf`）、案C（自作の eBPF の試作）を測っていたが、2026-12-06 に途中で止めた。その後、追跡の主は eBPF に決まり（0007）、1回の命中あたりの負荷は 0010 で測った。残っていたのは、実装した Tracer で送信から binding の POST までの時間を測ることで、ここで測る。

## 比べる基準

- 測り方は 0004 の[共通の測り方](0004-tracing-overhead.md#共通の測り方)に合わせる。開始は Deployment の作成の audit の `requestReceivedTimestamp`、終了はその Deployment の3つの Pod の binding の audit のうち最も遅い `stageTimestamp`。replicas 3 の Deployment を、慣らし3回のあと30回送る。1回ごとに3つの binding がそろうまで待つ。中央値と95パーセンタイル（小さい順に `ceil(0.95 × N)` 番目）を出す。
- 「追跡なし」は同じ `-N -l` のバイナリを追跡せずに動かした状態。「eBPF」は etcd、kube-apiserver、kube-controller-manager、kube-scheduler の4つに、組み込みの観測箇所（`ProbesFor` がそのコミットに返すもの）をすべて置いた状態。
- CPU は送信のあいだと送っていない60秒のあいだの平均（1つの CPU を100%とする、`/proc/<pid>/stat` の utime＋stime）。メモリは送信の終わりの VmRSS と VmHWM。
- 条件ごとにクラスタを起動し直し、各条件を2回ずつ測る。

0004 との違いは次のとおり。

- 1回の送信のあと3秒あけてから次を送る（0004 の手順には書いていない）。あけないと、kube-controller-manager の API の流量の上限（デフォルトの qps 20、burst 30）で待たされ、追跡なしでも中央値が 252.5ms になった（`results/none-nogap`）。6回目あたりから上限に当たり、値がのこぎりの形に揺れる。追跡の負荷より上限の待ちを測ってしまうので、間をあけた。間をあけた追跡なしの中央値（22.8〜24.3ms）は 0004 の追跡なし（26.1ms、Apple Silicon の OrbStack）に近い。
- 観測する箇所は 0004 の「関数の数」ではなく、実際にこのツールが置く組み込みの観測箇所（4つのコンポーネントで計33か所、関数の入口と途中の行、値の読み取りを含む）。
- カーネルの中で BPF のプログラムが使った時間は測っていない（この VM に bpftool がない）。uprobe の処理は追跡される側のスレッドで走るので、各コンポーネントの sys の時間に含まれる。

## やったこと

- [run.sh](../../experiments/tracing-overhead-ebpf/run.sh) で、etcd、kube-apiserver、kube-controller-manager、kube-scheduler と Node の模擬（selfsim）を起動した。eBPF の条件では、0013 と同じ記録用のテスト（`TestRecordBuiltinProbes`、タグ `experiment`）で4つにアタッチし、観測箇所を置き終えてから測り始めた。
- [analyze.py](../../experiments/tracing-overhead-ebpf/analyze.py) で audit.log と proc.txt から時間と CPU・メモリを出した（各 `results/<名前>/summary.json`）。

## 結果

送信から binding の POST までの時間（ms）。どの条件も30回すべての送信で3つの binding がそろった。

| 条件 | 中央値 | 95パーセンタイル | 最大 | リース | 取りこぼし |
| --- | --- | --- | --- | --- | --- |
| 追跡なし（none-1） | 24.3 | 33.4 | 51.5 | 失わない | - |
| 追跡なし（none-2） | 22.8 | 28.9 | 31.7 | 失わない | - |
| eBPF（ebpf-1） | 28.2 | 33.4 | 46.3 | 失わない | 0 |
| eBPF（ebpf-2） | 25.8 | 38.1 | 49.8 | 失わない | 0 |
| 参考: 間をあけない追跡なし（none-nogap） | 252.5 | 334.5 | 360.1 | 失わない | - |

CPU（%、送信のあいだ / 送っていないあいだ）とメモリ（MB、VmRSS / VmHWM）。2回の値を「1回目〜2回目」で書く。

| プロセス | 追跡なしの CPU | eBPF の CPU | 追跡なしのメモリ | eBPF のメモリ |
| --- | --- | --- | --- | --- |
| kube-apiserver | 3.8〜4.3 / 2.0〜2.3 | 3.8〜4.0 / 1.7〜2.0 | 289〜301 | 291〜304 / 〜311 |
| etcd | 1.5〜1.7 / 1.0〜1.2 | 1.5〜1.7 / 0.9〜1.1 | 57〜59 | 56〜58 |
| kube-controller-manager | 1.3〜1.4 / 0.8〜0.9 | 1.4 / 0.7〜0.8 | 132〜138 | 135〜139 |
| kube-scheduler | 0.4〜0.5 / 0.1 | 0.4 / 0.1〜0.2 | 77〜81 | 77〜81 |
| Tracer（記録用のテストのプロセス） | - | 5.7〜5.8 / 4.3〜5.0 | - | 1662〜1940 / 2187〜2188 |

- 記録したイベント（1回目 / 2回目）: etcd 3731 / 3723、kube-apiserver 1726 / 1725、kube-controller-manager 2823 / 2800、kube-scheduler 792 / 792。どちらも取りこぼし（`Lost`）は 0。
- `ProbesFor` が返した観測箇所は、4つのコンポーネントで計33か所（etcd 4、kube-apiserver 2、kube-controller-manager 18、kube-scheduler 9）。置けなかったものはない（`results/ebpf-*/recorder.log`）。
- Tracer が外れたあと、tracefs の `uprobe_events` は空に戻った（手で `wc -l` を見た。results/ に記録なし。これからの実行では run.sh が `status.txt` に `uprobe_events=<行数>` を残す）。
- Tracer のプロセスは、観測箇所を置き終えるまでに CPU を約12秒使い（`proc.txt` の `idle0` の行）、メモリは置き終えた時点でもう約 2.2GB だった。4つのバイナリ（計約 465MB）の DWARF と行の表を読み込んだためと考えるが、内訳は測っていない（推測）。0004 の案C の試作も、3つのバイナリの DWARF を読む deep の条件で VmHWM が 968MB だった。

0004 の途中の結果（ブランチ `issue-5-tracing-overhead`、コミット bc96ac7、Apple Silicon の OrbStack の arm64）との比べ。同じ測り方だが機械が違うので、差だけを比べる。

| 案 | 中央値（追跡なしとの差） | そのほか |
| --- | --- | --- |
| 案A Delve の tracepoint、10 の関数 | 118.3ms（約4.5倍） | 50 の関数で 1586.7ms。値を深く読むと kube-controller-manager がリースを失って終了 |
| 案B `dlv trace --ebpf` | 測れず | arm64 では "eBPF is not supported" でアタッチできない |
| 案C 自作の eBPF の試作、10〜50 の関数 | 21.4〜26.8ms（揺れの範囲） | 試作は値を読まないか、入口の引数だけ |
| このツールの eBPF の Tracer、33 か所（この記録） | 25.8〜28.2ms（約+3〜4ms） | 行の途中も含め、値を読む式をすべて評価 |

## 選んだ案と理由

方式は 0007 で eBPF に決めており、この記録で変えるものはない。実装した Tracer でも、送信から binding の POST までの延びは中央値で約3〜4ms、95パーセンタイルでは揺れの範囲に収まり、リースも失わなかった。Delve の tracepoint（案A）の延び（約4.5倍から60倍）と比べて桁が違う。

受入条件の「追跡を有効にした状態と無効にした状態で、同じデータを送信する」の閾値の材料（提案、決めていない）: この VM では、追跡ありの中央値は追跡なしの 1.06〜1.24 倍（2回ずつのすべての組み合わせ）、95パーセンタイルは 1.00〜1.32 倍だった。閾値を決めるときは、Mac（#122）での値も見てから決める。

## 分かったこと、残ったこと

- Tracer のメモリが約 2.2GB と大きい。0006 の配置ではコンテナごとにエージェントがあり、1つのコンテナの Tracer が読むのは1つのバイナリだけだが、kube-apiserver だけでも数百 MB になる見込み。内訳を測って減らす Issue を立てる。
- 間をあけずに送ると、kube-controller-manager の流量の上限で待たされる。「名前だけを変えた Deployment を5回送信する」などの受入条件を試すときに、追跡の負荷と取り違えないよう気をつける。
- 確かめていないこと: arm64（Mac、#122）、BPF のプログラムがカーネルの中で使った時間、kube-apiserver などが重い負荷のときの延び。
