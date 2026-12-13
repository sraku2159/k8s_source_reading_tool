# overhead-e2e（Issue #396）

追跡の重さの測定（`usecase.OverheadMeter`）を、本物の kube-apiserver に対して、記録のユースケース（`usecase.Tracing`）とトレースの保存（`tracestore/file`）ごと通して流す。`-tracer` で追跡の方式を選ぶ。記録は [docs/experiments/0022-overhead-meter-ebpf.md](../../docs/experiments/0022-overhead-meter-ebpf.md)。

- `fake`（デフォルト）: ステップを出さない偽物の追跡。追跡ありとなしの差は0のまわりに出るのが正しい。確かめたいのは、デフォルトの15組が記録の上限の時間（`DefaultMaxDuration`、2分）や静かな時間で途中で切れないことと、保存したトレースに組ごとの値が入ること。
- `ebpf`: クラスタで動いている etcd、kube-apiserver、kube-controller-manager、kube-scheduler のプロセスを `/proc` から探し、組み込みの観測の定義（`probecatalog/builtin`）と関連付けのルール（`correlationrule/builtin`）で本物の eBPF の uprobe を付ける。root で動かす。

## 使い方

クラスタは `experiments/watch-settle/up.sh` と同じもの（`$EXP` に通常ビルドのバイナリと `secrets/`）。`-tracer ebpf` のときは tracefs をマウントしておく（`mount -t tracefs nodev /sys/kernel/tracing`）。

`-samples <ファイル>` を付けると、ホストの CPU ティック（busy、steal、iowait）、load、追跡するプロセスごとの CPU ティックと RSS を500msごとに JSONL で残す。`-interleave` では組ごとの始まりと終わりの時刻もログに出るので、`slowpairs.py` で組と並べられる。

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

- `run30-ebpf-interleave.txt` と `run30-ebpf-interleave-samples.jsonl`（ebpf、`-interleave`、`-samples`）: 交互に30組。14分23秒で通った。追跡なしの中央値 24.1ms、追跡あり 30.9ms。組ごとの差の中央値は 6.5ms（25%〜75% は 2.9〜9.0ms）、中央値の95%範囲は 4.8〜8.3ms で0を含まない。

30組の交互の測定で、中央値の95%範囲は0を含まなくなった。15組の交互の測定で0を含んだのは、組の数が足りず、追跡なしの回が延びた組の影響が大きかったためとみている（推測）。まとめて流した15組の差の中央値 8.3ms、交互の30組の 6.5ms から、この環境での追跡の重さは Deployment 1つの作成で 6〜8ms 前後とみている。

### 追跡なしの回が延びた組

`python3 -I slowpairs.py results/run30-ebpf-interleave.txt results/run30-ebpf-interleave-samples.jsonl` で、組ごとに始まりから4秒のホストとプロセスの様子を並べた。

- 追跡なしが延びたのは 1組目（69.2ms）、5組目（37.3ms）、15組目（40.2ms）、18組目（33.6ms）。ほかの組の追跡なしは 19〜27ms。
- 1組目は、クラスタを起動してから最初の作成。
- 5、15、18組目は、kube-apiserver の CPU ティックが 20〜25 で、ほかの多くの組（11〜16）の1.5〜2倍だった。etcd、kube-controller-manager、kube-scheduler のティックはほかの組と同じ。
- ホストの steal（0〜3）、iowait（0〜3）、load（1未満、CPU は4つ）は、延びた組でも延びなかった組と同じだった。ホストのほかの負荷が原因ではない。
- ただし、21組目も kube-apiserver のティックが 25 だったが、追跡なしは 24.2ms で延びなかった。kube-apiserver の CPU が多いと必ず延びるわけではない。
- uprobe を外すことが原因だとはみていない。外すのは毎組の追跡ありのあとだが、延びたのは一部の組だけで、uprobe を一度も付けない偽の追跡の結果（`run15-held.txt` の14組目の追跡なし 39.3ms、15組目の追跡あり 38.4ms）でも同じくらいの延びが出ている。
- kube-apiserver がそのとき何をしていたか（GC、定期の処理など）は調べていない。

1組（作成と削除、どちらも落ち着くまで待つ）はおよそ13秒かかり、15組の測定は全体で6分半から7分かかる。

## 確かめていないこと

- 追跡なしの回が延びた組で、kube-apiserver が何をしていたか。
- 環境は Firecracker の VM の上の Linux 6.18。Mac（OrbStack）のコンテナでの値は測っていない。
- 差の大きさは、観測の定義の数と、1回の作成で通る回数で変わる。詳しく記録する関数を選んだとき（値を読む）は測っていない。
