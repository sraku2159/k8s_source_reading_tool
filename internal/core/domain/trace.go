package domain

import (
	"fmt"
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

// StepID はトレースの中のステップの ID。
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
	Object   SubmittedObject
	Source   ResolvedSource
	Settings map[ComponentName]Settings
	// Edits は、コンポーネントの名前ごとの、ビルドに重ねた書き換えの版（BuildSource.Edit、
	// docs/decisions/0029-source-edit-versions.md）。版を重ねずにビルドしたコンポーネントは入れない。
	// 同じゴールを書き換えの前と後で動かしたトレースを見分けて比べるのに使う。
	Edits map[ComponentName]EditVersionID
	// StartedAt は送信した時刻。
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
	// Lost が 0 より大きいとき、このステップは観測の代わりに、この位置で追跡の方式が捨てたイベントの数を表す
	// （追跡か接続の観測が流した LostEvents）。ID、Component、Time だけを持つ。関連付けにもまとまりにも入れず、TraceResult.Uncorrelated に入れる。
	Lost int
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
	// Uncorrelated は「関連付けられなかった処理」に出すステップ。関連付けにもまとまりにも入らないステップと、
	// 捨てたイベントのステップ（Step.Lost）を入れる。送信したデータに関係する処理に絞ったときは、関係するが、
	// 送信したオブジェクトを起点にたどれなかったステップも入れる（観測する箇所を外して鎖が切れたときなど。
	// その場合は関連付けやまとまりにも入っていることがある）。
	Uncorrelated []StepID
	// Unrelated は、送信したデータに関係しないとみなしたステップ（docs/decisions/0016-trace-filtering.md の決まり）。
	// ステップは保存したまま残し、取り出しと表示ではデフォルトで出さない。絞らなかったときは空。
	Unrelated []StepID
	// Captures は、記録の途中に詳しく記録する関数の入口で取ったスナップショットのマーク。At の古いものから並べる。
	Captures []CaptureMark
	// CaptureSkips は、入口に当たったがスナップショットを取らなかったマーク。At の古いものから並べる。
	CaptureSkips []CaptureSkipMark
	Overhead     *Overhead
	FinishedAt   time.Time
}

// SnapshotMark は、トレースを記録している途中に取ったスナップショットのマーク（docs/decisions/0011-snapshot-storage.md の案「印1」）。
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
	Result   *TraceResult
}

// TraceSummary はトレースの一覧に出す要約。
type TraceSummary struct {
	ID        TraceID
	Object    SubmittedObject
	Commit    string
	StartedAt time.Time
	// FinishedAt は完了した時刻。記録の途中なら時刻のゼロ値。
	FinishedAt time.Time
	StepCount  int
	Finished   bool
}

// TraceFilter はトレースの一覧の絞り込み。ゼロ値の項目は絞り込みに使わない。
type TraceFilter struct {
	Kind   string
	Commit string
	Since  time.Time
}

// Matches は要約が絞り込みの条件に合うかを返す。
func (f TraceFilter) Matches(s TraceSummary) bool {
	if f.Kind != "" && s.Object.GVK.Kind != f.Kind {
		return false
	}
	if f.Commit != "" && s.Commit != f.Commit {
		return false
	}
	if !f.Since.IsZero() && s.StartedAt.Before(f.Since) {
		return false
	}
	return true
}

// Summarize はトレースの要約を作る。
func (t Trace) Summarize() TraceSummary {
	s := TraceSummary{
		ID:        t.ID,
		Object:    t.Header.Object,
		Commit:    t.Header.Source.Commit,
		StartedAt: t.Header.StartedAt,
		StepCount: len(t.Steps),
	}
	if t.Result != nil {
		s.Finished = true
		s.FinishedAt = t.Result.FinishedAt
	}
	return s
}

