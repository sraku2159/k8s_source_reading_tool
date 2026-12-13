# overhead-e2e（Issue #396）

追跡の重さの測定（`usecase.OverheadMeter`）を、本物の kube-apiserver に対して、記録のユースケース（`usecase.Tracing`）とトレースの保存（`tracestore/file`）ごと通して流す。追跡の方式だけ偽物（ステップを出さない）にしているので、追跡ありとなしの差は0のまわりに出るのが正しい。確かめたいのは、デフォルトの15組が記録の上限の時間（`DefaultMaxDuration`、2分）や静かな時間で途中で切れないことと、保存したトレースに組ごとの値が入ること。

## 使い方

クラスタは `experiments/watch-settle/up.sh` と同じもの（`$EXP` に通常ビルドのバイナリと `secrets/`）。

```sh
EXP=/home/claude/exp396 ../watch-settle/up.sh
go run -tags experiment ./experiments/overhead-e2e -kubeconfig $EXP/secrets/kubeconfig -runs 15 -out <トレースの保存先>
../watch-settle/up.sh down
```

## results/

- `run15-before.txt`: 直す前。追跡ありの途中で記録が上限の時間（2分）で終わり（reason max-duration）、6分31秒かけて重さを入れる段で失敗した。トレースは残らなかった。
- `run15-held.txt`: 測定が始めた記録を `Tracing.StartHeld`（静かな時間と上限の時間では終えない）にしたあと。6分31秒で最後まで通り、記録は測定が止めた（reason requested）。組ごとの差の中央値は 0.6ms、中央値の95%範囲は −4.1〜3.9ms で0を含む（追跡は偽物なので差がないのが正しい）。

1組（作成と削除、どちらも落ち着くまで待つ）はおよそ13秒かかり、15組の測定は全体で6分半ほどかかる。
