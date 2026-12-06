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

0008 の値を作り直す順序は、`ETCD_VERSION=v3.6.8 ./time-builds.sh 3`、`./run-all.sh`、`ETCD_VERSION=v3.6.8 ./rebuild-check.sh B-trimpath A-shim`、`ETCD_VERSION=v3.7.0 ./rebuild-check.sh B-trimpath A-gcflags`、`ETCD_VERSION=v3.6.8 ./build-variants.sh B-trimpath && ETCD_VERSION=v3.6.8 ./mutation-check.sh B-trimpath`。`rebuild-check.sh` は案のバイナリをログ入りのソースでビルドし直すので、そのあとに通常の確認をするときは `build-variants.sh` でビルドし直す。`BUILD_TSV=<ファイル>` で、ビルドの時間の追記先を変えられる（`/dev/null` で記録しない）。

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
| `time-builds.sh` | ビルドの時間を案ごとに3回測る（`results/build-times-repeat.tsv`）。build.sh の案は3つのバイナリ、案B と plain は etcd だけをビルドするので、同じ種類同士で比べる |
| `mutation-check.sh` | 手元のソースの先頭に5行足して行をずらし、同じバイナリで確認を動かす。行のずれを `src`、`frame1`、`frame3` が検出できる（NG になる）ことの確かめ |
| `rebuild-check.sh` | ログを1行足してビルドし直し、その行が出力に出ることと、足した行を含むソースで Delve の確認が通ることを確かめる |

## 結果の見方

- `results/build-times.tsv`: 版、案、結果、ビルドの時間、`etcd` のバイナリの大きさ。`#` で始まる行はそのときのマシンと Go の版。
- `results/debug-<版>-<案>[-substitute].txt`: Delve の出力そのもの（色の制御文字は除く）。`-substitute` は Delve に substitute-path を渡した実行。
- `results/debug-summary.tsv`: 上のファイルから `summarize-debug.sh` が作る表。値は `OK` と `NG`。
- 0008 の表の値は、これらのファイルから作り直せる。`results/` に置いていない値は、0008 に「results/ に記録なし」と書いてある。
