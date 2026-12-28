package domain

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"time"
)

// CorrelationKeyKind は関連付けのキーの種類。
type CorrelationKeyKind string

const (
	KeyResourceVersion CorrelationKeyKind = "resourceVersion"
	KeyWorkqueueKey    CorrelationKeyKind = "workqueue-key"
	KeyGoroutine       CorrelationKeyKind = "goroutine"
	KeyAuditID         CorrelationKeyKind = "audit-id"
	KeyUID             CorrelationKeyKind = "uid"
	// KeyServicePort と KeyEndpoint は、Service へのアクセス（Access）と kube-proxy の書き込みをつなぐキー
	// （FlowFacts.Keys）。
	KeyServicePort CorrelationKeyKind = "service-port"
	KeyEndpoint    CorrelationKeyKind = "endpoint"
)

// CorrelationKey は関連付けのキー。関連付けの根拠として UI に表示する。
type CorrelationKey struct {
	Kind  CorrelationKeyKind
	Value string
}

// ObservationGroup は、1回の処理にまとまった観測の組。Indices は CorrelationRule.Merges に渡した観測の添字。
type ObservationGroup struct {
	Indices []int
	Key     CorrelationKey
}

// ObservationLink は、観測どうしの関連付け。From と To は CorrelationRule.Select に渡した観測の添字。
// Basis は CorrelationRule.Link が返した根拠。
type ObservationLink struct {
	From, To int
	Basis    []CorrelationKey
}

// TraceID はトレースの ID。
type TraceID string

// StepID はトレースの中のステップの ID。記録するとき（usecase.Recorder）は、届いた順に s1、s2… と振る。アクセスと捨てた数の
// 通知も、同じ番号の並びを使う。画面はこの番号でステップを呼び、StepIDs のない StepRange を読むときの順にも使う。
type StepID string

// SubmittedObject は、トレースのきっかけになった送信。
type SubmittedObject struct {
	GVK       GroupVersionKind
	Namespace string
	Name      string
	Operation Operation
}

// TraceHeader はトレースを作るときに決まる情報。
type TraceHeader struct {
	Object SubmittedObject
	// Source は、トレースを代表する参照先。コンポーネントごとに参照先が違うときは、最も多くの
	// コンポーネントが使うリポジトリの、最も多くが使うコミットのもの。
	Source ResolvedSource
	// Sources は、コンポーネントの名前ごとの、記録を始めたときに動いていたビルドの参照先。コンポーネントごとに別のバージョンを
	// 選べるので（docs/decisions/0036-dynamic-capabilities.md）、どのバージョンの組み合わせのトレースかを見分けるのに使う。
	// 保存形式のバージョン 6 までのトレースには残っていないので、nil になる。
	Sources  map[ComponentName]ResolvedSource
	Settings map[ComponentName]Settings
	// Edits は、コンポーネントの名前ごとの、ビルドに重ねた書き換えのバージョン（BuildSource.Edit、
	// docs/decisions/0029-source-edit-versions.md）。バージョンを重ねずにビルドしたコンポーネントは入れない。
	// 同じゴールを書き換えの前と後で動かしたトレースを見分けて比べるのに使う。
	Edits map[ComponentName]EditVersionID
	// Unplaced は、コンポーネントの名前ごとの、記録を始めたときに参照先のソースに置けなかったので観測しなかった組み込みの
	// 定義、条件が読む項目がビルドしたバイナリにないので観測しなかった定義（FitProbes）、追跡の方式が断った定義
	// （UnplacedRejected）と、その理由（#786）。置けなかった定義がないコンポーネントは入れない。トレースを見る人に、その
	// バージョンで観測しなかった処理と、弱くなった関連付けを知らせるのに使う。記録を始めたあとにアタッチしたプロセスの分は
	// 入れない（TraceResult.Unplaced）。
	Unplaced map[ComponentName][]UnplacedProbe
	// MissingValues は、コンポーネントの名前ごとの、観測はするが、読む項目がビルドしたバイナリにないので取り出さなかった値と
	// 理由。取り出さなかった値がないコンポーネントは入れない。Unplaced と同じく、記録の途中にアタッチしたプロセスの分は
	// 入れない。
	MissingValues map[ComponentName][]MissingValue
	// Startup は、コンポーネントの起動を最初から記録したトレース（docs/decisions/0037-hold-at-start.md）で、その操作で起動する
	// コンポーネントの名前（起動の順。途中で失敗すると、起動しなかったものも入る）。起動の記録でなければ空。起動の記録には
	// 送信したオブジェクトがなく（Object は空）、送信したデータに関係する処理に絞らない。この項目を足す前の起動の記録では空なので、Object も Startup も空なら、起動の記録かどうかは分からない。
	Startup []ComponentName
	// Exited は、記録を始めたときにプロセスが終わっていたので、飛ばして記録を始めたコンポーネントの名前（起動の順）。なければ空。
	// 記録の途中に起動し直すと、そのあとのステップは入る（Trace.Restarts にマークがある）。Sources、Settings、Edits には、終わる前の
	// プロセスのものを入れる。この項目を足す前は、終わったコンポーネントがあると記録を始められなかったので、前のトレースでは空。
	Exited []ComponentName
	// StartedAt は送信した時刻。起動の記録では、最初のコンポーネントを動かす直前の時刻。
	StartedAt time.Time
}