// Validate は、トレースの関連付けがステップと矛盾しないかを確かめる。
// ステップとアクセス（Accesses）は同じ ID の空間に置くので、どちらから指してもよく、ID が重なれば誤りとする。
// 根拠のない関連付け、存在しないステップへの参照、2つ未満のステップのまとまりを誤りとする。
// 捨てたイベントのステップ（Step.Lost）を関連付けやまとまりに入れること、Uncorrelated に入れないことも誤りとする。
// Unrelated の存在しないステップへの参照と、Uncorrelated と Unrelated の両方に入ったステップも誤りとする
// （捨てたイベントのステップは Uncorrelated に入るので、Unrelated には入らない）。
func (t Trace) Validate() error {
	if t.Result == nil {
		return nil
	}
	ids := make(map[StepID]bool, len(t.Steps)+len(t.Accesses))
	lost := map[StepID]bool{}
	for _, s := range t.Steps {
		ids[s.ID] = true
		if s.Lost > 0 {
			lost[s.ID] = true
		}
	}
	for _, a := range t.Accesses {
		if ids[a.ID] {
			return fmt.Errorf("access %s has the same ID as another step or access", a.ID)
		}
		ids[a.ID] = true
	}
	for _, l := range t.Result.Links {
		if len(l.Basis) == 0 {
			return fmt.Errorf("link %s -> %s has no basis", l.From, l.To)
		}
		if !ids[l.From] || !ids[l.To] {
			return fmt.Errorf("link %s -> %s refers to an unknown step", l.From, l.To)
		}
		if lost[l.From] || lost[l.To] {
			return fmt.Errorf("link %s -> %s refers to a lost step", l.From, l.To)
		}
	}
	for _, m := range t.Result.Merges {
		if len(m.Steps) < 2 {
			return fmt.Errorf("merge group with key %v has fewer than 2 steps", m.Key)
		}
		for _, id := range m.Steps {
			if !ids[id] {
				return fmt.Errorf("merge group refers to an unknown step %s", id)
			}
			if lost[id] {
				return fmt.Errorf("merge group refers to a lost step %s", id)
			}
		}
	}
	for _, id := range t.Result.Uncorrelated {
		if !ids[id] {
			return fmt.Errorf("uncorrelated list refers to an unknown step %s", id)
		}
		delete(lost, id)
	}
	for _, s := range t.Steps {
		if lost[s.ID] {
			return fmt.Errorf("lost step %s is not in the uncorrelated list", s.ID)
		}
	}
	uncorrelated := make(map[StepID]bool, len(t.Result.Uncorrelated))
	for _, id := range t.Result.Uncorrelated {
		uncorrelated[id] = true
	}
	for _, id := range t.Result.Unrelated {
		if !ids[id] {
			return fmt.Errorf("unrelated list refers to an unknown step %s", id)
		}
		if uncorrelated[id] {
			return fmt.Errorf("step %s is in both the uncorrelated and the unrelated lists", id)
		}
	}
	return nil
}

// Repetition は、同じ観測する箇所（コンポーネントと Probe）を、同じ workqueue のキーについて2回以上通ったステップの組。
// controller の sync のように繰り返したステップの、繰り返しの回数（Steps の数）の表示に使う。
type Repetition struct {
	Component ComponentName
	Probe     ProbeID
	// Key は繰り返した処理の workqueue のキー（KeyWorkqueueKey の値）。
	Key string
	// Steps は記録した順のステップの ID。2つ以上ある。
	Steps []StepID
}

// Repetitions は、同じ観測する箇所を同じ workqueue のキーについて2回以上通ったステップの組を、組の最初の
// ステップの順に返す。同じ箇所でも別のキー（別の対象）の処理は繰り返しではないので、キーごとに組を分ける。
// workqueue のキーを持たないステップ（kube-apiserver の書き込みや etcd の put など）と、捨てたイベントの
// ステップ（Step.Lost）は数えない。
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
		if s.Lost > 0 || !ok {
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
