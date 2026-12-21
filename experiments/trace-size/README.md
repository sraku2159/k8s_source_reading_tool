# トレース1本の大きさ

[判断の記録 0029](../../docs/decisions/0029-source-edit-versions.md) の「古い版のトレースを消す決まり」で、消すまでの日数を決めるために測る。

- `go run ./experiments/trace-size synth <空のディレクトリ>`: 作ったトレース（Deployment の送信 209 ステップ、15段のスタック、7回は全フレームの値）を書いて測る。2026-12-21 に linux/amd64 で測ると、1本 1.59MB（values.jsonl 1.00MB、steps.jsonl 0.59MB）。作ったトレースなので、本物の記録の値の大きさとは違いうる。
- `go run ./experiments/trace-size measure <トレースの保存先>`: 本物のトレースを測る。Mac の作業用のディレクトリのトレースで測っていない。

関数の入口のスナップショットは1つ約 29MB（[0024](../../docs/experiments/0024-detail-cost.md)）で、コンポーネントごとに上限 2GiB。詳しく記録する関数1つで1回の送信に最大3つ取るので、トレースのファイルよりスナップショットのほうがずっと早く上限に達する。
