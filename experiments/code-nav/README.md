# 定義へのジャンプ、実装と呼び出し元の一覧の実験

[0006 定義へのジャンプ、実装と呼び出し元の一覧](../../docs/experiments/0006-code-navigation.md)で使ったコードと手順です。結果と選んだ案は 0006 に書いています。このディレクトリは独立した Go のモジュールで、リポジトリ直下の `go.mod` とは関係しません。

## 用意するもの

- mise と、mise で入れた Go 1.26.11（Kubernetes v1.36.0 と v1.37.0 の go.work が `go 1.26.0`）と Go 1.27.4（gopls v0.24.0 のビルドに使う）
- Kubernetes のソース。`git clone --depth 1 --branch v1.36.0 https://github.com/kubernetes/kubernetes.git ~/src/kaidoku/kubernetes-v1.36.0`（v1.37.0 も同じ形で取る）

ソースとツールの置き場所は `env.sh` の `KAIDOKU_SRC`（既定は `~/src/kaidoku`）で変えられます。

## 手順

```sh
./install-tools.sh   # gopls v0.24.0、callgraph（x/tools v0.53.0）、scip-go を $KAIDOKU_SRC/tools/bin に入れる
go build -o ~/src/kaidoku/tools/bin/ ./cmd/...   # lspbench、scipbench、cgbench、remapq、scipdump
./run-all.sh         # すべての計測を1つずつ順に行い、results/ に書く
```

受入条件の行（定義へのジャンプ、実装の一覧、呼び出し元の一覧）を gopls で確かめるテストは、作業ツリーを渡したときだけ動きます（1回 約 20〜30秒）。

```sh
go test ./...   # 単体テスト（Kubernetes のソースは要らない）
KAIDOKU_K8S=~/src/kaidoku/kubernetes-v1.36.0 ./with-env.sh go test -C "$PWD" ./cmd/lspbench -run Acceptance -v
KAIDOKU_K8S=~/src/kaidoku/kubernetes-v1.37.0 KAIDOKU_QUERIES="$PWD/queries-v1.37.0.json" \
  ./with-env.sh go test -C "$PWD" ./cmd/lspbench -run Acceptance -v
```

`with-env.sh` は Kubernetes の作業ツリーに移ってからコマンドを動かすので、`-C` でこのディレクトリに戻しています。`go` コマンドは `-C` を最初のフラグに置いたときだけ受け付けます（`go test -count=1 -C ...` は失敗します）。`-C` は `go test` のすぐあとに置いてください。

計測は1つずつ行います。gopls、scip-go、callgraph を同時に動かすと CPU とメモリを取り合い、値が変わるためです。

## ファイル

| ファイル | 内容 |
| --- | --- |
| `queries.json` | どの案にも同じ条件で投げる問い合わせと、期待する答え（`パス:行`）。v1.36.0 の行で書いている |
| `queries-v1.37.0.json` | `remapq` で v1.37.0 の行に置き換えた問い合わせ |
| `queries-v1.38.0.json` | `remapq` で v1.38.0 の行に置き換えた問い合わせ。gopls の受入テスト（`internal/adapter/codenavigator/gopls`）で使う |
| `cmd/lspbench` | gopls を LSP（stdio）で起動し、読み込みの時間、RSS、問い合わせの応答時間と答えを測る |
| `cmd/scipbench` | SCIP の索引を読み込み、同じ問い合わせに答える。読み込みの時間とメモリ、応答時間を測る |
| `cmd/cgbench` | callgraph の出力（TSV）を読み込み、関数の呼び出し元を引く |
| `cmd/remapq` | 問い合わせの行を、別の参照先の同じ行に置き換える |
| `cmd/scipdump` | SCIP の索引から、シンボルとその関係を出す（索引の中身を確かめるため） |
| `run-gopls.sh`、`run-gopls-pair.sh`、`run-scip-go.sh`、`run-callgraph.sh` | 各案の計測。環境（版、負荷）を `results/<名前>.env.txt` に残す |
| `results/` | 計測の結果（JSON とログ） |

## 気をつけること

- mise がシェルに `GOROOT` を設定していると、PATH の go が 1.26.11 でも標準ライブラリは別の版のものを読みます。`env.sh` で `GOROOT` も 1.26.11 にそろえています。
- 直下で `./...` を指すと本体のモジュールだけになり、staging のモジュールが入りません。scip-go には go.work の全モジュールを指す `work` を渡します。
- gopls には `build.env` で `GOOS=linux`、`build.buildFlags` で `-tags=selinux,notest` を渡し、Kubernetes のバイナリのビルドとそろえています。
