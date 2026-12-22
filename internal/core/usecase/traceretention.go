package usecase

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 古い版のトレースを消す決まり（docs/decisions/0029-source-edit-versions.md の案2）。
//
// トレースの「版」は、記録したときのコンポーネントごとのコミットと、コンポーネントごとの書き換えの版の組み合わせ
// （TraceSummary の Commit、Commits、Edits）。ある組み合わせが使われなくなった時刻は、その組み合わせで最後に記録したトレースの次に、別の組み合わせで記録を
// 始めた時刻とする。トレースの一覧だけから決まるので、どれがいつ消えるかを読み手が一覧から確かめられ、バックエンドを
// 起動し直しても変わらない。一番新しいトレースの組み合わせと、今動いているクラスタの組み合わせ（前の版に戻して
// ビルドし直したとき）は、使っている版とみなし、消さない。
//
// 使われなくなってから After がたったトレースのうち、どのゴールにも結んでいないもの（閉じたゴールを含む）を消す。
// トレースを消すときは、そのトレースのマークが指す、関数の入口で取ったスナップショットも消す。すべてのコンポーネントを
// 同じ瞬間に止めて取ったスナップショット（port.Snapshots）は、ゴールが ID を持つので消さない。

// DefaultTraceRetention は、版が使われなくなってからトレースを消すまでのデフォルトの日数。
// 0029 では 7日を例として挙げ、トレース1本の大きさを測ってから決めることにした。決まるまでの値として 7日を使う。
const DefaultTraceRetention = 7 * 24 * time.Hour

// TraceExpiry は、古い版のトレース1本と、それがいつ消えるか。
type TraceExpiry struct {
	Trace domain.TraceID
	// RetiredAt は、このトレースの版が使われなくなった時刻（別の版で記録を始めた時刻）。
	RetiredAt time.Time
	// ExpiresAt は、ゴールに結んでいなければ消す時刻（RetiredAt に After を足した時刻）。
	ExpiresAt time.Time
}

// RetentionPlan は、古い版のトレースを消す計画。どの並びも、トレースの一覧の順（StartedAt の新しいものから）。
type RetentionPlan struct {
	// Expired は、期限を過ぎ、ゴールに結んでいないので消すトレース。
	Expired []TraceExpiry
	// Pending は、まだ期限の前で、ゴールに結んでいないトレース。期限を過ぎたら消える（消える前に知らせるのに使う）。
	Pending []TraceExpiry
	// Kept は、古い版だが、ゴールに結んでいるので消さないトレース。
	Kept []TraceExpiry
}

// TraceVersion は、トレースを記録したときの版（コミットと、コンポーネントごとの書き換えの版）。Edits は書き換えた
// コンポーネントだけを持つ（domain.TraceHeader.Edits と同じ）。
type TraceVersion struct {
	// Commit は、トレースを代表する参照先のコミット。
	Commit string
	// Commits は、コンポーネントごとのコミット。保存形式のバージョン 6 までのトレースでは nil。
	Commits map[domain.ComponentName]string
	Edits   map[domain.ComponentName]domain.EditVersionID
}

// Equal は、2つの版が同じかを返す。
func (v TraceVersion) Equal(o TraceVersion) bool {
	return v.sameCommits(o) && maps.Equal(v.Edits, o.Edits)
}

// sameCommits は、どちらにもあるコンポーネントのコミットがすべて同じかを返す。片方にしかないコンポーネント（起動に失敗して
// 記録しなかったものなど）は比べない。どちらにもあるコンポーネントがなければ（コンポーネントごとのコミットが残っていない
// トレース）、代表のコミットで比べる。違うと言い切れないトレースを同じ版とみなし、使っている版のトレースを消さない。
func (v TraceVersion) sameCommits(o TraceVersion) bool {
	shared := false
	for name, commit := range v.Commits {
		other, ok := o.Commits[name]
		if ok && other != commit {
			return false
		}
		shared = shared || ok
	}
	return shared || v.Commit == o.Commit
}

func versionOf(s domain.TraceSummary) TraceVersion {
	return TraceVersion{Commit: s.Commit, Commits: s.Commits, Edits: s.Edits}
}

