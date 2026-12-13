# overhead-e2e（Issue #396）

追跡の重さの測定（`usecase.OverheadMeter`）を、本物の kube-apiserver に対して、記録のユースケース（`usecase.Tracing`）とトレースの保存（`tracestore/file`）ごと通して流す。`-tracer` で追跡の方式を選ぶ。

- `fake`（デフォルト）: ステップを出さない偽物の追跡。追跡ありとなしの差は0のまわりに出るのが正しい。確かめたいのは、デフォルトの15組が記録の上限の時間（`DefaultMaxDuration`、2分）や静かな時間で途中で切れないことと、保存したトレースに組ごとの値が入ること。
- `ebpf`: クラスタで動いている etcd、kube-apiserver、kube-controller-manager、kube-scheduler のプロセスを `/proc` から探し、組み込みの観測の定義（`probecatalog/builtin`）と関連付けのルール（`correlationrule/builtin`）で本物の eBPF の uprobe を付ける。root で動かす。

## 使い方

クラスタは `experiments/watch-settle/up.sh` と同じもの（`$EXP` に通常ビルドのバイナリと `secrets/`）。`-tracer ebpf` のときは tracefs をマウントしておく（`mount -t tracefs nodev /sys/kernel/tracing`）。

```sh
EXP=/home/claude/exp396 ../watch-settle/up.sh
go run -tags experiment ./experiments/overhead-e2e -kubeconfig $EXP/secrets/kubeconfig -runs 15 -out <トレースの保存先> [-tracer ebpf]
../watch-settle/up.sh down
```

## results/

- `run15-before.txt`（fake）: 直す前。追跡ありの途中で記録が上限の時間（2分）で終わり（reason max-duration）、6分31秒たって測った値をトレースに入れるところで失敗した。トレースは残らなかった。
- `run15-held.txt`（fake）: 測定が始めた記録を `Tracing.StartHeld`（静かな時間と上限の時間では終えない）にしたあと。6分31秒で最後まで通り、記録は測定が止めた（reason requested）。組ごとの差の中央値は 0.6ms、中央値の95%範囲は −4.1〜3.9ms で0を含む（追跡は偽物なので差がないのが正しい）。
- `run15-ebpf.txt`（ebpf）: 4つのコンポーネントに uprobe を付けて15組。6分42秒で通り、トレースのステップは3360件（etcd 1274、kube-apiserver 1119、kube-controller-manager 607、kube-scheduler 360）。Deployment（replicas 3）を作って落ち着くまでの時間は、追跡なしの中央値 26.4ms、追跡あり 33.2ms。組ごとの差の中央値は 8.3ms（25%〜75% は 5.2〜9.3ms）、中央値の95%範囲は 3.6〜9.3ms で0を含まない。

1組（作成と削除、どちらも落ち着くまで待つ）はおよそ13秒かかり、15組の測定は全体で6分半から7分かかる。

## 確かめていないこと

- 測定は追跡なしの15回を先に、追跡ありの15回を後にまとめて流す。そのあいだにクラスタの状態（etcd の大きさ、キャッシュ）が変わると、差に混ざる。交互に流したときとの比較はしていない。
- 環境は Firecracker の VM の上の Linux 6.18。Mac（OrbStack）のコンテナでの値は測っていない。
- 差の大きさは、観測の定義の数と、1回の作成で通る回数で変わる。詳しく記録する関数を選んだとき（値を読む）は測っていない。
