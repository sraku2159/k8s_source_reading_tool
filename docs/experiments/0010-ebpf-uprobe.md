# 0010 eBPF（uprobe）で止めずに記録し、コアダンプで瞬間を見る

- 関係する Issue: #96（#6 と #5 にも関係する）
- 状態: 実機で試した（2026-12-12）。採るかどうかと、要件と判断の記録の変更は、[提案](#提案)に書いた（この記録では決めていない）
- 試した環境: クラウドの作業環境の Linux の VM（Firecracker、カーネル 6.18.44、Ubuntu 24.04、x86_64、4 CPU、メモリ 15GB）。Kubernetes v1.36.0（コミット `ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）を Go 1.26.2 でビルドした。`-N -l` のビルドは [0005](0005-breakpoint-lease.md) と同じもの、通常のビルドは kube-controller-manager だけ。etcd v3.6.8、cilium/ebpf v0.22.0、clang 18.1.3、llvm-dwarfdump 18、gdb 15.1、Delve v1.27.2、rr 5.7.0。クラスタは 0005 と同じく、etcd と kube-apiserver を 127.0.0.1 で動かし、Node を [selfsim](../../experiments/node-sim/selfsim/) で1台模擬した。手順とデータは [experiments/ebpf-uprobe](../../experiments/ebpf-uprobe/)。

0005 で、Delve で止めるとリースが切れることが分かり、案C（止めるのを1つに絞る）をデフォルトに、案B（リースの期間を延ばす）を設定で選べるようにした。どちらも、止めるという前提の上での手当てで、1台でも複数台でも同じように動かすことはできない。そこで、止めずに記録する方式（uprobe）と、ある瞬間の状態を後から見る方式（コアダンプ）を組み合わせて試した。

## 比べる基準

- リース: 記録を付けたまま、kube-controller-manager が1台のときと2台のときに、リースの所有者が替わらず、プロセスが終わらないか。
- 読めるもの: 関数の入口と戻り、引数、構造体の中身、呼び出し元。`-N -l` のビルドと通常のビルドの両方で。
- 負荷: 1回あたりの時間、付ける範囲を広げたときの遅れ。[0004](0004-tracing-overhead.md) の測り方に合わせ、送信から Pod 3つの割り当て（binding の3回目）までの時間で比べる。
- 動いている最中に記録を足して、同じデータを送り直せるか。
- Go の ABI の揺れへの強さ: インライン化、最適化で消える値、Go のバージョンの違い。
- 瞬間を見る: コアダンプで止まる時間、全部のプロセスを同じ瞬間にそろえられるか、`dlv core` で値を読めるか。

## 作ったもの

[uprobe-rec](../../experiments/ebpf-uprobe/uprobe-rec/) は、関数の入口と RET 命令の位置に uprobe を付けて、イベントを ring buffer で受け取る道具。

- 入口で、引数のレジスタから構造体のフィールドを読む。フィールドの位置（オフセット）は、対象のバイナリの DWARF の型から引く。ポインタのフィールドは自動でたどり、4回まで。
- 入口で、`bpf_get_stack` でユーザーのスタックを取り、`.gopclntab` で関数名と行に直す。
- 戻りは uretprobe を使わず、`go tool objdump` で探した RET 命令の位置に uprobe を付ける。

下調べでは bpftrace（0.20.2、Ubuntu のパッケージ）で始めたが、`記号+オフセット` のオフセットを無視して入口に16回付けてしまい、アドレスで指定すると `--unsafe` を付けても "Can't check if uprobe is in proper place" で断られたので、cilium/ebpf に切り替えた。

## 結果

値は [summarize.py](../../experiments/ebpf-uprobe/summarize.py) で `results/` から作り直せる。

### 入口と戻り

`syncDeployment` の入口と、RET 命令の位置（7か所）に付けて、Deployment を送った。

| ビルド | 戻りの取り方 | 入口 | 戻り | 結果 |
| --- | --- | --- | --- | --- |
| `-N -l` | RET の位置 | 33 | 33 | 入口と戻りがそろった（`results/nl-entry-ret`） |
| 通常 | RET の位置 | 35 | 35 | 入口と戻りがそろった（`results/opt-entry-ret`） |
| 通常 | uretprobe | 1 | 0 | Deployment を3つ送ったところで kube-controller-manager が落ちた（`results/opt-uretprobe`） |

uretprobe で落ちたときは `SIGILL: illegal instruction`、`PC=0x7fffffffe00d`、`unknown pc` だった。uretprobe が戻りアドレスを書き換えた先（uprobe のトランポリン）を Go のランタイムが知らないためと考えている（推測）。RET の位置に付ければ、戻る瞬間は取れる。

### 構造体の中身

DWARF の型から位置を引いて、入口で読んだ（`results/nl-fields`、`results/nl-fields-deep`、`results/opt-fields`）。

- `getReplicaSetsForDeployment` の `d`（*Deployment）から、名前、resourceVersion、generation、replicas（*int32 を2回たどる）、`Spec.Template.Spec.Containers[0].Image`（2回たどる）、observedGeneration。読めなかったものは 0。
- `rolloutRolling` の `rsList`（[]*ReplicaSet）から、`[0].ObjectMeta.Name`、`[0].Spec.Replicas`、`[0].ObjectMeta.OwnerReferences[0].Kind`（3回たどる）、`[0].Status.ReadyReplicas`。Deployment を送った直後の1回目はリストが空なので読めない（`読めない段 0`）。2回目からは `Deployment` などの正しい値が読めた。
- 通常のビルドでも、同じ道筋で名前、replicas、イメージ、ReplicaSet の名前と所有者の種類が読めた。読めなかった4つは、2つの Deployment の1回目の空のリストの分。

### 負荷

**1回あたり。** `bench` で、何もしない関数を繰り返し呼び、1秒ごとに1回あたりの時間を出した（`results/cost-bench`）。

| 条件 | 1回あたり |
| --- | --- |
| 付けていない | 1.9 ナノ秒 |
| 入口に付けた | 約43マイクロ秒（中央値 43,050 ナノ秒） |
| 入口でフィールドを3つ読む | 入口だけと見分けがつかない |
| 入口でスタックを取る | 入口だけと見分けがつかない |

1回あたりの時間のほとんどは、uprobe のトラップ（カーネルへの出入り）の分で、中で何を読むかではほとんど変わらなかった。43マイクロ秒は、この VM での値で、Mac（OrbStack）では測っていない。

**範囲を広げたとき。** kube-controller-manager（`-N -l`）に、パッケージごとにすべての関数の入口に付けて、Deployment を5回送った（`results/cost-scale`）。

| 付けた範囲 | 付けた数 | 付けるのにかかった時間 | 当たった回数 | CPU（25秒） | 送信から binding の3回目まで |
| --- | --- | --- | --- | --- | --- |
| なし | 0 | なし | なし | 0.40 秒 | 0.22〜0.23 秒 |
| deployment のパッケージ | 71 | 0.24 秒 | 951（40秒） | 0.43 秒 | 0.22〜0.23 秒 |
| client-go の cache | 501 | 0.44 秒 | 24,496 | 1.17 秒 | 0.22〜0.23 秒 |
| apimachinery の runtime | 318 | 0.40 秒 | 8,181 | 1.08 秒 | 0.22〜0.23 秒 |
| pkg/controller の全部 | 3,970 | 16.3 秒 | 27,387（70秒） | 測れていない | 0.22〜0.23 秒 |

送信から binding までの時間は、どの範囲でも変わらなかった。CPU は当たった回数に応じて増える。付ける数が多いと付けるのに時間がかかり、3,970本で16秒、同じバイナリを動かす2つのプロセスに572本で20.5秒だった（1つなら1.3秒）。

### 動いている最中に記録を足す

記録Aで `syncDeployment` のキーを記録しながら Deployment `replay` を送り、送ったあとで記録B（`rolloutRolling` のフィールド）を足して、同じ名前で送り直した（`results/live-add`）。

- 記録Bは89ミリ秒で付いた。kube-controller-manager は止めず、起動し直してもいない。
- 送信から binding までは、1回目も2回目も0.23秒。
- 記録Bには2回目の送信の分だけが入り、ReplicaSet の名前（`replay-79fcd86f98`）と replicas（3）が読めた。記録Aは止めずに15回の入口を記録し続けた。

### 呼び出し元

入口で、フレームポインタをたどってスタックを取った（`results/lease-1/rec-stack.jsonl`、`results/opt-stack`、`results/stack-move`）。

- `rolloutRolling` の入口で、`syncDeployment`（deployment_controller.go:676）から `runtime.goexit` まで、関数名とファイルと行が取れた。入口ではまだ呼び出し元のフレームポインタが積まれていないので、直接の呼び出し元は [RSP] の戻りアドレスから補った。
- goroutine のスタックの移動: 2000個の goroutine が、それぞれ小さいスタックから呼び出しを40回重ねてから記録した関数を呼ぶようにした（潜るたびにスタックが伸びて移動する）。2000件すべてで43 フレームが取れ、失敗は 0。
- 通常のビルドでは、インライン化された関数はスタックに出ない。例えば `wait.UntilWithContext` は `Run.func2` に埋め込まれていて、関数名は外側の `Run.func2`、行は内側の backoff.go:172 になった。インライン化されたフレームを展開するには、`.gopclntab` のインラインの表も読む必要がある（まだ作っていない）。

### リース

記録を付けたまま、2秒ごとに Deployment を送り続けた（`results/lease-1`、`results/lease-2`）。付けたのは、deployment のパッケージと client-go の cache のすべての関数（572本）と、`rolloutRolling` のスタックとフィールド。

| kube-controller-manager | 送った回数 | 返らなかった | 送信から binding まで（最大） | プロセス | リースの所有者 | 記録した入口 |
| --- | --- | --- | --- | --- | --- | --- |
| 1台 | 73（170秒） | 0 | 0.24 秒 | 終わらなかった | 替わらなかった（交代 0） | 319,826 |
| 2台 | 72 | 0 | 0.24 秒 | 2台とも終わらなかった | 替わらなかった（交代 0） | 316,623 |

2台のときは同じバイナリなので、1回付ければ両方のプロセスに付いた。

### Go の ABI の揺れ

Go の内部の呼び出し規約（ABIInternal）は、バージョンごとに変わりうる。uprobe-rec では、引数のレジスタも構造体の位置も、決め打ちにせず、毎回そのバイナリの DWARF から引くようにした。それで追えるかを3つの点で確かめた。

**Go のバージョンの違い。** `bench` に、引数の並びが混ざった関数 `mixed(n int, s string, it *item)` を足し、Go 1.24.13、1.26.2、1.27.4 でビルドした。同じ定義（`it` の `Name` と `Gen` を読む）を3つに当てた（`results/go-versions`、`vers.sh`）。

| Go | DWARF から引いた `it` のレジスタ | `runtime.g` の `goid` の位置 | 記録した回数 | 値の食い違い |
| --- | --- | --- | --- | --- |
| 1.24.13 | RDI | 160 | 195 | 0 |
| 1.26.2 | RDI | 152 | 195 | 0 |
| 1.27.4 | RDI | 152 | 195 | 0 |

食い違いは、`Name` が `mixed-<Gen>` になっていない回数。3つのバージョンとも、引数のレジスタは同じだった。一方で、ランタイムの構造体の位置はバージョンで変わっていた（`goid` が 160 から 152 へ）。決め打ちにしていたら、ここで壊れていた。

**インライン化。** 通常のビルドの kube-controller-manager では、インライン化された箇所が 174,705 ある（`llvm-dwarfdump --statistics`）。`syncDeployment` の中の `deployment.DeepCopy()`（deployment_controller.go:614）もインライン化されている（`results/opt-inline`）。

| 付けたところ | 当たった回数 |
| --- | --- |
| `(*Deployment).DeepCopy` の本体の入口 | 0 |
| `syncDeployment` の入口 | 21 |
| DWARF の `DW_TAG_inlined_subroutine` が示す、埋め込まれた位置（`syncDeployment`+0x4b9） | 18 |

本体の入口に付けると、インライン化された呼び出しは取れない。DWARF が示す埋め込まれた位置に付ければ取れた。入口の21回と18回の差の3回は、Deployment を消したあとの呼び出しで、614行より前で返る。

**最適化で消える値。** 変数の位置が書かれている範囲を比べた（`results/dwarf-coverage`）。

| ビルド | 変数 | 引数 | ローカル変数 |
| --- | --- | --- | --- |
| `-N -l` | 99.8% | 99.9% | 99.8% |
| 通常 | 75.4% | 87.9% | 65.1% |

値は、関数の範囲のうち位置が書かれている範囲の割合（llvm-dwarfdump の `#bytes in parent scope covered by DW_AT_location`）。`rolloutRolling` で、位置が書かれている変数の数（戻り値を除く）は次のとおり。

| ビルド | 入口 | 途中 | 7つの RET |
| --- | --- | --- | --- |
| `-N -l` | 11/11 | 11/11 | すべて 11/11 |
| 通常 | 5/17 | 10/17 | 8〜10/17 |

通常のビルドでは、入口で読めるのは引数だけで、ローカル変数は途中から読める。戻り値（`~r0`）は、どの RET の位置でも位置が書かれていなかった。戻り値を読むには、ABI の規約（結果は RAX から順に入る）に頼ることになる。

### コアダンプ

gcore で、Deployment を送り続けながらコアダンプを取った（`results/core-kcm`、`results/core-all`）。

| 取り方 | 止まった時間 | 送信 | リース |
| --- | --- | --- | --- |
| kube-controller-manager だけ（通常のビルド）、3回 | 0.38〜0.39 秒 | 26回、返らなかった 0、最大 0.23 秒 | 交代 0 |
| 全部（etcd、kube-apiserver、kube-controller-manager、kube-scheduler、selfsim）を止めずに同時に、1回 | プロセスごとに 0.41〜3.45 秒 | 下の2回と合わせて 29回、返らなかった 0、最大 2.31 秒 | 交代 0 |
| 全部を1回の kill で SIGSTOP し、止めたまま取って SIGCONT、2回 | 全体で 0.69 秒と 0.74 秒 | （上の行と合わせて） | 交代 0 |

- SIGSTOP で止めたときは、5つのプロセスに送る kill にかかった時間が 1.3〜1.7 ミリ秒だった。gcore のあとも5つとも止まったまま（状態 `T`）で、SIGCONT までのあいだクラスタ全体が同じ瞬間で止まっていた。
- 止めずに同時に取ると、`-N -l` のバイナリは1つ3秒ほどかかった。最大の 2.31 秒の送信（記録を始めて12秒目）は、この取り方のあいだにかかった1回。SIGSTOP でまとめて止めた2回の前後の送信は、どれも 0.23 秒以下だった。gcore が対象を止めるのは、取り始めてからなので、そろう瞬間も保証されない。
- コアダンプの大きさ（ディスクの上）は、kube-apiserver が約300MB、kube-controller-manager が約95MB、etcd が約60MB。
- `dlv core` で、通常のビルドの kube-controller-manager のコアダンプを開いた（`results/core-dlv`）。2.6秒で開け、`(*DeploymentController).Run` の goroutine を見つけて、`workers = 5` や、ワークキューの中身（空）を読めた。

### rr（参考）

rr 5.7.0 は、この VM では動かなかった（`results/rr`）。CPU の種類を知らず（`Intel CPU type 0xa06d0 unknown`）、種類を指定しても、ハードウェアの性能カウンタを開けなかった（`Unable to open performance counter`）。この VM にはハードウェアの性能カウンタ（cpu の PMU）が出ていない。Apple Silicon の上の Linux で rr が使えるかは確かめていない。

## 見立てと照らした結果

| #96 の見立て | 結果 |
| --- | --- |
| uprobe は処理を止めないので、リースは切れない | 1台でも2台でも、リースの所有者は替わらず、送信の時間も変わらなかった（確かめた） |
| 関数の入口と引数を記録するだけなら、いまの観測点と相性がよい | 入口、引数、構造体の中身（3階層まで）、呼び出し元が読めた（確かめた） |
| uretprobe は Go で落ちる | 落ちた。RET 命令の位置に付ければ戻る瞬間は取れる（確かめた） |
| 引数の読み出しは、レジスタ渡しの規約と Go のバージョンに左右される | DWARF から引けば、バージョンが違っても読めた。ただし、通常のビルドでは値の4分の1ほどに位置がなく、インライン化された関数は埋め込まれた位置に付け直す必要がある（確かめた） |

## 確かめていないこと

- Mac（OrbStack、Apple Silicon）で動くか。0004 の案B の見込みでは、Rosetta で動かす x86 のバイナリに uprobe を付けるのは難しい。arm64 でビルドしたバイナリなら、同じく DWARF から arm64 のレジスタを引けば動く見込み（推測）。
- etcd と kube-apiserver に付けたときの負荷。
- 付ける数が多いときに、付けるのを速くする方法（カーネル 6.6 からの uprobe_multi など。推測）。
- インライン化されたフレームを展開したスタック。
- 1回あたり43マイクロ秒が、ほかの環境でどうなるか。

## 提案

この記録では決めず、提案として書く。判断の記録と要件は、このPRでは変えていない。

- **止めずに記録する方式を、追跡の主な方式にする。** 要件の「実装の前に確かめること」の追跡の方式と、0004 の案C（自作の eBPF）を、この結果で選ぶ。Delve のブレークポイントは「止めて中を覗く」ときだけに使う。要件の変更になる。
- **0005 の案C と案B は、Delve で止めるあいだのつなぎと書き直す。** 止めずに記録する方式では、リースの手当ては要らない。
- **瞬間を見る機能は、全部のプロセスを SIGSTOP でまとめて止めて、コアダンプを取り、`dlv core` で読む形にする。** この VM では、クラスタ全体を0.7秒止めるだけで、リースは切れなかった。
- **記録の定義には、レジスタも位置も書かない。** 関数名と、引数の名前からの道筋だけを書き、レジスタと位置は毎回そのバイナリの DWARF から引く。インライン化された関数は、DWARF の埋め込まれた位置にも付ける。通常のビルドで位置のない値は「読めない」と表示する。
