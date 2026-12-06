# etcd をデバッガで追える形でビルドする実験

[0008 etcd をデバッガで追える形でビルドする](../../docs/experiments/0008-etcd-debug-build.md)で使ったスクリプトと手順です。結果と選んだ案は 0008 に書いています。このディレクトリはシェルスクリプトだけで、リポジトリ直下の Go のモジュールとは関係しません。

## 用意するもの

- mise と Go（Delve のビルドに使う）。etcd のビルドに使う Go は、etcd のソースの `.go-version` の版を `GOTOOLCHAIN` で自動取得する（`env.sh`）。
- `bc`、`git`、`curl`、`realpath`（GNU coreutils）。
- ptrace が使える Linux（Delve が etcd のプロセスを起動して止めるため）。
- etcd のソース。リポジトリの外に置く。置き場所は `KAIDOKU_SRC`（既定は `~/src/kaidoku`）で変えられる。

```sh
export KAIDOKU_SRC=~/src/kaidoku
git clone --depth 1 --branch v3.6.8 https://github.com/etcd-io/etcd.git $KAIDOKU_SRC/etcd-v3.6.8   # Kubernetes v1.36.0 の参照先
git clone --depth 1 --branch v3.7.0 https://github.com/etcd-io/etcd.git $KAIDOKU_SRC/etcd-v3.7.0   # Kubernetes v1.37.0 の参照先
./install-tools.sh   # Delve v1.25.2、v1.26.3、v1.27.2 を $KAIDOKU_SRC/tools/bin/dlv-<版> に入れる
```

## 手順

```sh
./run-all.sh             # 2つの版について、すべての案のビルドと Delve の確認を行い、results/ に書く（30分ほど）
./rebuild-check.sh B-trimpath A-shim   # ログを1行足してビルドし直し、その行が動く etcd に入ることと、ビルドし直しの時間を確かめる（ETCD_VERSION で版を選ぶ）
```

個別に動かすときは、`ETCD_VERSION=v3.7.0 ./build-variants.sh B A-gcflags` のように版と案を渡す。ビルドは毎回ビルドキャッシュを空にする（`go clean -cache`）ので、ほかの重い作業と同時に動かさない。

## ファイル

| ファイル | 内容 |
| --- | --- |
| `env.sh` | 置き場所と版。etcd の `.go-version` から Go を決め、Go の版に合う Delve を選ぶ |
| `install-tools.sh` | Delve を版ごとに入れる |
| `build-variants.sh` | 案ごとにビルドし、時間とバイナリの大きさを `results/build-times.tsv` に追記する。ログは `results/build-<案>.log` |
| `verify-debug.sh` | Delve で etcd を起動し、`(*EtcdServer).Txn` で止めて、引数、ローカル変数、スタック、ソースコードの行を読む。`MODE=inline` で、小さな関数のブレークポイントがインライン化されても効くかを確かめる |
| `summarize-debug.sh` | `results/debug-*.txt` から確かめる項目の表 `results/debug-summary.tsv` を作る |
| `run-verify-all.sh` | 案ごとに `verify-debug.sh` を動かして表を作る |
| `run-all.sh` | すべてを順に動かす |
| `rebuild-check.sh` | ログを1行足してビルドし直し、その行が出力に出ることと、足した行を含むソースで Delve の確認が通ることを確かめる |

## 結果の見方

- `results/build-times.tsv`: 版、案、結果、ビルドの時間、`etcd` のバイナリの大きさ。`#` で始まる行はそのときのマシンと Go の版。
- `results/debug-<版>-<案>[-substitute].txt`: Delve の出力そのもの（色の制御文字は除く）。`-substitute` は Delve に substitute-path を渡した実行。
- `results/debug-summary.tsv`: 上のファイルから `summarize-debug.sh` が作る表。値は `OK` と `NG`。
- 0008 の表の値は、これらのファイルから作り直せる。`results/` に置いていない値は、0008 に「results/ に記録なし」と書いてある。
