# 0003 責務が混ざった interface の分け方

- 状態: 決定（2026-12-06、#55 の PR で人間が確認する）
- 関係する Issue: #55

## 決めること

1. `port.ComponentSupervisor`、`port.ComponentCatalog`、`port.SourceRepository` を、どの責務ごとの interface に分け、どう名付けるか
2. 分けた interface どうしが実行中の状態を共有するとき、実装、偽の実装、契約テストをどう置くか

## 前提と制約

- 1つの interface には1つの責務だけを持たせる。拡張性を保つために、小さな interface が数多く増えることはよしとする（`CLAUDE.md` の「構造の決まり」、[0002 の「決めたこと」](0002-provisioning-and-cluster.md#決めたこと)）。
- 拡張点ごとに、共通の契約テスト（`internal/core/contract` の `Run<interface 名>`）、偽の実装（`internal/adapter/<interface 名を小文字にしたもの>/fake`）、依存の向きのテスト（`internal/archtest`）の3つをそろえる（`CLAUDE.md` の「構造の決まり」）。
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
- `States` は、ビルドの状態の変化も流す。全体図の状態（`domain.DisplayState`）を、プロセスの状態とビルドの状態の両方から、変化が起きた順に決めるためである（[0002 の「ビルドの状態の表示」](0002-provisioning-and-cluster.md#ビルドの状態の表示)）。2つの流れに分けると、順序をそろえる仕組みが別に要る。
- `Builder`（ビルドの計画）と区別するため、ビルドを実行する側は `BuildRunner` とする。

### 状態を共有する interface の実装の置き方

#### 案A: interface ごとに別の実装を作り、共有する状態を公開する

- 内容: `BuildRunner` の実装と `ProcessSupervisor` の実装を別の型にし、ビルドの結果、プロセスの状態、ログを読み書きする口を互いに公開する。
- 要件を満たすか: `Build` がプロセスの状態を変え、`Start` がビルドの状態を変えるので、2つの実装が互いに依存する。ロックも2つの型にまたがる。
- 実装と保守の手間: 大きい。分けた型の間の口が、元の interface とほぼ同じ大きさになる。

#### 案B: 1つの実装が4つの interface をまとめて満たす

- 内容:
  - 本物の実装も偽の実装も、1つの型が `BuildRunner`、`ProcessSupervisor`、`LogSource`、`DataResetter` を満たす。置き場所は `ProcessSupervisor` のもの（偽の実装は `internal/adapter/processsupervisor/fake`）にする。
  - 契約テストは interface ごとに `RunBuildRunner`、`RunProcessSupervisor`、`RunLogSource`、`RunDataResetter` を置く。入力は共通の `contract.ComponentRuntimeFixture` にし、4つの欄に同じ実装を入れる。
  - `internal/archtest` に、まとめて満たす interface の対応（`jointInterfaces`）を置く。キーの interface の契約テストを、値の interface の偽の実装が呼んでいることを確かめる。
  - 使う側は、使う責務の interface だけを受け取る。組み立てるときに、同じ値を各欄に渡す。
- 要件を満たすか:
  - 使う側から見た責務は1つずつに分かれる。`usecase.Cluster` は `LogSource` を受け取らない。
  - 状態を共有する振る舞いは、今の契約テストの検査をそのまま4つに分けて確かめる。
- 実装と保守の手間: 小さい。偽の実装は型の名前と doc を変えるだけで済む。偽の実装の置き場所が `<interface 名を小文字にしたもの>/fake` の形にならない interface が3つでき、archtest の対応で補う。

取得と閲覧（`SourceFetcher` と `SourceBrowser`）は実行中の状態を共有しないので、案Aの形で別々に置く。閲覧の偽の実装（`internal/adapter/sourcebrowser/fake`）は、取得の偽の実装が持つコミットの列を `History` で読む。

## 決めたこと

- 分け方と名前は「[分け方と名前](#分け方と名前)」の表のとおりにする。
- 状態を共有する4つは案B にする。取得と閲覧は別々の実装にする。
- 本物の実装の Issue の触る範囲を、次のように読み替える。
  - #25（git）: `internal/adapter/sourcefetcher/git/`。閲覧（`SourceBrowser`）も git で読むなら、同じ型で満たすか、`internal/adapter/sourcebrowser/git/` に置くかを #25 で決める。
  - #27（コンポーネントの定義）: `internal/adapter/componentcatalog/builtin/` と `internal/adapter/sourcecatalog/builtin/`。
  - #28（プロセスの管理）: `internal/adapter/processsupervisor/process/`。1つの型で4つの interface を満たし、`RunBuildRunner`、`RunProcessSupervisor`、`RunLogSource`、`RunDataResetter` を通す。
- ほかの interface で責務が混ざっている候補（`Environment`、`TraceStore`）は、#56 で相談する。