// Step はトレースのステップ。引数とローカル変数の値は大きくなりうるので StepValues に分けて保存する。
type Step struct {
	ID        StepID
	Probe     ProbeID
	Component ComponentName
	Kind      string
	Function  string
	Goroutine GoroutineID
	Time      time.Time
	Stack     []Frame
	Keys      []CorrelationKey
	// Extracted は、観測する箇所で取り出した値（Event.Extracted、名前から値）。読めなかった値は空の文字列にする。
	// この項目を足す前に記録したトレースと、値を取り出さない箇所のステップでは空。
	Extracted map[string]string
}

// StepValues はステップのスタックの各フレームの値。Step.Stack と同じ順に並べる。
type StepValues struct {
	Frames []FrameValues
}

// Link はステップどうしの関連付け。Basis は根拠になった値で、空にしない。
type Link struct {
	From  StepID
	To    StepID
	Rule  string
	Basis []CorrelationKey
}

// MergeGroup は、workqueue などで1回の処理にまとまったステップの組。
type MergeGroup struct {
	Steps []StepID
	Key   CorrelationKey
}

// TraceResult はトレースを完了するときに決まる情報。
type TraceResult struct {
	Links  []Link
	Merges []MergeGroup
	// Uncorrelated は「関連付けられなかった処理」に出すステップ。関連付けにもまとまりにも入らないステップを入れる。
	// 捨てた数の通知（Trace.Losses）は入れない。送信したデータに関係する処理に絞ったときは、関係するが、
	// 送信したオブジェクトを起点にたどれなかったステップも入れる（観測する箇所を外して鎖が切れたときなど。
	// その場合は関連付けやまとまりにも入っていることがある）。
	Uncorrelated []StepID
	// Unrelated は、送信したデータに関係しないとみなしたステップ（docs/decisions/0016-trace-filtering.md の決まり）。
	// ステップは保存したまま残し、取り出しと表示ではデフォルトで出さない。絞らなかったときは空。
	Unrelated []StepID
	// Origin は、送信したオブジェクトが分からない記録で、関係する処理に分ける基準にしたオブジェクト。送信したオブジェクトを
	// 基準にしたとき、分けなかったとき、この項目を足す前に記録したトレースでは nil。
	Origin *TraceOrigin
	// Captures は、記録の途中に詳しく記録する関数の入口で取ったスナップショットのマーク。At の古いものから並べる。
	Captures []CaptureMark
	// CaptureSkips は、入口に当たったがスナップショットを取らなかったマーク。At の古いものから並べる。
	CaptureSkips []CaptureSkipMark
	Overhead     *Overhead
	// StartError は、起動の記録（TraceHeader.Startup）で、起動の操作が失敗したときの理由。成功したとき、起動が終わる前に
	// 記録を終えたとき、起動の記録でないときは空。
	StartError string
	// SubmitFailure は、記録を始めた送信が失敗したこと。成功したとき、送信で始めた記録でないとき、この項目を足す前に記録した
	// トレースでは nil（#969）。
	SubmitFailure *SubmitFailure
	// Unplaced は、記録を始めたあとにアタッチした（起動の記録の続くコンポーネント、起動し直し）か定義を替えたことで、観測しない
	// 定義が TraceHeader.Unplaced から変わったコンポーネントの、観測しなかった定義と理由のすべて。途中で観測を始めた（直した）定義と
	// 途中で外した定義も、その時刻（UnplacedProbe.Until）と一緒に残す。変わったコンポーネントがなければ nil。2026-12-23 より前に
	// 記録したトレースは、最後に置いたときの観測しない定義だけを持つ（途中で直した定義は入れず、なくなれば空で入れる）。
	Unplaced map[ComponentName][]UnplacedProbe
	// Interrupted は、記録しているバックエンドが止まるか、トレースを保存できなくなって、記録が途中で終わったこと。そのあとの処理のステップは
	// 残っていない。バックエンドが止まったときは、完了するまでメモリにだけある Captures、CaptureSkips、Overhead、StartError、
	// SubmitFailure、Unplaced も残っていない。
	Interrupted bool
	// FinishedAt は、記録を終えた時刻。Interrupted なら、最後に記録したものの時刻（分からなければゼロ値）。
	FinishedAt time.Time
}

