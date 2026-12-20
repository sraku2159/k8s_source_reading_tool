# 0031 ゴールの保存先と、ゴールの interface

- 状態: 決定（保存先は 2026-12-20 に本人が案1に決めた。interface は PR #690 で本人が確かめた。ゴールを切り替えたときのブレークポイントは 2026-12-20 に本人が案Bに決めた。動いていないコンポーネントの場所を足す方法は 2026-12-20 に本人が案1を「準備中」で返す形に決めた。2つのタブから書き換えたときは 2026-12-20 に本人が楽観ロック（CAS）に決め、あとで自作の CRDT に替えられる形にすることにした。スナップショットをゴールに結ぶ方法は 2026-12-20 に本人が案1（画面がゴールの ID を添える）に決めた）
- 関係する Issue: #649
- 関係する記録: [0023](0023-goal-driven-reading.md)（ゴールから始めて読む画面。この記録はその「C. ゴール、サブゴール、メモの置き場所」を決める）、[0012](0012-portable-formats.md)（保存するファイルは .proto で定義し、protojson で書く）、[0029](0029-source-edit-versions.md)（書き換えの版）

## 決めること

1. ゴール、サブゴール、メモをどこに保存するか（0023 の C）。
2. ゴールを保存し、ブレークポイントやスナップショットをゴールごとに持つための、中心のパッケージの interface。

## 前提と制約

- 0023 の 6 で、ブレークポイント、観測する箇所、スナップショットはゴールごとに持ち、ゴールの中の横のパネルから使うと決めた。
- 今は、ブレークポイントはクラスタ全体で1組（`usecase.Breakpoints`）、スナップショットもクラスタ全体の一覧（`port.Snapshots`）を出す。横のパネルのタブ（#650）も、クラスタ全体のものを出している。
- 本人の決め（2026-12-19、#649 のコメント）: メニューの「ブレークポイント」「スナップショット」を外すのは、ゴールの保存先が決まり、ゴールの画面にも横のパネルが付いてから。

## 案

0023 の C に書いた2つ。

### 案1: バックエンドのファイル

- `<WorkDir>/goals/<ID>/` に、ゴールの JSON とメモの Markdown を置く。core に Goal の型と置き場所の interface を足す。
- ブラウザを変えても残る。トレース、ブレークポイント、スナップショットとバックエンドで結べる。Markdown の書き出しもバックエンドでできる。
- core、adapter、.proto の変更が要る。

### 案2: ブラウザの中（IndexedDB）

- core の変更が要らず早い。
- ブラウザを変えると消える。ゴールごとのブレークポイントやスナップショットをバックエンドで結べない。

## 決めたこと

案1（2026-12-20、本人）。ブレークポイントやスナップショットをゴールごとに持つので、バックエンドで結ぶ必要がある。

## interface（案）

中心のパッケージの変更。interface の PR で本人が確かめてからマージする。

### domain

```go
// GoalID はゴールの ID。置き場が決める。
type GoalID string

// Goal は、読み手が確かめたいこと（docs/decisions/0023-goal-driven-reading.md の 1）。
type Goal struct {
	ID GoalID
	// Title はゴールの文。空にできない。
	Title string
	// Object は送る YAML。よくある操作の一覧から選ぶと入り、あとで書き換えられる。空でもよい。
	Object string
	// Subgoals はサブゴール。並べた順に持つ。
	Subgoals []Subgoal
	// Note はゴールのメモ（Markdown）。
	Note string
	// Conclusion は、ゴールを閉じるときに書く一言の結論。
	Conclusion string
	// ClosedAt はゴールを閉じた時刻。開いているゴールはゼロ値。
	ClosedAt time.Time
	// Traces は、このゴールで動かしたトレース。足した順に持つ。
	Traces []TraceID
	// StepNotes はステップごとのメモ。
	StepNotes []StepNote
	// Breakpoints は、このゴールで置くブレークポイント。
	Breakpoints []GoalBreakpoint
	// Snapshots は、このゴールで取ったスナップショット。足した順に持つ。
	Snapshots []SnapshotID
	// CreatedAt と UpdatedAt は置き場が決める。
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Subgoal はゴールの中の小さな区切り。
type Subgoal struct {
	Title string
	Done  bool
	Note  string
}

// StepNote は、トレースのステップに書いたメモ。
type StepNote struct {
	Trace TraceID
	Step  StepID
	Note  string
}

// GoalBreakpoint は、ゴールで置くブレークポイントの場所。
type GoalBreakpoint struct {
	Component ComponentName
	Location  Location
}
```

