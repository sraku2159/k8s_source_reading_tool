# 0003 責務が混ざった interface の分け方

- 状態: 決定（2026-12-06、#55 の PR で人間が確認する）
- 関係する Issue: #55

## 決めること

1. `port.ComponentSupervisor`、`port.ComponentCatalog`、`port.SourceRepository` を、どの責務ごとの interface に分け、どう名付けるか
2. 分けた interface どうしが実行中の状態を共有するとき、実装、フェイク実装、契約テストをどう置くか。どの interface を、埋め込みで集約するか

## 前提と制約

- 1つの interface には1つの責務だけを持たせる。拡張性を保つために、小さな interface が数多く増えることはよしとする（`CLAUDE.md` の「構造の決まり」、[0002 の「決めたこと」](0002-provisioning-and-cluster.md#決めたこと)）。
- 拡張点ごとに、共通の契約テスト（`internal/core/contract` の `Run<interface 名>`）、フェイク実装（`internal/adapter/<interface 名を小文字にしたもの>/fake`）、依存の向きのテスト（`internal/archtest`）の3つをそろえる（`CLAUDE.md` の「構造の決まり」）。
- 振る舞いは変えない。既存の受入条件のテスト（`internal/usecasetest`）がそのまま通ることで確かめる（#55）。
- `ComponentSupervisor` のメソッドは、次の状態を共有する（#41 の port の doc と契約テスト）。
  - `Build` は、止まっているコンポーネントのプロセスの状態を building、stopped、failed と変える。動いているコンポーネントでは変えない。
  - `Start` と `Restart` は、最後に成功した `Build` の計画のバイナリと設定値で起動し、最後のビルドの `StartedAfter` を立てる。
  - `States` は、プロセスの状態とビルドの状態の両方を載せて流す。
  - `Logs` は、`Build` が書くビルドのログと、プロセスのログの両方を返す。
  - `ResetData` は、動いているコンポーネントのデータを消さない。
- `SourceRepository` の閲覧（`ReadFile`、`Permalink`、`LineHistory`）は、`Resolve` が返した `ResolvedSource` を受け取るだけで、取得の側と実行中の状態を共有しない。

## 案

### 分け方と名前

| 元の interface | 分けたあとの interface | メソッド | 使う側 |
| --- | --- | --- | --- |
| `ComponentCatalog` | `ComponentCatalog` | `List`、`Get` | `usecase.Cluster` |
| | `SourceCatalog` | `Sources` | `usecase.Cluster` |
| `SourceRepository` | `SourceFetcher`（取得） | `Resolve`、`Fetch` | `usecase.Cluster` |
| | `SourceBrowser`（閲覧） | `ReadFile`、`Permalink`、`LineHistory` | ソースコードを読む画面（まだない） |
| `ComponentSupervisor` | `BuildRunner`（ビルドの実行） | `Build`、`LastBuild` | `usecase.Cluster` |
| | `ProcessSupervisor`（プロセスの管理） | `Start`、`Stop`、`Restart`、`State`、`States`、`LoadedSettings` | `usecase.Cluster` |
| | `LogSource`（ログ） | `Logs` | ログの画面（まだない） |
| | `DataResetter`（データの初期化） | `ResetData` | `usecase.Cluster` |

- `LoadedSettings` は、動いているプロセスが起動時に読み込んだ設定値を返し、止まっていれば答えない。プロセスと同じ寿命の情報なので、`ProcessSupervisor` に含める。
- `States` は、ビルドの状態の変化も流す。全体図の状態（`domain.DisplayState`）を、プロセスの状態とビルドの状態の両方から、変化が起きた順に決めるためである（[0002 の「ビルドの状態の表示」](0002-provisioning-and-cluster.md#ビルドの状態の表示)）。2つのストリームに分けると、順序をそろえる仕組みが別に要る。
- `Builder`（ビルドの計画）と区別するため、ビルドを実行する側は `BuildRunner` とする。

### 状態を共有する interface の実装の置き方

#### 案A: interface ごとに別の実装を作り、共有する状態を公開する

- 内容: `BuildRunner` の実装と `ProcessSupervisor` の実装を別の型にし、ビルドの結果、プロセスの状態、ログを読み書きする操作を互いに公開する。
- 要件を満たすか: `Build` がプロセスの状態を変え、`Start` がビルドの状態を変えるので、2つの実装が互いに依存する。ロックも2つの型にまたがる。
- 実装と保守の手間: 大きい。分けた型の間の interface が、元の interface とほぼ同じ大きさになる。

#### 案B: 1つの実装が4つを満たし、対応を archtest の表に書く

- 内容:
  - 本物の実装もフェイク実装も、1つの型が `BuildRunner`、`ProcessSupervisor`、`LogSource`、`DataResetter` を満たす。置き場所は `ProcessSupervisor` のものにする。
  - `internal/archtest` に、まとめて満たす interface の対応の表を置き、`ProcessSupervisor` のフェイク実装が4つの契約テストを呼んでいることを確かめる。
- 要件を満たすか: 使う側から見た責務は1つずつに分かれる。
- 実装と保守の手間:
  - 4つを1つの実装で満たすことが port には現れず、archtest の表にだけ書かれる。interface を足したり名前を変えたりしたときに、表を手で直す必要がある。
  - 契約テストの入力に4つのフィールドがあり、別々の実装を入れても通ってしまう。

#### 案C: 4つを埋め込んだ集約の interface を置く

- 内容:
  - 4つを埋め込んだだけの `port.ComponentRuntime` を置く。本物の実装もフェイク実装も `ComponentRuntime` を満たし、置き場所は `internal/adapter/componentruntime/<実装名>` にする（フェイク実装は `internal/adapter/componentruntime/fake`）。
  - 集約の interface は、自分の契約テストを持たない。契約テストは埋め込んだ interface ごとに `RunBuildRunner`、`RunProcessSupervisor`、`RunLogSource`、`RunDataResetter` を置き、入力は共通の `contract.ComponentRuntimeFixture` にする。入力のフィールドは `Runtime port.ComponentRuntime` の1つだけにし、4つを同じ実装で確かめる。
  - `internal/archtest` は、port の interface のうち、ほかの interface を埋め込んだだけのものを集約と読み取る。集約のフェイク実装が、埋め込んだ interface の `Run<名前>` をすべて呼んでいることを確かめる。集約に埋め込まれた interface は、集約のフェイク実装が `Run<名前>` を呼んでいれば、自分のフェイク実装を持たなくてよい。
  - 使う側は、使う責務の interface だけを受け取る。組み立てるときに、同じ `ComponentRuntime` を各フィールドに渡す。
- 要件を満たすか:
  - 使う側から見た責務は1つずつに分かれる。`usecase.Cluster` は `LogSource` を受け取らない。
  - 4つを1つの実装で満たすことが、port の型として表れ、コンパイラが確かめる。
  - 状態を共有する振る舞いは、今の契約テストの検査をそのまま4つに分けて確かめる。
- 実装と保守の手間: 小さい。対応の表を手で直す必要がない。拡張点の名前（`internal/adapter` の下のディレクトリ）は、集約の名前になる。

### 集約するかどうか

- 取得と閲覧（`SourceFetcher` と `SourceBrowser`）は、実行中の状態を共有しない。閲覧は取得が返した `ResolvedSource` を受け取るだけなので、別々の実装（たとえば、取得は git、閲覧は GitHub の API）にできる。両方を使う利用者もいないので、集約しない。閲覧のフェイク実装（`internal/adapter/sourcebrowser/fake`）は、取得のフェイク実装が持つコミットの列を `History` で読む。
- `ComponentCatalog` と `SourceCatalog` も、定義を返すだけで実行中の状態を共有しない。両方を使う利用者は `usecase.Cluster` だけで、別々に受け取れば足りるので、集約しない。

## 決めたこと

- 分け方と名前は「[分け方と名前](#分け方と名前)」の表のとおりにする。
- 状態を共有する4つは案C（集約の interface `ComponentRuntime`）にする。取得と閲覧、コンポーネントとソースの定義は集約しない（「[集約するかどうか](#集約するかどうか)」）。
- 本物の実装の Issue の触る範囲を、次のように読み替える。
  - #25（git）: `internal/adapter/sourcefetcher/git/`。閲覧（`SourceBrowser`）も git で読むなら、同じ型で満たすか、`internal/adapter/sourcebrowser/git/` に置くかを #25 で決める。
    - #25 で、別の型にして `internal/adapter/sourcebrowser/git/` に置くと決めた。閲覧は取得の結果（`ResolvedSource`）を引数で受け取るだけで、契約の上では取得と状態を共有しない（[0004](0004-single-responsibility.md)）。同じクローンを読むのは実装の都合なので、クローンの置き場所と git の呼び出しは `internal/adapter/internal/gitrepo` にまとめて両方から使う。別にしておくと、閲覧だけを別の実装（GitHub の API など）に差し替えられる。
  - #27（コンポーネントの定義）: `internal/adapter/componentcatalog/builtin/` と `internal/adapter/sourcecatalog/builtin/`。
  - #28（プロセスの管理）: `internal/adapter/componentruntime/process/`。`port.ComponentRuntime` を満たし、`RunBuildRunner`、`RunProcessSupervisor`、`RunLogSource`、`RunDataResetter` を通す。
- #837 で、保存したデータに書いたソースのバージョンを残して返す `DataVersions`（`RecordDataWriter`、`DataHistory`）を `ComponentRuntime` に足し、5つにした。記録はデータと一緒に消える（`ResetData`）ので状態を共有する。使う側は `usecase.Cluster`。
- #840 で、次の起動の引数を変える `LaunchArgs`（`SetArgChanges`）を `ComponentRuntime` に足し、6つにした。変えた引数は、次に起動するプロセスに効くので状態を共有する。使う側は `usecase.Cluster`。
- ほかの interface で責務が混ざっている候補（`Environment`、`TraceStore`）は、#56 で相談した。1つの責務の定義を [0004](0004-single-responsibility.md) で決め、2つとも分けないことにした。