// PlanTraceRetention は、トレースの一覧 traces（port.TraceStore.List の順）、ゴールに結んだトレース linked、今動いている
// クラスタの版 running（分からなければ nil）、消すまでの時間 after、今の時刻 now から、消す計画を作る（純粋な関数）。
// 引数は書き換えない。
func PlanTraceRetention(traces []domain.TraceSummary, linked map[domain.TraceID]bool, running *TraceVersion, after time.Duration, now time.Time) RetentionPlan {
	retired := retiredAt(traces)
	var plan RetentionPlan
	for _, s := range traces {
		at, ok := retired[s.ID]
		if !ok || running != nil && running.Equal(versionOf(s)) {
			continue
		}
		e := TraceExpiry{Trace: s.ID, RetiredAt: at, ExpiresAt: at.Add(after)}
		switch {
		case linked[s.ID]:
			plan.Kept = append(plan.Kept, e)
		case now.Before(e.ExpiresAt):
			plan.Pending = append(plan.Pending, e)
		default:
			plan.Expired = append(plan.Expired, e)
		}
	}
	return plan
}

// retiredAt は、版が使われなくなったトレースと、その時刻を返す。traces は新しいものから並ぶので、同じ版のトレースの
// うち一番新しいもの（newest）のすぐ前（traces[newest-1]）が、その版を使わなくなった最初の記録になる。
func retiredAt(traces []domain.TraceSummary) map[domain.TraceID]time.Time {
	out := map[domain.TraceID]time.Time{}
	for i, s := range traces {
		newest := newestOfVersion(traces, i)
		if newest == 0 {
			continue // この版で一番新しく記録したトレースが、一覧で一番新しい。今も使っている版。
		}
		out[s.ID] = traces[newest-1].StartedAt
	}
	return out
}

// newestOfVersion は、traces[i] と同じ版で記録した、traces の中で一番新しいトレースの添字を返す。
func newestOfVersion(traces []domain.TraceSummary, i int) int {
	for j := range i {
		if sameVersion(traces[j], traces[i]) {
			return j
		}
	}
	return i
}

// sameVersion は、2つのトレースが同じ版で動いたかを返す。
func sameVersion(a, b domain.TraceSummary) bool {
	return versionOf(a).Equal(versionOf(b))
}

// TraceRetentionConfig は TraceRetention の入力。
type TraceRetentionConfig struct {
	// Traces はトレースの保存先。要る。
	Traces port.TraceStore
	// Goals は、トレースを結んだゴール。要る。
	Goals *Goals
	// Captures は、関数の入口で取ったスナップショットの目録。nil なら、トレースを消してもスナップショットは消さない
	// （関数の入口でスナップショットを取らない起動）。
	Captures port.CaptureStore
	// Running は、今動いているクラスタの版を返す。クラスタを起動していないなど、分からなければ false。nil なら
	// 分からないものとして扱う（一番新しいトレースの版だけを使っている版とみなす）。
	Running func() (TraceVersion, bool)
	// After は、版が使われなくなってから消すまでの時間。0 なら DefaultTraceRetention。負の値は誤り。
	After time.Duration
	// Now は今の時刻。nil なら time.Now。
	Now func() time.Time
}

// TraceRetention は、古い版のトレースを消すユースケース。起動したときと、記録を終えたときに Prune を呼ぶ。
type TraceRetention struct {
	traces   port.TraceStore
	goals    *Goals
	captures port.CaptureStore
	running  func() (TraceVersion, bool)
	after    time.Duration
	now      func() time.Time
}