`Goal.Validate` は、Title とサブゴールの Title が空でないこと、Traces と Snapshots に同じ ID が2回ないこと、StepNotes に同じステップが2回ないこと、Breakpoints に同じ場所が2回ないことを確かめる。

### port

```go
// GoalStore はゴールの置き場（拡張点: 置き場の切り替え）。
type GoalStore interface {
	// Create はゴールを残し、ID を返す。ID、CreatedAt、UpdatedAt は置き場が決める。
	Create(ctx context.Context, g domain.Goal) (domain.GoalID, error)
	// Get はゴールを返す。知らない ID には domain.ErrNotFound を返す。
	Get(ctx context.Context, id domain.GoalID) (domain.Goal, error)
	// List はゴールを UpdatedAt の新しいものから順に返す。
	List(ctx context.Context) ([]domain.Goal, error)
	// Update はゴールを g で置き換える。UpdatedAt は置き場が決める。知らない ID には domain.ErrNotFound を返す。
	Update(ctx context.Context, g domain.Goal) error
	// Delete はゴールを消す。結んだトレースやスナップショットは消さない。知らない ID には domain.ErrNotFound を返す。
	Delete(ctx context.Context, id domain.GoalID) error
}
```

ゴールの中身はゴールごとにまとめて読み書きするので、1つの interface にする（[0004](0004-single-responsibility.md)）。

### まだ決めていないこと

- 観測する箇所をゴールごとに持つ形。今の観測する箇所は、コンポーネントごとの定義を足す・外す・戻す（`usecase.ProbeEditor`）形で、選ぶ形ではない。ゴールごとに持つときに、定義ごと持つか、外した ID だけ持つかを、ゴールの画面を作るときに案を出す。

### ゴールを切り替えたときのブレークポイント（決定: 案B）

ユースケースの PR（下の「PR の分け方」の 3 と 4 をまとめたもの）では、ゴールを作り、読み、書き換え、閉じ、消す操作（`usecase.Goals`、`GoalService`）だけを足し、ブレークポイントには触らない。今のブレークポイントは、動いているプロセスに置いたクラスタ全体の1組（`usecase.Breakpoints`）で、`Goal.Breakpoints` は場所を残すだけ。

- 案A: UI が置き直す。ゴールを開くと、UI が今のブレークポイントを外し（`ClearBreakpoint`）、ゴールの場所に置く（`SetBreakpoint`）。置く・外すたびに、UI が `UpdateGoal` でゴールの場所も書き換える。バックエンドの変更はない。2つの呼び出しがずれると、置いた場所とゴールの記録が食い違う。ブラウザのタブを2つ開くと、別のゴールの置き直しが混ざる。
- 案B: バックエンドが「今のゴール」を持つ。ゴールを開くと（新しい rpc）、バックエンドが今のブレークポイントを外して、ゴールの場所に置き直す。`SetBreakpoint` と `ClearBreakpoint` は、今のゴールの場所も一緒に書き換える。動いていないコンポーネントの場所は、起動したときに置く（`usecase.Breakpoints.Follow` と同じ流れ）。案1でバックエンドに置いた理由（ゴールとブレークポイントを結ぶ）に合う。`usecase.Goals` と `usecase.Breakpoints` を結ぶ変更が要る。

案B に決めた（2026-12-20、本人）。食い違いが起きる場所をバックエンドの1か所にまとめられる。

### UpdateGoal とブレークポイント

`UpdateGoal` は `breakpoints` を使わず、前のままにする（PR #694）。ブレークポイントの場所を変えるのは、ゴールを開いて（`OpenGoal`）`SetBreakpoint` と `ClearBreakpoint` を呼んだときだけにする。UI がゴールの文やメモを保存するときに古い場所を送っても、置いた場所とゴールの記録が食い違わない。

### 動いていないコンポーネントの場所を、開いたゴールにあとから足す（決定: 案1を「準備中」で返す形にしたもの）

#694 の時点では、今のゴールがあっても、動いていないコンポーネントに `SetBreakpoint` すると `failed_precondition` を返していた（`usecase.Breakpoints.Set` が `domain.ErrNotReady` を返す）。そのため、クラスタを起動する前に、ゴールにブレークポイントの場所を足せなかった。

- 案1: 今のゴールがあるときは、`SetBreakpoint` が動いていないコンポーネントでも場所を覚えて返し、ゴールに足す。起動したときに置く（`OpenGoal` で動いていないコンポーネントの場所を覚えるのと同じ流れ）。今のゴールがないときは今のまま `failed_precondition` を返す。
- 案2: `GoalService` に場所を足す rpc を別に足す。UI は、コンポーネントが動いているかで呼ぶ rpc を変える。
- 案3: `UpdateGoal` で `breakpoints` を受け付ける。上の「UpdateGoal とブレークポイント」と食い違う。