// SubmitFailure は、記録を始めた送信の失敗。
type SubmitFailure struct {
	// Reason は、送信先が返した理由（表示用）。
	Reason string
	// OutcomeUnknown は、時間切れなどで、オブジェクトが作られた（変わった）かどうかが分からないこと。false なら確かに断られた。
	OutcomeUnknown bool
}

// TraceOrigin は、記録の中で最初に作られたオブジェクトと、それを作ったステップ
// （docs/decisions/0016-trace-filtering.md）。どのオブジェクトを基準に分けたかを、見る人に知らせるのに使う。
type TraceOrigin struct {
	Step StepID
	// Namespace は、名前空間に属さないオブジェクトでは空。
	Namespace string
	Name      string
}

// SnapshotMark は、トレースを記録している途中に取ったスナップショットのマーク（docs/decisions/0011-snapshot-storage.md の案「マーク1」）。
// ステップと同じ時間の軸に並べて表示する。ダンプの中身はスナップショットの目録（port.Snapshots）の側にあり、
// トレースを人に渡したときにも、どこで瞬間を取ったかが分かるようにマークだけを持つ。
type SnapshotMark struct {
	ID SnapshotID
	// TakenAt は、スナップショットを取った時刻（Snapshot.TakenAt）。
	TakenAt time.Time
}

// RestartReason は、記録の途中にコンポーネントを起動し直した理由。
type RestartReason string

const (
	// RestartLeaderLost は、Delve で止めているあいだにリーダーを失って自分で終わったコンポーネントを、
	// エージェントが起動し直したこと（docs/decisions/0005 の案C）。
	RestartLeaderLost RestartReason = "leader-lost"
	// RestartUnrecorded は、記録の途中に、利用者がコンポーネントをビルドし直したか、クラスタを起動し直したこと。新しいプロセスは
	// 参照先、設定値、書き換えがトレースの見出しと違いうるので、記録に入れない（docs/decisions/0037-hold-at-start.md の4）。
	// ほかの理由と違い、マークの後に、そのコンポーネントのステップはない。
	RestartUnrecorded RestartReason = "unrecorded"
)

// RestartMark は、記録の途中にコンポーネントを起動し直したマーク（#124）。ステップと同じ時間の軸に並べて表示し、
// その前後でプロセスが入れ替わったこと（マークの前後のステップは別のプロセスのもの）を読む人に知らせる。
type RestartMark struct {
	Component ComponentName
	// At は、起動し直した時刻。
	At     time.Time
	Reason RestartReason
}

// TraceAccess は、トレースの中の Service へのアクセス（Access）。ステップとは別の型で持つ
// （docs/decisions/0030-service-access-events.md の案D）。ID はステップと同じ StepID の空間に置き、関連付け、まとまり、
// TraceResult.Uncorrelated、TraceResult.Unrelated から指せる。ステップと同じ時間の軸に並べて表示する。
type TraceAccess struct {
	ID     StepID
	Access Access
}

// TraceLoss は、トレースの中の捨てた数の通知（LostEvents）。追跡の方式か接続の観測が、読み手の遅れで溜めきれずに
// 捨てたか、すべて届いたかを確かめられなかったイベントの数を表す（docs/decisions/0032-lost-events-sum-type.md）。観測ではないので、ステップとは別の型で
// 持つ。ID はステップと同じ StepID の空間に置き、記録した位置を残す。関連付け、まとまり、TraceResult.Uncorrelated、
// TraceResult.Unrelated からは指さない。ステップと同じ時間の軸に並べて表示する。
type TraceLoss struct {
	ID   StepID
	Lost LostEvents
}

// Trace は保存したトレース。Result が nil のトレースは記録の途中。
type Trace struct {
	ID     TraceID
	Header TraceHeader
	Steps  []Step
	// Snapshots は、記録の途中に取ったスナップショットのマーク。足した順に並べる。
	Snapshots []SnapshotMark
	// Restarts は、記録の途中にコンポーネントを起動し直したマーク。足した順に並べる。
	Restarts []RestartMark
	// Accesses は、記録の途中に観測した Service へのアクセス。足した順に並べる。
	Accesses []TraceAccess
	// Losses は、記録の途中に届いた捨てた数の通知。足した順に並べる。
	Losses []TraceLoss
	// CaptureDeletions は、Result.Captures のマークが指すスナップショットを消した記録。足した順に並べる。完了した
	// あとにも足す。
	CaptureDeletions []CaptureDeletion
	Result           *TraceResult
}