// NewTraceRetention は TraceRetention を返す。入力に欠けがあれば error を返す。
func NewTraceRetention(cfg TraceRetentionConfig) (*TraceRetention, error) {
	switch {
	case cfg.Traces == nil:
		return nil, errors.New("trace retention: missing Traces")
	case cfg.Goals == nil:
		return nil, errors.New("trace retention: missing Goals")
	case cfg.After < 0:
		return nil, fmt.Errorf("trace retention: After %v is negative: %w", cfg.After, domain.ErrInvalidArgument)
	}
	after := cfg.After
	if after == 0 {
		after = DefaultTraceRetention
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	running := cfg.Running
	if running == nil {
		running = func() (TraceVersion, bool) { return TraceVersion{}, false }
	}
	return &TraceRetention{traces: cfg.Traces, goals: cfg.Goals, captures: cfg.Captures, running: running, after: after, now: now}, nil
}

// Plan は、今の時刻での消す計画を返す。何も消さない。
func (r *TraceRetention) Plan(ctx context.Context) (RetentionPlan, error) {
	traces, err := r.traces.List(ctx, domain.TraceFilter{})
	if err != nil {
		return RetentionPlan{}, fmt.Errorf("plan trace retention: %w", err)
	}
	linked, err := r.linked(ctx)
	if err != nil {
		return RetentionPlan{}, fmt.Errorf("plan trace retention: %w", err)
	}
	var running *TraceVersion
	if v, ok := r.running(); ok {
		running = &v
	}
	return PlanTraceRetention(traces, linked, running, r.after, r.now()), nil
}

// PruneResult は Prune の結果。
type PruneResult struct {
	// Deleted は消したトレース。
	Deleted []domain.TraceID
	// Captures は、消したトレースと一緒に消した、関数の入口のスナップショット。
	Captures []domain.CaptureID
	// Failed は、消せなかったトレースと、その理由。トレースは残っているので、次の Prune でまた試す。
	Failed map[domain.TraceID]error
}

// Prune は、Plan の Expired のトレースを消す。1本ずつ、消す直前にゴールに結んでいないかを読み直す（計画を作った
// あとで結んだトレースを消さないため）。1本が消せなくても、残りは続ける。消せなかったトレースは Failed に入れ、
// 誤りとしては返さない。計画を作れなかったときだけ error を返す。
func (r *TraceRetention) Prune(ctx context.Context) (PruneResult, error) {
	plan, err := r.Plan(ctx)
	if err != nil {
		return PruneResult{}, err
	}
	var res PruneResult
	for _, e := range plan.Expired {
		captures, err := r.deleteUnlinked(ctx, e.Trace)
		res.Captures = append(res.Captures, captures...)
		switch {
		case errors.Is(err, errLinked):
			continue // 計画のあとでゴールに結んだ。残す。
		case err != nil:
			if res.Failed == nil {
				res.Failed = map[domain.TraceID]error{}
			}
			res.Failed[e.Trace] = err
		default:
			res.Deleted = append(res.Deleted, e.Trace)
		}
	}
	return res, nil
}

// errLinked は、ゴールに結んだトレースを消そうとしたこと。
var errLinked = fmt.Errorf("trace is linked to a goal: %w", domain.ErrConflict)

// Delete は、トレース id を、そのマークが指す関数の入口のスナップショットと一緒に消す（0029 の案1の手で消す口）。
// どれかのゴールに結んだトレースは消さず、domain.ErrConflict を返す（結びを外してから消す。画面では、ゴールの名前を
// 出して確かめる）。知らない ID には domain.ErrNotFound を返す。消したスナップショットの ID を返す。
func (r *TraceRetention) Delete(ctx context.Context, id domain.TraceID) ([]domain.CaptureID, error) {
	captures, err := r.deleteUnlinked(ctx, id)
	if err != nil {
		return captures, fmt.Errorf("delete trace %s: %w", id, err)
	}
	return captures, nil
}

// deleteUnlinked は、ゴールに結んでいないことを確かめてから、スナップショット、トレースの順に消す。スナップショットを
// 消せなければトレースを残す（トレースを先に消すと、スナップショットを指すものがなくなり、上限を使い続けるため）。
// 消したスナップショットの ID を返す（途中で失敗しても、それまでに消したもの）。
func (r *TraceRetention) deleteUnlinked(ctx context.Context, id domain.TraceID) ([]domain.CaptureID, error) {
	linked, err := r.linked(ctx)
	if err != nil {
		return nil, err
	}
	if linked[id] {
		return nil, errLinked
	}
	t, err := r.traces.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	var deleted []domain.CaptureID
	if r.captures != nil {
		for _, m := range captureMarks(t) {
			err := r.captures.Delete(ctx, m.Capture)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return deleted, fmt.Errorf("delete capture %s: %w", m.Capture, err)
			}
			if err == nil {
				deleted = append(deleted, m.Capture)
			}
		}
	}
	if err := r.traces.Delete(ctx, id); err != nil {
		return deleted, err
	}
	return deleted, nil
}

// linked は、どれかのゴール（閉じたゴールを含む）に結んだトレースの集まりを返す。
func (r *TraceRetention) linked(ctx context.Context) (map[domain.TraceID]bool, error) {
	goals, err := r.goals.List(ctx)
	if err != nil {
		return nil, err
	}
	out := map[domain.TraceID]bool{}
	for _, g := range goals {
		for _, id := range g.Traces {
			out[id] = true
		}
	}
	return out, nil
}
