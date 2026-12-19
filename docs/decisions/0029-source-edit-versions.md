# 0029 書き換えの履歴の持ち方と、書き換えの interface

- 状態: 決定（履歴の持ち方と interface。interface は 2026-12-14 に本人が「始めていい」と答えた）
- 関係する Issue: #552、#582

## 決めること

1. 読む画面でソースを書き換えたとき、その履歴をどう持つか。
2. 書き換えを保存し、ビルドに重ね、トレースと結ぶための、中心のパッケージの interface。

## 前提と制約

- 書き換えはソースのディレクトリを変えず、`go build -overlay` でビルドに重ねる（[実験の記録 0026](../experiments/0026-source-edit.md) の案C）。
- 本人が気にしている点は2つある。どこを変えたかが分からなくならないことと、何回も書き換えたときに重くならないこと。
- あとで、AI に頼んで作った書き換えも同じ形で扱えるようにしておく（今は作らない）。
- 何回も書き換えたときの重さ（kube-scheduler、4 CPU の VM、[measure-many.sh](../../experiments/source-edit/measure-many.sh)、データは [results/many-edits.csv](../../experiments/source-edit/results/many-edits.csv)。1回ずつの値）は次のとおり。
  - 同じファイルを中身を変えながら10回続けてビルドし直しても、1回は 5.7〜6.8 秒で変わらなかった。重ねるのはいつもその時点の書き換えたファイル一式なので、回数で遅くならない。
  - 前の書き換えにもう一度戻すと、キャッシュに当たって 4.6 秒だった。
  - 一度に重ねるファイルを増やすと、5パッケージで 10.2 秒、20パッケージで 10.5 秒だった。
  - ビルドのキャッシュは、そのコンポーネントだけが使うファイルの書き換え1回で約 18MB 増えた（10回で約 182MB）。5パッケージでは約 130MB、20パッケージでは約 139MB 増えた。Go は1日に1回、5日使われていないキャッシュを消す（Go 1.26.2 の `src/cmd/go/internal/cache/cache.go` の `trimLimit`）。
  - 書き換えの中身はテキストなので、版1つは数KB。ディスクでいちばん大きいのは今と同じトレースのスナップショット（1つ約 29MB、コンポーネントごとに上限 2GiB。[0019](0019-detailed-functions.md)）で、動かし直すたびにトレースが増える。

## 案（履歴の持ち方）

### 案1: 今の状態だけ持つ

- ゴールごとに、書き換えたあとのファイルを1組だけ持つ。
- 前の書き換えに戻れない。古いトレースがどの書き換えで動いたかを、あとから見せられない。
- 作るのはいちばん軽い。

### 案2: 変更ごとに版を残す

- ビルドし直すたびに、書き換えたファイル一式を版として残す。中身が同じ版は1つにする。
- 版の一覧、前の版に戻す、2つの版の差分、各トレースがどの版で動いたかを出せる。
- 版は数KBなので、残してもディスクはほとんど増えない。手間は案1とほとんど変わらない。

### 案3: ゴールごとに git のブランチで持つ

- 取り出したディレクトリとは別の git のリポジトリに commit する。
- git のツールでそのまま見られる。一方で、git のロックや壊れたときの直し方を抱え込む。patch の書き出しは案2でもできるので、利点は小さい。

## 決めたこと

案2（2026-12-14、本人）。各トレースがどの版で動いたかが分かることが、「どこを変えたか分からなくなる」にいちばん直接に答えるため。

まだ決めていないことは次の2つで、あとで案を出す。

- 版が何百もたまったときの一覧の見せ方。
- 古い版のトレースを消す決まり。

## interface

中心のパッケージの変更。下の PR の分け方の 1〜6 で入れた。

### domain

```go
// EditVersionID は書き換えの版の ID。版の中身（もとの参照先のコミット、ファイルとその中身）から作るハッシュ。
type EditVersionID string

// EditAuthorKind は、版を作ったのが人かエージェントか。
type EditAuthorKind string

const (
	EditByHuman EditAuthorKind = "human"
	EditByAgent EditAuthorKind = "agent"
)

// EditedFile は、もとのコミットから中身を変えた1つのファイル。Path はリポジトリからの相対パス（CleanRepoPath を通る）。
type EditedFile struct {
	Path    string
	Content []byte
}

// EditVersion は書き換えの版。Files は、前の版との違いではなく、もとのコミットから変えたファイルすべて。
// そのため、どの版も単独でビルドに重ねられる。
type EditVersion struct {
	ID        EditVersionID
	Source    SourceName    // 書き換えた参照先
	Commit    string        // もとのコミット（完全な形）
	Parent    EditVersionID // 前の版。最初の版は空
	Files     []EditedFile
	Author    EditAuthorKind
	Note      string // 一言（任意）
	CreatedAt time.Time
}

// OverlayFile は、ビルドに重ねる1つのファイル。Path はリポジトリからの相対パス、File はビルドを行うマシンの中の絶対パス。
type OverlayFile struct {
	Path string
	File string
}

// GoOverlayJSON は、go build -overlay に渡す JSON を作る（純粋な関数）。dir は BuildSource.Dir。
func GoOverlayJSON(dir string, files []OverlayFile) []byte
```

`LineMap`（差分から行を対応づける。0026 の linemap の試作）も domain に置く。

