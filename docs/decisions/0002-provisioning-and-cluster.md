# 0002 実行環境の用意とクラスタの操作の分け方

- 状態: 提案（PR で人間が確認する）
- 関係する Issue: #22

## 決めること

1. 実行環境の用意（Mac の側）と、クラスタの操作（マシンの中）を、ユースケースとしてどう分けるか
2. ソースコードの取得を、どこで何が行うか
3. 参照先ごとに違う Go の版を、どう選んでビルドに使うか

## 前提と制約

- バックエンドは実行環境の Linux マシンの中で動かし、Mac には UI のポートだけを出す。Environment の役割は、マシンの用意、ツールの導入、ソースコードの取得、バックエンドの起動、UI のポートを Mac から開けるようにすることとした（[0001 の「決めたこと」の5](0001-tech-stack.md#決めたこと)）。
- Kubernetes のビルドに使う Go の版は参照先に合わせる必要があり、実行環境の用意の定義でも mise を使って参照先ごとに入れるとした（[0001 の「決めたこと」の3](0001-tech-stack.md#決めたこと)）。
- 要件の「[クラスタの起動と設定](../requirements.md#クラスタの起動と設定)」は次の4つを求める。
  - 参照先（リポジトリ、ブランチ、タグ、コミット）を変えて起動する。
  - 手元のソースコードを書き換えたときも、同じようにビルドし直して動かす。
  - 実行環境を選ぶと、1つの定義から自動で用意する。
  - 実行環境を偽の実装に差し替えて、環境の用意とクラスタの起動の手順をテストする。
- 手元のリポジトリの内容をそのまま使う（`CLAUDE.md` の「構造の決まり」）。
- Kubernetes は、ビルドに使う Go の版をリポジトリの直下の `.go-version` に書く。v1.36.0 では [1.26.2](https://github.com/kubernetes/kubernetes/blob/v1.36.0/.go-version?plain=1#L1) で、`go.mod` の `go` の行は [1.26.0](https://github.com/kubernetes/kubernetes/blob/v1.36.0/go.mod?plain=1#L9) になっている。
- ビルドのスクリプトは、`GO_VERSION` の既定値を `.go-version` から読み（[hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L527)）、`GOTOOLCHAIN=go<版>` にする（[hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L553)）。
- mise のコマンドの振る舞い
  - `mise install` は指定した版を入れるだけで、設定は変えない（[mise install](https://mise.jdx.dev/cli/install.html)）。
  - `mise use --global` は、版を入れたうえで全体の設定に書く（[mise use](https://mise.jdx.dev/cli/use.html)）。
  - `mise exec <ツール>@<版> -- <コマンド>` は、足りない版を先に入れてから実行する（[mise exec](https://mise.jdx.dev/cli/exec.html)）。

## 案

### ユースケースの分け方

#### 案A: 1つのユースケースでつなぐ

- 内容: `Cluster` が Environment、SourceRepository、ComponentCatalog、ComponentSupervisor をすべて持つ。1つのプロセスで、マシンの作成、ツールの導入、ソースコードの取り出し、ビルド、起動を順に行う。#22 の最初の実装がこの形だった。
- 要件を満たすか:
  - 偽の実装を使ったテストは通る。
  - [0001 の5](0001-tech-stack.md#決めたこと) とは成り立たない。マシンを作る処理はマシンの外で、取り出しとビルドはマシンの中で行う必要があるからである。
  - バックエンドの起動と、UI のポートを開ける手順がない。
- 実装と保守の手間: 小さい。ただし、組み立てるときに、どのプロセスでどの手順を呼ぶかが決まらない。

#### 案B: Mac の側の Provisioner と、マシンの中の Cluster に分ける

- 内容:
  - `Provisioner` は Environment だけを使い、Mac の側で次の手順を行う。
    - マシンを作る（`Environment.Create`）。
    - 定義のツールを入れる（`Tool.InstallCommand` を `Exec`）。
    - バックエンドを起動する（`BackendSpec.Start` を `Exec`）。
    - UI を開くアドレスを返す（`Environment.Address`）。
  - この時点では UI のバックエンドがまだ動いていないので、`Provisioner` は進み具合を呼び出し側の関数（`Report`）に渡す。
  - `Cluster` は SourceRepository、ComponentCatalog、ComponentSupervisor、EventPublisher を使い、マシンの中のバックエンドで動く。参照先の解決と取り出し、ビルド、起動、ビルドし直し、停止、データの初期化を行い、Environment には依存しない。
- 要件を満たすか:
  - [0001 の5](0001-tech-stack.md#決めたこと) と同じ形になる。
  - どの実行環境でも、`ProvisionDefinition` 1つで用意できる。
  - 偽の実行環境で `Provisioner` を、偽の実装で `Cluster` を、それぞれテストできる。
- 実装と保守の手間:
  - ユースケースが2つになる。
  - `ProvisionDefinition.Source`（最初に起動する参照先）をマシンの中のバックエンドへ渡す方法（設定のファイル、起動の引数など）は、組み立ての Issue で決める。

#### 案C: バックエンドを Mac で動かし、マシンの中の操作をすべて Environment.Exec で行う

- 内容: ユースケースは1つのまま、ビルド、プロセスの管理、Delve の取り付けを、すべて `Environment.Exec` 越しに行う。
- 要件を満たすか:
  - [0001 の5](0001-tech-stack.md#決めたこと) を覆す。
  - プロセスの管理と Delve の取り付けを同じマシンで行うという 0001 の理由（Mac には UI のポートだけを出す）を失う。
- 実装と保守の手間:
  - 大きい。ComponentSupervisor と追跡の実装が Environment に依存する。
  - 長く動くプロセスの管理を、終わるまで待つ `Exec` で表しにくい。

### ソースコードの取得

#### 案A: Environment が ProvisionDefinition.Source を Exec で取り出す

- 内容: マシンを用意する手順の中で、`git clone` などを `Exec` で実行する（[0001 の5](0001-tech-stack.md#決めたこと) の記述どおり）。
- 要件を満たすか:
  - 参照先を変えるたびに、Mac の側の用意をやり直すことになる。
  - 手元の作業ツリーを使う場合の扱いがない。
- 実装と保守の手間: 取り出しが Environment の実装ごとに重なる。

#### 案B: マシンの中のバックエンドが SourceRepository で解決し、取り出す

- 内容:
  - `Cluster.Start` が、`SourceRepository.Resolve` で参照先をコミットまで解決し、`Fetch` で `<WorkDir>/source/<コミット>` に取り出す。
  - `Fetch` は、前に同じコミットを取り出したディレクトリにも成功し、中身をそのコミットにそろえる（port の doc と契約テストで決める）。
  - 作業ツリーの指定（`SourceSpec.WorkingTree`）では、取り出さずに作業ツリーをそのまま `BuildSource.Dir` にする。
    - 解決したコミットは作業ツリーの HEAD とし、コミットしていない変更があれば `Dirty` を立てる。
    - `Rebuild` は解決し直してからビルドするので、手元の変更がビルドに入る。
- 要件を満たすか: 参照先の変更は `Cluster.Start` だけで済む。手元のソースコードの書き換えも、そのままビルドに入る。
- 実装と保守の手間: SourceRepository の実装が、取り出し済みのディレクトリと作業ツリーを扱う。契約テストで確かめる。

### Go の版

#### 案A: ProvisionDefinition の Tools に Go を書き、`mise use --global` で入れる

- 内容: マシンを用意するときに、Go の版を1つ決めて入れる。
- 要件を満たすか: 版が1つに固定され、参照先を変えても変わらない。[0001 の3](0001-tech-stack.md#決めたこと) と合わない。
- 実装と保守の手間: 小さい。

#### 案B: 参照先の .go-version から版を決め、BuildSource に載せて、その版でビルドする

- 内容:
  - `Cluster` が、取り出したディレクトリ（または作業ツリー）の `.go-version` を読む。なければ `go.mod` の `toolchain` か `go` の行を読む（`domain.ParseGoVersion`）。
  - 読んだ版を `BuildSource.GoVersion` に入れる。
  - ComponentSupervisor は、その版でビルドする（例: `mise exec go@<版> -- make WHAT=cmd/<名前> DBG=1`）。
  - 定義のツールは `mise install` で入れ、設定を変えない。
- 要件を満たすか:
  - 参照先ごとに版が変わる。
  - 版がビルドの記録に残るので、UI に出せ、Delve の版を Go に合わせるときにも使える（[0001 の8](0001-tech-stack.md#決めたこと)）。
- 実装と保守の手間: `.go-version` と `go.mod` を読む処理と、版の形の検査が要る。

#### 案C: Kubernetes のビルドの仕組みに任せる

- 内容: `hack/lib/golang.sh` は `.go-version` の版を `GOTOOLCHAIN` に入れる。そのため、Go の toolchain の切り替えに対応した Go（1.21 以降）が1つあれば、`make` が版を合わせる（[Go Toolchains](https://go.dev/doc/toolchain)）。
- 要件を満たすか:
  - 版を合わせることはできる。
  - 版がユースケースから見えず、UI に出せない。
  - `.go-version` を持たない古い参照先は扱えない。
- 実装と保守の手間: 追加の仕組みがいらない。案B と組み合わせることもできる（ComponentSupervisor が `GO_VERSION` を渡すなど）。

## 推す案

ここに書くのは #22 の実装での推しで、決定ではない。

1. ユースケースの分け方は案B（Mac の側の `Provisioner` と、マシンの中の `Cluster`）にする。
2. ソースコードの取得は案B（マシンの中のバックエンドが SourceRepository で行う）にする。
3. Go の版は案B（参照先の `.go-version` から決めて `BuildSource.GoVersion` に載せる）にする。

採用すると、[0001 の「決めたこと」](0001-tech-stack.md#決めたこと) のうち次の2か所を置き換える。0001 の本文は書き換えない。

- 5の「`Environment` の役割は、マシンの用意、ツールの導入、ソースコードの取得、バックエンドの起動、UI のポートを Mac から開けるようにすることになる」から「ソースコードの取得」を外す。ソースコードの取得は、マシンの中のバックエンドが `SourceRepository` で行う。
- 3の「実行環境の用意の定義でも mise を使って参照先ごとに入れる」は、次の形に置き換える。
  - 用意の定義には Go を書かない。
  - 参照先の `.go-version` から決めた版を、ビルドのときに `mise exec` などで使う。

## 決めたこと

（相談して決まったら書く）
