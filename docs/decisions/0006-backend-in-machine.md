# 0006 マシンの中のバックエンドの入れ方

- 状態: 相談中
- 関係する Issue: #98、#26

## 決めること

1. 実行環境のマシンの中で動かすバックエンド（kaidoku-dev）を、どこでビルドし、どうマシンに置くか。Mac でクロスビルドしたバイナリを置くか、マシンの中でビルドするか（#98 の「完了の条件」）。

## 前提と制約

- バックエンドは実行環境の Linux マシンの中で動かし、Mac には UI のポートだけを出す（[0001 の「決めたこと」の5](0001-tech-stack.md#決めたこと)）。Mac の側の `usecase.Provisioner` が、マシンの作成、ツールの導入、`BackendSpec.Start` の実行、UI のアドレスの取得を行う（[0002](0002-provisioning-and-cluster.md)）。
- 要件の「[クラスタの起動と設定](../requirements.md#クラスタの起動と設定)」は、用意する内容を1つの定義にまとめ、どの実行環境でも同じ定義を使い回すことを求める。実行環境の追加（KubeVirt、コンテナ、クラウドの VM など）は拡張の一覧にある（[実装方針](../requirements.md#実装方針)）。
- 受入条件は「OrbStack の Linux マシンを削除し、同じ定義から作り直す」と前と同じ構成で起動することを求める（[クラスタの起動と設定の受入条件](../requirements.md#クラスタの起動と設定の受入条件)）。
- バックエンドは UI（ui/ の vite build の出力）を Go のバイナリに埋め込む（[0001 の「決めたこと」の2](0001-tech-stack.md#決めたこと)、`internal/adapter/httpapi/web`）。バックエンドのビルドには Go（mise.toml の 1.27.4）と、UI のビルドに Node.js（mise.toml の 26.13.1）と `npm ci` が要る。
- バックエンドは cgo を使わずにビルドできる。2026-12-12 の main（e549cdf）で、`CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./cmd/kaidoku-dev` と `GOOS=darwin GOARCH=arm64` がどちらも通り、Linux 用のバイナリは約 36 MB だった（Linux の amd64 のコンテナからのクロスビルドで確かめた。Mac からのビルドは試していない）。
- `port.Environment` にはファイルを置く操作がない。`Exec` の `Command.Stdin` で標準入力を渡せ、契約テスト（`internal/core/contract/environment.go` の ExecEnvDirStdin）が確かめている。
- マシンの土台（setup.sh）は ca-certificates、curl、git、make と mise だけを入れ、C コンパイラや Node.js は入れない。入れるものを増やすと Create が遅くなり、契約テストの時間の上限（2分）に近づく（#26）。
- OrbStack のマシンからは、Mac のファイルが Mac と同じパス（例: `/Users/foo`）で見える（[File sharing](https://docs.orbstack.dev/machines/file-sharing)）。`orb push -m <マシン> <ファイル> <宛先>` で Mac のファイルをマシンに写せる（[File transfer](https://docs.orbstack.dev/machines/commands#file-transfer)）。どちらも OrbStack に固有で、ほかの実行環境にはない。
- リポジトリは private で、マシンの中から GitHub の clone をするには認証情報が要る。
- Apple Silicon の Mac も OrbStack の Linux マシンも arm64 で同じ（[0006 の実験](../experiments/0006-code-navigation.md)）。マシンを amd64 で作る場合は GOARCH をそろえる必要がある。
- 実行環境として、要件はコンテナも拡張の一覧に挙げる（[実装方針](../requirements.md#実装方針)）。いま決まっていて #26 で実装した実行環境は OrbStack の Linux マシン（VM）で、受入条件もそれを名指しする（[0001 の「決めたこと」の5](0001-tech-stack.md#決めたこと)）。2026-12-12 に本人から「コンテナで動かす予定ではある」と聞いた。
- コンテナの中で Delve を使うには、Delve の FAQ は Docker に `--security-opt=seccomp:unconfined` を渡すとしている（[Delve FAQ](https://github.com/go-delve/delve/blob/master/Documentation/faq.md)）。コンテナの実行環境では、権限の設定が用意の定義の一部になる。
- Mac の側で動く起動のコマンドと、マシンの中のバックエンドは、同じリポジトリの同じバイナリの別のサブコマンドとして持つ想定（下の「どちらの案でも同じ部分」）。

## 案

### 案A: Mac でクロスビルドしたバイナリを、Exec の標準入力でマシンに置く

- 内容:
  - Mac で `mise run build` のあとに Linux 用のバイナリを作る mise のタスクを足す（例: `mise run build:backend`。`GOOS=linux GOARCH=<マシンの arch> CGO_ENABLED=0 go build -o dist/kaidoku-dev-linux-<arch> ./cmd/kaidoku-dev`）。
  - Mac の起動のコマンドは、そのバイナリのパス（既定は自分の隣の `kaidoku-dev-linux-<arch>`、フラグで上書き）を受け取る。マシンの `uname -m` と合うかを確かめ、`Environment.Exec` に `install -m 0755 /dev/stdin <マシンの中のパス>` を、標準入力にバイナリを渡して実行する。中身のハッシュが同じなら写さない。
  - `BackendSpec.Start` は `mise exec -- <マシンの中のパス> serve --detach ...` になる。
- 要件を満たすか:
  - `Exec` と `Stdin` だけを使うので、どの実行環境でも同じ手順になる。OrbStack の共有パスや `orb push` に頼らない。
  - マシンに Node.js、npm の依存、リポジトリのソースが要らない。setup.sh を増やさずに済み、作り直しも同じ手順になる。
  - Mac の起動のコマンドとマシンのバックエンドが同じコミットからできるので、両者の版がずれない。
- 実装と保守の手間:
  - 小さい。mise のタスク1つと、写す手順（数十行）とその単体テスト。
  - Mac で使う人は、起動の前に Linux 用のバイナリを作る手順が1つ増える（README に書く。のちに配布物にまとめられる）。
  - 写すのは 1 回あたり約 36 MB。ハッシュが同じなら写さない。

### 案B: マシンの中でビルドする

- 内容:
  - マシンの中に Go 1.27.4 と Node.js 26.13.1 を mise で入れ、リポジトリのソースから `npm ci`、`vite build`、`go build` を行う。
  - ソースの持ち込みは、OrbStack では Mac の作業ツリーを同じパスで読む。ほかの実行環境では GitHub から clone する（private なので認証情報を渡す）。
- 要件を満たすか:
  - 満たせる。ただし、ソースの持ち込み方が実行環境ごとに変わり、「どの実行環境でも同じ定義」から外れる部分ができる（OrbStack は共有パス、ほかは認証つきの clone）。
  - マシンの用意に Node.js と UI の依存の導入、UI と Go のビルドが加わり、用意と作り直しが遅くなる。
  - Mac の起動のコマンドのバイナリと、マシンの中でビルドしたバックエンドが別々にでき、作業ツリーの変更しだいで版がずれうる。
- 実装と保守の手間:
  - 大きい。用意の定義にバックエンドのビルドの手順と Node.js が入り、mise.toml の版と二重に持つことになる。
  - 認証情報をマシンに渡す手順が要る（ほかの実行環境のとき）。

### 案C: 配布物（GitHub のリリースなど）をマシンの中で取得する

- 内容: タグごとに Linux 用のバイナリをリリースに置き、マシンの中で `curl` で取る。
- 要件を満たすか: リポジトリが private なので、いまは認証なしに取れない。開発中のコミットを試せない。
- 実装と保守の手間: リリースの仕組み（CI の変更、`.github/` は人間の承認が要る）が要る。いまは採らず、配布を考えるときに案A の写す手順の取得元を足す形で検討できる。

### 案D: コンテナのイメージの中でビルドする（コンテナの実行環境のとき）

- 内容: マルチステージの Dockerfile で、ビルド用の段（Go と Node.js）で UI とバックエンドをビルドし、実行用の段にはバイナリと mise と git、make などの土台だけを入れる。用意はイメージのビルドと起動になる。
- 要件を満たすか:
  - コンテナの実行環境では自然な形で、案B の欠点（実行するマシンに Node.js が残る、用意のたびにビルドする）はイメージの層のキャッシュで小さくなる。
  - ただし、いまの `port.Environment` と `ProvisionDefinition`（マシンを作り、mise でツールを入れ、`BackendSpec.Start` を Exec する）とは形が違う。イメージに焼くものと Provisioner が入れるものの線引きが要る。
  - OrbStack の Linux マシンにはそのまま使えない。
- 実装と保守の手間: Dockerfile とイメージのビルドの手順が増える。コンテナの実行環境を足す Issue で扱う。

### コンテナで動かす場合の比べ方

- 案A は、Linux 用のバイナリをコンテナにも同じ手順で置ける（`docker exec -i` に標準入力で渡す。イメージに COPY してもよい）。OrbStack の Linux マシンとコンテナの両方に効く。
- 案B は、コンテナでは案D の形にしたほうがよい。
- 案D は、コンテナを主な実行環境にするなら有力だが、OrbStack の Linux マシンには使えない。

### どちらの案でも同じ部分（相談の対象ではなく、実装で決める）

- サブコマンド: `kaidoku-dev up`（Mac。実行環境を選び、Provisioner で用意して UI のアドレスを出す）と `kaidoku-dev serve`（マシンの中。いまの起動の処理）に分ける。引数なしは今と同じ `serve` にする。
- `serve --detach`: 自分を後ろで起動し直し、待ち受けを始めたら終わる。すでに待ち受けていれば何もしない（`BackendSpec.Start` の約束）。
- 用意の定義の既定（Machine は `ubuntu:noble` で OS の版を固定）は `cmd/kaidoku-dev` の1か所に置く。Delve は Tools に入れない（[0005 の「決めたこと」の2](0005-rebuild-tool-versions-delve.md#決めたこと)）。

## 下調べの時点での推し

案A。コンテナで動かす予定があっても変わらない。どの実行環境でも `Exec` だけで同じ手順になり、マシンに Node.js やソースや認証情報を持ち込まずに済む。Mac の起動のコマンドとマシンのバックエンドの版もずれない。増える手間は、Mac で Linux 用のバイナリを作る mise のタスクが1つだけである。コンテナを主な実行環境にするときは、案A のバイナリを COPY するか案D のマルチステージにするかを、コンテナの実行環境を足す Issue で選べばよい。

## 決めたこと

（決まるまでは空にしておく）
