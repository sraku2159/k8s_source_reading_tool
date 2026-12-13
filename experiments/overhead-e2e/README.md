# overhead-e2e（Issue #396）

追跡の重さの測定（`usecase.OverheadMeter`）を、本物の kube-apiserver に対して、記録のユースケース（`usecase.Tracing`）とトレースの保存（`tracestore/file`）ごと通して流す。`-tracer` で追跡の方式を選ぶ。

- `fake`（デフォルト）: ステップを出さない偽物の追跡。追跡ありとなしの差は0のまわりに出るのが正しい。確かめたいのは、デフォルトの15組が記録の上限の時間（`DefaultMaxDuration`、2分）や静かな時間で途中で切れないことと、保存したトレースに組ごとの値が入ること。
- `ebpf`: クラスタで動いている etcd、kube-apiserver、kube-controller-manager、kube-scheduler のプロセスを `/proc` から探し、組み込みの観測の定義（`probecatalog/builtin`）と関連付けのルール（`correlationrule/builtin`）で本物の eBPF の uprobe を付ける。root で動かす。

## 使い方

クラスタは `experiments/watch-settle/up.sh` と同じもの（`$EXP` に通常ビルドのバイナリと `secrets/`）。`-tracer ebpf` のときは tracefs をマウントしておく（`mount -t tracefs nodev /sys/kernel/tracing`）。

`-interleave` を付けると、1組ずつ測定を始め直し（追跡なし1回、記録を始めて追跡あり1回、止める）、追跡なしと追跡ありを交互に流す。組ごとに別のトレースになる。

```sh
EXP=/home/claude/exp396 ../watch-settle/up.sh
go run -tags experiment ./experiments/overhead-e2e -kubeconfig $EXP/secrets/kubeconfig -runs 15 -out <トレースの保存先> [-tracer ebpf] [-interleave]
../watch-settle/up.sh down
```

## results/

- `run15-before.txt`（fake）: 直す前。追跡ありの途中で記録が上限の時間（2分）で終わり（reason max-duration）、6分31秒たって測った値をトレースに入れるところで失敗した。トレースは残らなかった。
- `run15-held.txt`（fake）: 測定が始めた記録を `Tracing.StartHeld`（静かな時間と上限の時間では終えない）にしたあと。6分31秒で最後まで通り、記録は測定が止めた（reason requested）。組ごとの差の中央値は 0.6ms、中央値の95%範囲は −4.1〜3.9ms で0を含む（追跡は偽物なので差がないのが正しい）。
- `run15-ebpf.txt`（ebpf）: 4つのコンポーネントに uprobe を付けて15組。6分42秒で通った。保存したトレースの steps.jsonl を数えるとステップは3360件（etcd 1274、kube-apiserver 1119、kube-controller-manager 607、kube-scheduler 360）だった（トレースは results/ に記録なし）。Deployment（replicas 3）を作って落ち着くまでの時間は、追跡なしの中央値 26.4ms、追跡あり 33.2ms。組ごとの差の中央値は 8.3ms（25%〜75% は 5.2〜9.3ms）、中央値の95%範囲は 3.6〜9.3ms で0を含まない。
- `run15-ebpf-interleave.txt`（ebpf、`-interleave`）: 同じ4つのコンポーネントで、追跡なしと追跡ありを交互に15組。7分17秒で通った。追跡なしの中央値 26.8ms、追跡あり 32.9ms。組ごとの差の中央値は 6.8ms（25%〜75% は 1.0〜8.7ms）、中央値の95%範囲は −1.2〜8.8ms で0を含む。

まとめて流したときと交互に流したときで、追跡なしの中央値（26.4ms と 26.8ms）と追跡ありの中央値（33.2ms と 32.9ms）はどちらも 0.4ms 以内でそろった。これは、まとめて流したときの差に、追跡なしと追跡ありのあいだのクラスタの変化が大きくは混ざっていない根拠になる。

一方で、交互に流したときの組ごとの差は −13.4〜17.4ms とばらつき、差が負になった組が4つあった（5、9、13、14組目。5と13組目は追跡なしが 40ms を超えた）。そのため中央値の95%範囲は0を含み、交互に流した15組だけでは追跡の重さがあるとは言い切れない。まとめて流したときの約7ms の差が追跡の重さだというのは、両側の中央値がそろったことからの推測で、交互に流したデータでは確かめきれていない。追跡なしの回が延びた理由も確かめていない（前の組で uprobe を外した直後に流れることが関係するかもしれない、という推測）。

1組（作成と削除、どちらも落ち着くまで待つ）はおよそ13秒かかり、15組の測定は全体で6分半から7分かかる。

## 確かめていないこと

- 交互に流したときに追跡なしの回が延びた理由。
- 組の数を増やしたとき（30組以上）に、交互に流しても中央値の95%範囲が0を含まなくなるか。
- 環境は Firecracker の VM の上の Linux 6.18。Mac（OrbStack）のコンテナでの値は測っていない。
- 差の大きさは、観測の定義の数と、1回の作成で通る回数で変わる。詳しく記録する関数を選んだとき（値を読む）は測っていない。