// TraceSummary はトレースの一覧に出す要約。
type TraceSummary struct {
	ID     TraceID
	Object SubmittedObject
	// Commit は、トレースを代表する参照先（TraceHeader.Source）のコミット。
	Commit string
	// Commits は、コンポーネントの名前ごとのコミット（TraceHeader.Sources）。残っていないトレースでは nil。
	Commits   map[ComponentName]string
	StartedAt time.Time
	// FinishedAt は完了した時刻。記録の途中なら時刻のゼロ値。
	FinishedAt time.Time
	StepCount  int
	Finished   bool
	// Interrupted は TraceResult.Interrupted のコピー。Finished のときだけ true になる。
	Interrupted bool
	// SubmitFailed は、記録を始めた送信が失敗したか（TraceResult.SubmitFailure があるか）。Finished のときだけ true になる。
	SubmitFailed bool
	// StartFailed は、起動の記録で、起動の操作が失敗したか（TraceResult.StartError があるか）。Finished のときだけ true になる。
	StartFailed bool
	// Edits は TraceHeader.Edits のコピー（docs/decisions/0029-source-edit-versions.md）。どのバージョンで動いたトレースかを、
	// ステップを読まずに一覧から引くのに使う。
	Edits map[ComponentName]EditVersionID
	// Startup は TraceHeader.Startup のコピー。送信したオブジェクトのないトレースを、一覧で見分けるのに使う。
	Startup []ComponentName
}

// TraceFilter はトレースの一覧の絞り込み。ゼロ値の項目は絞り込みに使わない。
type TraceFilter struct {
	Kind string
	// Commit は、代表の参照先か、どれかのコンポーネントの参照先がこのコミットのトレースに絞る。
	Commit string
	Since  time.Time
}

// Matches は要約が絞り込みの条件に合うかを返す。
func (f TraceFilter) Matches(s TraceSummary) bool {
	if f.Kind != "" && s.Object.GVK.Kind != f.Kind {
		return false
	}
	if f.Commit != "" && !s.usesCommit(f.Commit) {
		return false
	}
	if !f.Since.IsZero() && s.StartedAt.Before(f.Since) {
		return false
	}
	return true
}

// usesCommit は、代表の参照先か、どれかのコンポーネントの参照先が commit かを返す。
func (s TraceSummary) usesCommit(commit string) bool {
	if s.Commit == commit {
		return true
	}
	for _, c := range s.Commits {
		if c == commit {
			return true
		}
	}
	return false
}

// Commits は、コンポーネントの名前ごとのコミット（Sources の Commit）を返す。Sources が空なら nil。
func (h TraceHeader) Commits() map[ComponentName]string {
	if len(h.Sources) == 0 {
		return nil
	}
	out := make(map[ComponentName]string, len(h.Sources))
	for name, s := range h.Sources {
		out[name] = s.Commit
	}
	return out
}

// Summarize はトレースの要約を作る。
func (t Trace) Summarize() TraceSummary {
	s := TraceSummary{
		ID:        t.ID,
		Object:    t.Header.Object,
		Commit:    t.Header.Source.Commit,
		Commits:   t.Header.Commits(),
		StartedAt: t.Header.StartedAt,
		StepCount: len(t.Steps),
		Edits:     maps.Clone(t.Header.Edits),
		Startup:   slices.Clone(t.Header.Startup),
	}
	if t.Result != nil {
		s.Finished = true
		s.FinishedAt = t.Result.FinishedAt
		s.Interrupted = t.Result.Interrupted
		s.SubmitFailed = t.Result.SubmitFailure != nil
		s.StartFailed = t.Result.StartError != ""
	}
	return s
}

