# watch-settle（実験 0020、Issue #396）

追跡の負荷を測る `usecase.OverheadMeter` が watch で決める「送信から処理が落ち着くまで」の時間を、kube-apiserver の audit の時刻で測った時間（0004/0015 の測り方）と比べる。記録は [docs/experiments/0020-watch-settle.md](../../docs/experiments/0020-watch-settle.md)。

## 使い方

`experiments/breakpoint-lease/lib.sh` の場所の決まりで、`$EXP`（デフォルト `/home/claude/exp396`）に通常ビルドのバイナリ（`bin/`: etcd v3.6.8、kube-apiserver・kube-controller-manager・kube-scheduler v1.36.0、selfsim）と `secrets/` があること。

```sh
EXP=/home/claude/exp396 ./up.sh
go run -tags experiment ./experiments/watch-settle -kubeconfig $EXP/secrets/kubeconfig -pairs 15 -warm 2 -out results/runs.tsv
python3 -I analyze.py results/runs.tsv $EXP/run/audit.log > results/summary.txt
python3 -I gaps.py results/summary.txt > results/gaps.txt
./up.sh down
```

- `-warm` は慣らしの組の数（結果に残さない）。
- `audit-policy.yaml` は 0015 と同じ（Deployment の作成と Pod の binding を Metadata で）。

## results/ のファイル

- `runs.tsv`: 組の番号、名前、watch で測った時間（ミリ秒）
- `audit.log`: 走らせたときの audit（Metadata、Deployment の作成と binding。慣らしの組を含む）
- `summary.txt`: analyze.py の結果（watch と audit の時間、その差、組ごとの差）
- `gaps.txt`: gaps.py の結果（組ごとの差を、ツールが出す中央値・25〜75%・中央値の95%の幅で読んだもの）

results/ のデータは、`main.go` を今の形（`OverheadRequest` で1組ずつ測る）にする前の版で取った。前の版は1回の呼び出しで2つのオブジェクト（`watchsettle-u-<i>` と `watchsettle-t-<i>`）を受け取り、どちらも消さなかった。今の形では追跡なしのオブジェクトを測ったあとに消す。今の形ではまだ流していない。