案1に決めた（2026-12-20、本人）。ただし、成功とだけ返すと、まだ置けていないことが読む画面に出ないので、ブレークポイントに状態を持たせて「準備中」で返す（本人の提案）。

- `Breakpoint` に `state` と `error` を足す。`state` は次の3つ。
  - `pending`（準備中）: 場所を覚えたが、コンポーネントが動いていないので、まだ置いていない。
  - `set`（設定済み）: 動いているプロセスに置いた。
  - `failed`（失敗）: 置こうとして置けなかった（ビルドし直して行が合わないなど）。`error` に理由を入れる。次に置こうとするとき（コンポーネントの起動、`OpenGoal`）までこの状態のままにする。
- 今のゴールがあるときは、動いていないコンポーネントへの `SetBreakpoint` が場所を覚えて `pending` で返し、ゴールに足す。今のゴールがないときは今のまま `failed_precondition` を返す。動いているコンポーネントに置けなかったときは、今のとおり誤りを返し、ゴールにも足さない（その場で直せるため）。
- コンポーネントが起動して置けたら `set` に、置けなかったら `failed` に変わる。止まったら `pending` に戻る。状態が変わったブレークポイントは、新しいイベント `breakpoint-changed`（data は `Breakpoint`）で画面に知らせる。
- `usecase.Breakpoints` に「動いていなければ置かずに覚える」入口（`Prepare`）を足し、`usecase.GoalBreakpoints.Set` が今のゴールがあるときに使う。port の interface は変えない。

### 同じゴールを2つのタブから書き換えたとき（決定: 楽観ロック）

`UpdateGoal` はゴールを丸ごと置き換えるので、2つのタブで同じゴールを開いて保存すると、あとから保存したほうだけが残っていた（後勝ち）。先に保存したメモが、知らせなしに消える。

- 案1: 後勝ちのままにする。ローカルで1人が使うので起きにくい。
- 案2: 楽観ロック（CAS）。読んだときの版を保存に添え、今の版と同じときだけ書き換える。違えば書き換えずに `aborted` を返す。
- 案3: CRDT（Yjs など）。2つのタブの書き換えをどちらも残して合わせる。

案2 に決めた（2026-12-20、本人）。案3 は、バックエンドも書き手（今のゴールのブレークポイントの場所を書き換える）なので Go の側にも Yjs と互換の実装が要り、ほかの言語への移植も重くなる。本人は Yjs を使いたくないが、あとで自作の CRDT に挑戦したいので、競合の扱いを1つの部品に閉じ込めて、替えられる形にする。

決めたこと:

- 競合の扱いは `usecase.GoalConcurrency`（`Revision` と `Merge` の2つ）に閉じ込める。今の実装は `usecase.CASGoals`。`usecase.Goals.Update` は、排他（`sync.Mutex`）を持って、置き場から今のゴールを読み、`Merge(読んだ版, 今のゴール, 送られたゴール)` の結果を置き場に書く。`CASGoals.Merge` は、版が違えば `domain.ErrConflict`（画面の API では `aborted`、誤りの種類の名前は `conflict`）を返す。
- 版は `ui.proto` の `Goal.revision`（文字列）で返し、画面は読んだときの値を `UpdateGoalRequest.revision` にそのまま添える。画面は版を読んだり比べたりしない。空の版は `invalid_argument`。
- `CASGoals` の版は、`UpdateGoal` で書き換える項目（ID、作った時刻と書き換えた時刻、ブレークポイントの場所を除くすべて）の SHA-256。置き場に版の番号を残さないので、port の interface（`port.GoalStore`）と保存の形式は変えない。
  - `updated_at` や番号にしない理由: 今のゴールでブレークポイントを置く・外すと、バックエンドがゴールのブレークポイントの場所を書き換える（案B）。`updated_at` や番号ではそのたびに版が変わり、横のパネルでブレークポイントを置いてからメモを保存すると競合になる。中身のハッシュなら、`UpdateGoal` が書き換えない項目の変化では版が変わらない。
  - 中身が同じなら版も同じなので、ほかのタブが書き換えて元に戻したゴールには、古い版でも書ける（ABA）。そのときは今の中身が読んだ中身と同じなので、失われる書き換えはない。
  - 比べて書くところはプロセスの中の `sync.Mutex` で1回の操作にする。置き場（`goalstore/file`）は、もとから一時ファイルに書いて fsync してから rename し、ディレクトリも fsync する（`atomicfile`）。Create、Update、Delete は `.lock` の flock で排他にしている。ここは変えない。
