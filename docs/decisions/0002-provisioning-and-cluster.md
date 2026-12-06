# 0002 実行環境の用意とクラスタの操作の分け方

- 状態: 相談中
- 関係する Issue: #22

## 決めること

1. 実行環境の用意（Mac の側）と、クラスタの操作（マシンの中）を、ユースケースとしてどう分けるか
2. ソースコードの取得を、どこで何が行うか
3. Go をどう入れ、参照先ごとに違う Go の版をどう選んでビルドに使うか
4. ビルドの状態（ビルド中、失敗）を、全体図にどう出すか

## 前提と制約

- バックエンドは実行環境の Linux マシンの中で動かし、Mac には UI のポートだけを出す。Environment の役割は、マシンの用意、ツールの導入、ソースコードの取得、バックエンドの起動、UI のポートを Mac から開けるようにすることとした（[0001 の「決めたこと」の5](0001-tech-stack.md#決めたこと)）。
- Kubernetes のビルドに使う Go の版は参照先に合わせる必要があり、実行環境の用意の定義でも mise を使って参照先ごとに入れるとした（[0001 の「決めたこと」の3](0001-tech-stack.md#決めたこと)）。
- 要件の「[クラスタの起動と設定](../requirements.md#クラスタの起動と設定)」は次のものを求める。
  - 参照先（リポジトリ、ブランチ、タグ、コミット）を変えて起動する。
  - 手元のソースコードを書き換えたときも、同じようにビルドし直して動かす。
  - 実行環境を選ぶと、1つの定義から自動で用意する。用意する内容には、環境の作成、Go や etcd やデバッガなどのツールの導入、ソースコードの取得を含む。
  - 実行環境を偽の実装に差し替えて、環境の用意とクラスタの起動の手順をテストする。
- 要件の「[クラスタの状態の俯瞰の受入条件](../requirements.md#クラスタの状態の俯瞰の受入条件)」は次のものを求める。
  - 全体図で、各コンポーネントの状態が、ビルド中、初期化中、起動中、シャットダウン中と変わる様子をリアルタイムで表示する。
  - ビルドが失敗する変更を入れてビルドすると、そのコンポーネントを「失敗」と表示し、失敗の原因（ビルドのログ）を詳細ページで確認できる。
- 手元のリポジトリの内容をそのまま使う（`CLAUDE.md` の「構造の決まり」）。
- Kubernetes は、ビルドに使う Go の版をリポジトリの直下の `.go-version` に書く。v1.36.0 では [1.26.2](https://github.com/kubernetes/kubernetes/blob/v1.36.0/.go-version?plain=1#L1) で、`go.mod` の `go` の行は [1.26.0](https://github.com/kubernetes/kubernetes/blob/v1.36.0/go.mod?plain=1#L9) になっている。
- ビルドのスクリプトは、`GO_VERSION` の既定値を `.go-version` から読み（[hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L527)）、`GOTOOLCHAIN=go<版>` にする（[hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L553)）。
- `go.mod` の `go` と `toolchain` の行の意味は、Go の仕様で決まっている（[Go Toolchains](https://go.dev/doc/toolchain)、[go.mod reference](https://go.dev/ref/mod)）。
  - 版は 1.21 < 1.21rc1 < 1.21rc2 < 1.21.0 < 1.21.1 の順に並ぶ。1.20 以前では 1.20rc1 < 1.20 < 1.20.1 になる。
  - `toolchain default` は、既定の toolchain を使うという意味で、版を指定しない。
  - 標準でない toolchain の名前は `go<版>-<接尾辞>` の形で、版の部分で比べる。
  - 行の後ろに `//` のコメントを書ける。
- mise のコマンドの振る舞い
  - `mise install` は指定した版を入れるだけで、設定は変えない（[mise install](https://mise.jdx.dev/cli/install.html)）。入れただけでは、PATH には載らない。
  - `mise use --global` は、版を入れたうえで全体の設定に書く（[mise use](https://mise.jdx.dev/cli/use.html)）。どのディレクトリからでもその版を使えるのは、mise がツールを PATH に載せているときに限る。
  - mise がツールを PATH に載せる方法は、`mise activate`、shims のディレクトリを PATH に入れること、`mise exec` のどれかである（[Shims](https://mise.jdx.dev/dev-tools/shims.html)）。設定に書くだけでは PATH に載らない。この記録では、バックエンドを `mise exec --` 越しに起動して（`BackendSpec.Start`、`ProvisionDefinition.Validate` が確かめる）、バックエンドとその子プロセス（ComponentSupervisor が起動する etcd、Delve）が全体の設定の版を PATH で使えるようにする。
  - `mise exec <ツール>@<版> -- <コマンド>` は、足りない版を先に入れてから実行する（[mise exec](https://mise.jdx.dev/cli/exec.html)）。
  - go バックエンドのツール（`go:github.com/go-delve/delve/cmd/dlv` など）は、`go install` でビルドして入れる。そのとき、設定にある Go を使う（[Go Backend](https://mise.jdx.dev/dev-tools/backends/go.html)）。そのため、Delve を入れる前に Go を入れる必要がある。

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
    - 定義のツールを順に入れる（`Tool.InstallCommand` を `Exec`）。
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
- 要件を満たすか:
  - 参照先の変更は `Cluster.Start` だけで済む。手元のソースコードの書き換えも、そのままビルドに入る。
  - 要件の「用意する内容（… ソースコードの取得）は1つの定義にまとめ」と、受入条件の「ツールの導入とソースコードの取得が済んだうえでクラスタが起動する」は、次の形で満たす。定義には、取り出す参照先として `ProvisionDefinition.Source` が残る。マシンの中のバックエンドは、その参照先で `Cluster.Start` を呼び、`Cluster.Start` がビルドと起動の前に SourceRepository で取り出す。取得を行う場所は Mac の側からマシンの中へ移るが、1つの定義から、利用者の手を介さずに取り出す点は変わらない。
- 実装と保守の手間: SourceRepository の実装が、取り出し済みのディレクトリと作業ツリーを扱う。契約テストで確かめる。

### Go の導入と版

Go は2つの用途で使う。1つは、Delve など go バックエンドのツールをビルドして入れること（ツールの導入に使う Go）。もう1つは、参照先の Kubernetes をビルドすること（ビルドに使う Go）。前者はマシンを用意するときに1つあればよく、後者は参照先ごとに版が変わる。

#### 案A: ProvisionDefinition の Tools に Go を1つ書き、両方に使う

- 内容: マシンを用意するときに、Go の版を1つ決めて `mise use --global` で入れ、ツールの導入にも Kubernetes のビルドにも使う。
- 要件を満たすか: Kubernetes のビルドに使う版が1つに固定され、参照先を変えても変わらない。[0001 の3](0001-tech-stack.md#決めたこと) と合わない。
- 実装と保守の手間: 小さい。

#### 案B: ツールの導入に使う Go と、ビルドに使う Go を分ける

- 内容:
  - ツールの導入に使う Go:
    - `ProvisionDefinition.Tools` に、Delve など go バックエンドのツールより前に書く（`domain.ToolGo`）。
    - `Provisioner` が、ほかのツールと同じく `mise use --global <名前>@<版>` で入れる。全体の設定に書くので、そのあとの go バックエンドのツールの導入で、この Go が使われる。
    - 順番は `ProvisionDefinition.Validate` が確かめ、合わない定義ではマシンを作る前に断る。
  - ビルドに使う Go:
    - `Cluster` が、取り出したディレクトリ（または作業ツリー）の `.go-version` を読む。なければ `go.mod` の `go` と `toolchain` の行のうち新しい版を使う（`domain.ParseGoVersion`。版の比べ方と `toolchain default` の扱いは Go の仕様に合わせる）。
    - 読んだ版を `BuildSource.GoVersion` に入れる。版が読めなければ、`go-version` の手順の失敗として UI に知らせ、ビルドしない。
    - ComponentSupervisor が、その版の Go がマシンになければ `mise install go@<版>` で入れ、`mise exec go@<版> -- make WHAT=cmd/<名前> DBG=1` でビルドする（port の doc で決める）。全体の設定は変えないので、ツールの導入に使う Go とぶつからない。
- 要件を満たすか:
  - 要件の「Go … などのツールの導入」は、2つの Go をあわせて満たす。ツールの導入に使う Go は用意の定義から、ビルドに使う Go は参照先から入れ、どちらも利用者が手で入れる必要はない。
  - 参照先ごとに版が変わる。
  - 版がビルドの記録に残るので、UI に出せ、Delve の版を Go に合わせるときにも使える（[0001 の8](0001-tech-stack.md#決めたこと)）。
- 実装と保守の手間:
  - `.go-version` と `go.mod` を読む処理と、版の形の検査と比べ方が要る（表のテストで確かめる）。
  - Go が2か所から入るので、どちらがどの用途かを定義と port の doc に書いておく必要がある。

#### 案C: Kubernetes のビルドの仕組みに任せる

- 内容: `hack/lib/golang.sh` は `.go-version` の版を `GOTOOLCHAIN` に入れる。そのため、Go の toolchain の切り替えに対応した Go（1.21 以降）が1つあれば、`make` が版を合わせる（[Go Toolchains](https://go.dev/doc/toolchain)）。
- 要件を満たすか:
  - 版を合わせることはできる。
  - 版がユースケースから見えず、UI に出せない。
  - `.go-version` を持たない古い参照先は扱えない。
- 実装と保守の手間: 追加の仕組みがいらない。案B と組み合わせることもできる（ComponentSupervisor が `GO_VERSION` を渡すなど）。

### ビルドの状態の表示

動いているコンポーネントをビルドし直すとき、ビルドのあいだも前のビルドのプロセスを動かし続け、成功したら `Restart` で新しいビルドに切り替える。ビルドが失敗したら、前のプロセスをそのまま動かす。

#### 案A: プロセスの状態だけを流す

- 内容: `ComponentState`（building、stopped、initializing、running、shutting-down、failed）だけを流し、全体図にそのまま出す。
- 要件を満たすか:
  - 動いているコンポーネントのビルド中と、ビルドの失敗を出せない。プロセスは running のままだからである。
  - 失敗を出すためにプロセスの状態を failed にすると、動いているプロセスと状態が合わなくなる。
- 実装と保守の手間: 小さい。

#### 案B: ビルドの状態を別に持ち、全体図の状態を2つから決める

- 内容:
  - `domain.BuildStatus` に、最後のビルドの段階（none、building、succeeded、failed）と、時刻、失敗の原因の要約、そのビルドのあとに起動したか（`StartedAfter`）を持つ。
  - `ComponentSupervisor.LastBuild` で今のビルドの状態を返し、`States` で流す `StateChange` に、プロセスの状態とビルドの状態の両方を載せる。ビルドの状態だけが変わったときも流す。
  - 全体図の状態は `domain.DisplayState(プロセスの状態, ビルドの状態)` で決める。
    - ビルド中なら「ビルド中」。
    - 最後のビルドが失敗し、そのあと成功したビルドで起動し直していなければ「失敗」。
    - それ以外はプロセスの状態。
  - `Cluster.RelayStates` が全体図の状態にして UI に配信し、`Cluster.Status` が今の状態を返す（ページを開き直したとき用）。配信する値には、プロセスの状態、ビルドの段階、失敗の原因の要約も含める。
- 要件を満たすか:
  - 「ビルド中、初期化中、起動中、シャットダウン中と変わる様子」は、`RelayStates` が流す全体図の状態で表示できる。動いているコンポーネントのビルドし直しでも、building のあと、`Restart` で shutting-down、stopped、initializing、running と変わる。
  - 「そのコンポーネントが『失敗』と表示され」は、`DisplayState` が失敗を返すことで満たす。プロセスが前のビルドで動き続けていても、詳細ページではプロセスの状態とビルドの失敗を分けて出せる。
  - 「失敗の原因（ビルドのログ）を詳細ページで確認できる」は、`ComponentSupervisor.Logs` のビルドのログで示す。配信する値の失敗の原因の要約は、詳細ページの見出しに使う。詳細ページそのものは UI の Issue で作る。
- 実装と保守の手間: port に `LastBuild` が増え、`StateChange` の意味が広がる。契約テストで、ビルド中、成功、失敗の後の `LastBuild` を確かめる。

## 推す案

ここに書くのは #22 の実装での推しで、決定ではない。

1. ユースケースの分け方は案B（Mac の側の `Provisioner` と、マシンの中の `Cluster`）にする。
2. ソースコードの取得は案B（マシンの中のバックエンドが SourceRepository で行う）にする。
3. Go は案B（ツールの導入に使う Go を用意の定義から、ビルドに使う Go を参照先の `.go-version` から入れる）にする。
4. ビルドの状態の表示は案B（`BuildStatus` と `DisplayState`）にする。

採用すると、[0001 の「決めたこと」](0001-tech-stack.md#決めたこと) のうち次の2か所を置き換える。0001 の本文は書き換えない。

- 5の「`Environment` の役割は、マシンの用意、ツールの導入、ソースコードの取得、バックエンドの起動、UI のポートを Mac から開けるようにすることになる」から「ソースコードの取得」を外す。ソースコードの取得は、マシンの中のバックエンドが `SourceRepository` で行う。
- 3の全体を、次の文に置き換える。

  > 3. 開発と CI のツールの版は [mise](https://mise.jdx.dev/) でそろえる。リポジトリの直下の `mise.toml` に Go と Node.js の版を書き、CI でも同じファイルから入れる。実行環境のマシンでも mise を使い、Go を2つの用途で入れる。ツールの導入に使う Go は、実行環境の用意の定義に Delve など go バックエンドのツールより前に書き、ほかのツールと同じく `mise use --global` で入れる。バックエンドは `mise exec --` 越しに起動し、バックエンドとその子プロセスは、こうして入れた版を PATH で使う。Kubernetes のビルドに使う Go は、参照先の `.go-version`（なければ `go.mod` の `go` と `toolchain` の行のうち新しい版）に合わせ、ComponentSupervisor がビルドの前に `mise install go@<版>` で入れて、`mise exec go@<版>` でビルドする。

## 決めたこと

（相談して決まったら書く）
