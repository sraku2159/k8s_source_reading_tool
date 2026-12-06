# Node の模擬の実験

[docs/experiments/0001-node-simulation.md](../../docs/experiments/0001-node-simulation.md) の「実機で試す手順」を、スクリプトにしたものです。結果と比べた内容はそのドキュメントに書きます。

## 前提

- Mac に OrbStack が入っている。実験用のマシンは `kaidoku-exp`（Ubuntu、arm64）。後の実験（#3〜#6）でも使い回す。
- OrbStack のマシンからは Mac のホームが同じパスで見えるので、スクリプトはこのリポジトリのパスのまま実行する。
- クラスタの待ち受けは localhost だけにする（`API_BIND_ADDR=127.0.0.1`）。証明書と kubeconfig はマシンの中の `~/node-sim/runs/<案>-<回>/certs` に作り、リポジトリには入れない。

## ファイル

| ファイル | 役割 |
| --- | --- |
| `00-setup-machine.sh` | パッケージと mise を入れ、Kubernetes v1.36.0 のソースを `~/kubernetes` に取得し、`.go-version` の Go で `make WHAT=cmd/<名前> DBG=1` を実行する |
| `10-prepare-cases.sh` | KWOK のバイナリと Stage の定義、selfsim のビルド、containerd と iptables の導入を行う |
| `lib.sh` | 共通の変数と関数。コントロールプレーンの起動（`hack/local-up-cluster.sh` を `START_MODE=nokubelet,nokubeproxy` で実行）と停止 |
| `run-case.sh` | 1つの案を1回試す。Node の準備の時間を測り、`full` を付けたときは Deployment の送信から集計まで行う |
| `run-all.sh` | すべての案を順に試す |
| `summarize.sh` | full の回の監査ログを、模擬の処理と送信したデータに分けて集計する |
| `extract-evidence.sh` | 記録に書いた値の裏付け（Node の準備にかかる時間、送信と binding の時刻、模擬の処理の Pod への書き込み、kube-controller-manager のログの抜き出し）を `results/` に書き出す |
| `results/` | 2026-12-06 に試した結果。`result.txt`、`readiness-breakdown.tsv`、`audit-summary.txt`（summarize.sh の出力）、`readiness.tsv`、`send-and-bindings.tsv`、`simulator-pod-writes.tsv`、`build-times.txt` など。証明書と、ログの全体は含めない |
| `selfsim/` | Node と Lease を自前で更新する案の試作（client-go） |

## 実行

```bash
M=kaidoku-exp
D=$PWD/experiments/node-sim
# 作業ディレクトリをマシンのホームにする。Mac のパスのままだと、mise が Mac の
# ~/.config/mise/config.toml を拾って失敗する。
W="/home/$(whoami)"
orb create -a arm64 ubuntu "$M"
orb -m "$M" -w "$W" bash "$D/00-setup-machine.sh"
orb -m "$M" -w "$W" bash "$D/10-prepare-cases.sh"
orb -m "$M" -w "$W" bash -c "setsid nohup bash $D/run-all.sh > ~/node-sim/run-all.log 2>&1 < /dev/null &"
```

`CASES="self kubelet"` や `TRIALS=0`（full の回だけ）で、試す案と回数を絞れる。

結果は、マシンの中の `~/node-sim/runs/<案>-<回>/` に残る。

- `result.txt`: Node の準備にかかった時間、Node の taint と Ready、Pod の数、RSS など
- `readiness-breakdown.tsv`: Node の作成から probe の Pod の binding までの書き込み（監査ログ）
- `audit-summary.txt`: `summarize.sh` の出力。送信から4つ目の Pod の割り当てまでの書き込みの件数（userAgent、動詞、リソース、サブリソースごと）、送信したデータに関係する書き込み、Node と Lease へのリクエスト、binding の POST の時刻。`bash summarize.sh <案>-full` で集計し直せる
- `logs/`: 各コンポーネントのログと監査ログ

終わったら `orb stop kaidoku-exp` でマシンを止める。