- 画面: 保存で `aborted` が返ったら、書きかけの欄はそのままにして「ほかのタブで保存されています」の知らせと「読み直す」のボタンを出す。読み直すと、書きかけの内容を捨てて、保存された内容で欄を作り直す。書きかけを写せるよう、自動では読み直さない。

CRDT に替えるとき:

- `GoalConcurrency` を満たす実装を作り、`cmd/kaidoku-dev` で `usecase.GoalsConfig.Concurrency` に渡す。`Merge` が競合を返さずに `current` と `proposed` を合わせたゴールを返せば、画面の API と画面はそのまま動く（`aborted` が返らなくなるだけ）。版の中身（たとえばベクトル時計）も実装が決める。
- `Merge` は読んだ版の中身を引数に持たない。3方向のマージや操作の記録が要る CRDT では、その実装が版ごとの中身か操作の記録を持つ（今の `Goals` の排他の中で呼ぶので、実装は排他を持たなくてよい）。記録を置き場に残すなら、そのときに拡張点（port、契約テスト、偽の実装）を足す。
- メモの文字単位の合わせ方（RGA などの列の CRDT）にすると、丸ごとの中身ではなく操作を送る形になり、`UpdateGoal` の形が変わる。その場合は新しい rpc を足す。
- 今は `UpdateGoal` がトレースとステップのメモも書き換えるので、版にもこれらを入れている。バックエンドがこれらを書き換えるようになったら、ブレークポイントやスナップショット（下の「スナップショットをゴールに結ぶ」）と同じく `UpdateGoal` では使わない項目にして、版からも外す。

### スナップショットをゴールに結ぶ（決定: 案1）

ゴールのページの横のパネルの「スナップショット」タブは、PR #698 の時点ではクラスタ全体のスナップショットを出していた。`domain.Goal.Snapshots` はあったが、バックエンドで書くところがなかった。

- 案1: 画面がゴールの ID を添える。`TakeSnapshotRequest` に `goal_id` を足し、バックエンドがそのゴールの `snapshots` に足す。タブにはそのゴールのものだけを出す。2つのタブで別のゴールを開いていても混ざらない。
- 案2: バックエンドの今のゴール（案B）に足す。`TakeSnapshotRequest` は変えない。2つのタブで別のゴールを開くと最後に開いた方に入り、クラスタのページから取ったものも今のゴールに入る。
- 案3: トレースを通して結ぶ。ゴールにはトレースだけを結び、スナップショットはトレースに付けたマーク（0011）から引く。記録していないとき（送る前など）に取ったものはゴールに結ばれない。ゴールとトレースを結ぶ処理が先に要り、`Goal.Snapshots` を外すので domain の変更になる。

案1 に決めた（2026-12-20、本人）。ブレークポイントと違い、スナップショットはクラスタで1組と決まったものではないので、どのゴールのものかを画面が渡せる。

決めたこと:

- `TakeSnapshot` は `goal_id` を添えると、ダンプを取る前にゴールがあるかを確かめ（なければ `not_found`）、取ったあとでそのゴールの `snapshots` に足す（`usecase.Snapshotting`）。足せなかったときは、トレースのマークと同じく、スナップショットを目録に残して誤りを返す。
- `ListSnapshots` は `goal_id` を添えると、そのゴールの `snapshots` のうち目録にあるものだけを、取った時刻の新しいものから返す（`usecase.SnapshotCatalog`）。
- `DeleteSnapshot` は、ダンプを消したあとで、持っているすべてのゴールの `snapshots` から外す（`usecase.SnapshotCatalog`）。外せなかったゴールが残っても、目録にない ID は一覧に出ない。
- `UpdateGoal` は `snapshots` を使わず前のままにし、版（`CASGoals`）からも外す。スナップショットを取ったあとでメモを保存しても競合にならない。
- port の interface と domain の型は変えない。ゴールを消しても、スナップショットは消さない（クラスタのスナップショットのページに残る）。
- 入れないこと: 詳しく記録する関数のスナップショット（キャプチャ）をゴールに結ぶこと、送信したトレースをゴールに結ぶこと。別に決める。

### PR の分け方（小さく、毎回動く状態でマージする）

1. interface（domain の型、port、契約テスト、偽の実装）。本人の確認が要る
2. 置き場の adapter（`goalstore/file`。保存の形は .proto で定義し、protojson で書く）
3. cmd に組み込む（使う側ができる 4 と同じ PR にした）
4. ユースケースと画面の API（ui.proto は1本ずつ）
5. UI: ゴールの一覧と画面、横のパネルのタブをゴールごとにする
6. メニューの「ゴール」のまとまりから、ブレークポイントとスナップショットを外す