### 既存の型に足すもの

- `BuildSource` に `Edit EditVersionID` と `Overlay string`（overlay の JSON の、ビルドを行うマシンの中の絶対パス）を足す。`BuildPlan.SameBuild` は `Edit` が違えば違うビルドとみなす。
- `builder/kubernetes` は、`Overlay` が空でなければ計画のコマンドの環境変数に `GOFLAGS=-overlay=<Overlay>` を足す（計画は環境を読めないので、呼ぶ側の `GOFLAGS` は置き換わる。エージェントの環境に `GOFLAGS` は設定していない）。etcd と偽の builder は `go build` を直接呼ぶので、引数に `-overlay=<Overlay>` を足す。
- `TraceHeader` に `Edits map[ComponentName]EditVersionID`（書き換えで動いていたコンポーネントだけ）を足す。

### port

```go
// SourceEdits は書き換えの版の置き場（拡張点: 置き場の切り替え）。
type SourceEdits interface {
	// Save は版を残し、ID を返す。ID は置き場が中身から作る。同じ中身の版がすでにあれば、その ID を返す。
	Save(ctx context.Context, v domain.EditVersion) (domain.EditVersionID, error)
	// Get は版を返す。ない ID には domain.ErrNotFound を返す。
	Get(ctx context.Context, id domain.EditVersionID) (domain.EditVersion, error)
	// List は、参照先の版を新しい順に返す（ファイルの中身は含めない）。
	List(ctx context.Context, source domain.SourceName) ([]domain.EditVersion, error)
	// Delete は版を消す。その版を親に持つ版は消さない。
	Delete(ctx context.Context, id domain.EditVersionID) error
	// Export は、版のファイルを dir（ビルドを行うマシンから読めるディレクトリ）に書き出し、重ねるファイルの一覧を返す。
	Export(ctx context.Context, id domain.EditVersionID, dir string) ([]domain.OverlayFile, error)
}
```

定義へのジャンプは `CodeNavigator` とは別の小さな interface にする（今の実装を壊さない）。

```go
// BufferOverrider は、ディスクのファイルとは違う中身を定義へのジャンプなどに使わせる。
type BufferOverrider interface {
	SetContent(ctx context.Context, path string, content []byte) error
	ClearContent(ctx context.Context, path string) error
}
```

### ユースケース

- `Cluster.RebuildEdited(ctx, name, settings, edit)` を足す。`Export` で書き出し、`GoOverlayJSON` を置き、そのコンポーネントだけビルドし直す。今の `Rebuild` は書き換えなしで呼ぶ。どのコンポーネントがどの版で動いているかを、全体図に出せるように持つ。
- ソースを読むときは、指定した版のファイルがあればその中身を返す（`SourceBrowser` は変えず、ユースケースで重ねる）。

### 置き場の adapter

- `<WorkDir>/edit-versions/<参照先>/` に、版ごとの JSON と、中身のハッシュを名前にしたファイルを置く（同じ中身のファイルは1つ）。ビルドに重ねるときに書き出す先（`<WorkDir>/edits/<版の ID>/`）とは分け、書き出したファイルを消しても版は残るようにする。ゴールの core ができたら、ゴールは今の版の ID を持つ。

### カーネルの側

- 変えない。関数で置く観測は DWARF の名前で置くので、行がずれても影響しない。
- 行で置いた観測の定義はコミットの行で書いてある。版を重ねたバイナリの行は版の中身の行なので、記録を始めるときに、版が書き換えたファイルにある行の観測を `LineMap` で版の中身の行に移す（`usecase.EditedProbeLines`）。版で書き換えた行と消した行の観測は付けない。ブレークポイントと観測が同じ行かを比べるときも、同じく移してから比べる。読む画面は版の中身の行で開くので、そこから足す行の観測は版の中身の行で受け取り、コミットの行に戻して持つ（版で書き換えた行と足した行には足せない）。観測の一覧も版の中身の行で返す。はじめは「知らせるだけにして置き直さない」としていたが、移さないと観測が違う行に付き、移す手間も小さいので、移すことにした。外した観測を画面で知らせるのは別の PR で入れる。

### PR の分け方（小さく、毎回動く状態でマージする）

1. interface（domain の型と `GoOverlayJSON`、`LineMap`、port、`BuildSource` と `TraceHeader` への追加、builder の `GOFLAGS`）。実際には、版の型と置き場の口（#584）、`LineMap`（#585）、ビルドに重ねる部分の3本に分けた。`TraceHeader` への追加はユースケースの PR で入れる
2. 置き場の adapter
3. ユースケース（`RebuildEdited`、ソースを読むときの重ね合わせ、トレースの版）
4. エージェントの API と .proto。実際には、エージェントに渡すビルドの計画に版を載せる部分（#617）、版を残すユースケース（`SourceEditor`。もとの版にファイル1つの書き換えを重ね、コミットと同じ中身に戻したファイルは版から外す）、画面の API（ui.proto）の3本に分けた
5. UI（Monaco を書ける形に、ビルドし直すボタン、「変更」タブ、書き換えた行の色、全体図の版）
6. gopls の `BufferOverrider`（アダプタ #636、port と SourceView からの呼び出し #639）
7. 行で置いた観測を版の中身の行に移す（カーネルの側の項）