// Validate は、トレースの関連付けがステップと矛盾しないかを確かめる。
// ステップ、アクセス（Accesses）、捨てた数の通知（Losses）は同じ ID の空間に置くので、ID が重なればエラーとする。
// 関連付け、まとまり、Uncorrelated、Unrelated、Origin は、ステップとアクセスを指せ、捨てた数の通知を指せない。
// 根拠のない関連付け、存在しないステップへの参照、2つ未満のステップのまとまり、Uncorrelated と Unrelated の両方に
// 入ったステップもエラーとする。
func (t Trace) Validate() error {
	if t.Result == nil {
		return nil
	}
	ids, losses, err := t.idSpace()
	if err != nil {
		return err
	}
	refer := func(id StepID) error {
		switch {
		case losses[id]:
			return fmt.Errorf("refers to the lost events %s", id)
		case !ids[id]:
			return fmt.Errorf("refers to an unknown step %s", id)
		}
		return nil
	}
	for _, l := range t.Result.Links {
		if len(l.Basis) == 0 {
			return fmt.Errorf("link %s -> %s has no basis", l.From, l.To)
		}
		if err := cmp.Or(refer(l.From), refer(l.To)); err != nil {
			return fmt.Errorf("link %s -> %s %w", l.From, l.To, err)
		}
	}
	for _, m := range t.Result.Merges {
		if len(m.Steps) < 2 {
			return fmt.Errorf("merge group with key %v has fewer than 2 steps", m.Key)
		}
		for _, id := range m.Steps {
			if err := refer(id); err != nil {
				return fmt.Errorf("merge group %w", err)
			}
		}
	}
	if o := t.Result.Origin; o != nil {
		if err := refer(o.Step); err != nil {
			return fmt.Errorf("origin %s/%s %w", o.Namespace, o.Name, err)
		}
	}
	uncorrelated := make(map[StepID]bool, len(t.Result.Uncorrelated))
	for _, id := range t.Result.Uncorrelated {
		if err := refer(id); err != nil {
			return fmt.Errorf("uncorrelated list %w", err)
		}
		uncorrelated[id] = true
	}
	for _, id := range t.Result.Unrelated {
		if err := refer(id); err != nil {
			return fmt.Errorf("unrelated list %w", err)
		}
		if uncorrelated[id] {
			return fmt.Errorf("step %s is in both the uncorrelated and the unrelated lists", id)
		}
	}
	return nil
}

// idSpace は、関連付けから指せる ID（ステップとアクセス）と、捨てた数の通知の ID を返す。ID が重なればエラーを返す。
func (t Trace) idSpace() (ids, losses map[StepID]bool, err error) {
	ids = make(map[StepID]bool, len(t.Steps)+len(t.Accesses))
	for _, s := range t.Steps {
		ids[s.ID] = true
	}
	for _, a := range t.Accesses {
		if ids[a.ID] {
			return nil, nil, fmt.Errorf("access %s has the same ID as another step or access", a.ID)
		}
		ids[a.ID] = true
	}
	losses = make(map[StepID]bool, len(t.Losses))
	for _, l := range t.Losses {
		if ids[l.ID] || losses[l.ID] {
			return nil, nil, fmt.Errorf("lost events %s have the same ID as another step, access or lost events", l.ID)
		}
		losses[l.ID] = true
	}
	return ids, losses, nil
}

// Repetition は、同じ観測する箇所（コンポーネントと Probe）を、同じ workqueue のキーについて2回以上通ったステップの組。
// controller の sync のように繰り返したステップの、繰り返しの回数（Steps の数）の表示に使う。
type Repetition struct {
	Component ComponentName
	Probe     ProbeID
	// Key は繰り返した処理の workqueue のキー（KeyWorkqueueKey の値）。
	Key string
	// Steps は、Trace.Steps の順のステップの ID。2つ以上ある。
	Steps []StepID
}

// Repetitions は、同じ観測する箇所を同じ workqueue のキーについて2回以上通ったステップの組を、組の最初の
// ステップの順に返す。同じ箇所でも別のキー（別の対象）の処理は繰り返しではないので、キーごとに組を分ける。
// workqueue のキーを持たないステップ（kube-apiserver の書き込みや etcd の put など）は数えない。
func (t Trace) Repetitions() []Repetition {
	type point struct {
		component ComponentName
		probe     ProbeID
		key       string
	}
	index := map[point]int{}
	var groups []Repetition
	for _, s := range t.Steps {
		key, ok := s.Key(KeyWorkqueueKey)
		if !ok {
			continue
		}
		p := point{s.Component, s.Probe, key}
		i, seen := index[p]
		if !seen {
			i = len(groups)
			index[p] = i
			groups = append(groups, Repetition{Component: s.Component, Probe: s.Probe, Key: key})
		}
		groups[i].Steps = append(groups[i].Steps, s.ID)
	}
	var out []Repetition
	for _, g := range groups {
		if len(g.Steps) >= 2 {
			out = append(out, g)
		}
	}
	return out
}

// Key は、ステップの関連付けのキーのうち kind の種類の最初の値を返す。なければ false を返す。
func (s Step) Key(kind CorrelationKeyKind) (string, bool) {
	for _, k := range s.Keys {
		if k.Kind == kind {
			return k.Value, true
		}
	}
	return "", false
}
