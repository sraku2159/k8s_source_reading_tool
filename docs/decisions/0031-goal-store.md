# 0031 ゴールの保存先と、ゴールの interface

- 状態: 決定（保存先は 2026-12-20 に本人が案1に決めた。interface は PR #690 で本人が確かめた。ゴールを切り替えたときのブレークポイントは 2026-12-20 に本人が案Bに決めた。動いていないコンポーネントの場所を足す方法は 2026-12-20 に本人が案1を「準備中」で返す形に決めた。2つのタブから書き換えたときの扱いは案のまま）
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

### 同じゴールを2つのタブから書き換えたとき（案）

`UpdateGoal` はゴールを丸ごと置き換えるので、2つのタブで同じゴールを開いて保存すると、あとから保存したほうだけが残る（後勝ち）。先に保存したメモが、黙って消える。

- 案1: 後勝ちのままにする。ローカルで1人が使うので起きにくい。
- 案2: 楽観ロック。`UpdateGoalRequest` に、読んだときの `updated_at` を入れる。置き場の今の `updated_at` と違えば `aborted` を返し、UI は「ほかのタブで書き換えられました」と出して読み直す。

推し: 案2。読む画面とゴールのページを別々のブラウザのタブで開くと、同じゴールを2つのタブで開くことになる。消えたメモは戻せない。比べるのは `usecase.Goals.Update` の中で、port の interface は変えない。`UpdateGoalRequest` の形が変わるので、本人が決めてから、バックエンドの PR で実装する。それまでの UI は、保存のたびに `GetGoal` で読み直すだけにする。

### PR の分け方（小さく、毎回動く状態でマージする）

1. interface（domain の型、port、契約テスト、偽の実装）。本人の確認が要る
2. 置き場の adapter（`goalstore/file`。保存の形は .proto で定義し、protojson で書く）
3. cmd に組み込む（使う側ができる 4 と同じ PR にした）
4. ユースケースと画面の API（ui.proto は1本ずつ）
5. UI: ゴールの一覧と画面、横のパネルのタブをゴールごとにする
6. メニューの「ゴール」のまとまりから、ブレークポイントとスナップショットを外す
