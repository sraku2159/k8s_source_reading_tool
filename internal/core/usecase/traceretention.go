package usecase

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 古いバージョンのトレースを消す決まり（docs/decisions/0029-source-edit-versions.md の案2）。
//
// トレースの「バージョン」は、記録したときのコンポーネントごとのコミットと、コンポーネントごとの書き換えのバージョンの組み合わせ
// （TraceSummary の Commit、Commits、Edits）。ある組み合わせが使われなくなった時刻は、その組み合わせで最後に記録したトレースの次に、別の組み合わせで記録を
// 始めた時刻とする。トレースの一覧だけから決まるので、どれがいつ消えるかを読み手が一覧から確かめられ、バックエンドを
// 起動し直しても変わらない。一番新しいトレースの組み合わせと、今動いているクラスタの組み合わせ（前のバージョンに戻して
// ビルドし直したとき）は、使っているバージョンとみなし、消さない。
//
// 使われなくなってから After がたったトレースのうち、どのゴールにも結んでいないもの（閉じたゴールを含む）を消す。
// トレースを消すときは、そのトレースのマークが指す、関数の入口で取ったスナップショットも消す。すべてのコンポーネントを
// 同じ瞬間に止めて取ったスナップショット（port.Snapshots）は、ゴールが ID を持つので消さない。
//
// 読めないゴールかトレースがあるあいだは、どのトレースも消さない。読めないゴールに結んだトレースが分からず、読めないトレースが、使って
// いるバージョンの一番新しいトレースなら、使われなくなった時刻を早く決めてしまうため。

// DefaultTraceRetention は、バージョンが使われなくなってからトレースを消すまでのデフォルトの日数。
// 0029 では 7日を例として挙げ、トレース1本の大きさを測ってから決めることにした。決まるまでの値として 7日を使う。
const DefaultTraceRetention = 7 * 24 * time.Hour

// TraceExpiry は、古いバージョンのトレース1本と、それがいつ消えるか。
type TraceExpiry struct {
	Trace domain.TraceID
	// RetiredAt は、このトレースのバージョンが使われなくなった時刻（別のバージョンで記録を始めた時刻）。
	RetiredAt time.Time
	// ExpiresAt は、ゴールに結んでいなければ消す時刻（RetiredAt に After を足した時刻）。
	ExpiresAt time.Time
}

// RetentionPlan は、古いバージョンのトレースを消す計画。どの並びも、トレースの一覧の順（StartedAt の新しいものから）。
type RetentionPlan struct {
	// Expired は、期限を過ぎ、ゴールに結んでいないので消すトレース。
	Expired []TraceExpiry
	// Pending は、まだ期限の前で、ゴールに結んでいないトレース。期限を過ぎたら消える（消える前に知らせるのに使う）。
	Pending []TraceExpiry
	// Kept は、古いバージョンだが、ゴールに結んでいるので消さないトレース。
	Kept []TraceExpiry
	// Running は、使われなくなったことがあり、ゴールにも結んでいないが、今動いているクラスタのバージョンなので消さないトレース。前のバージョンに
	// 戻したあと、まだ記録していないときにある。別のバージョンに替えると、期限を過ぎたものはすぐに Expired になる。
	Running []TraceExpiry
}

// TraceVersion は、トレースを記録したときのバージョン（コミットと、コンポーネントごとの書き換えのバージョン）。Edits は書き換えた
// コンポーネントだけを持つ（domain.TraceHeader.Edits と同じ）。
type TraceVersion struct {
	// Commit は、トレースを代表する参照先のコミット。
	Commit string
	// Commits は、コンポーネントごとのコミット。保存形式のバージョン 6 までのトレースでは nil。
	Commits map[domain.ComponentName]string
	Edits   map[domain.ComponentName]domain.EditVersionID
}

// Equal は、2つのバージョンが同じかを返す。
func (v TraceVersion) Equal(o TraceVersion) bool {
	return v.sameCommits(o) && maps.Equal(v.Edits, o.Edits)
}

// sameCommits は、どちらにもあるコンポーネントのコミットがすべて同じかを返す。片方にしかないコンポーネント（起動に失敗して
// 記録しなかったものなど）は比べない。どちらにもあるコンポーネントがなければ（コンポーネントごとのコミットが残っていない
// トレース）、代表のコミットで比べる。違うと言い切れないトレースを同じバージョンとみなし、使っているバージョンのトレースを消さない。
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
// クラスタのバージョン running（分からなければ nil）、消すまでの時間 after、今の時刻 now から、消す計画を作る（純粋な関数）。
// 引数は書き換えない。
func PlanTraceRetention(traces []domain.TraceSummary, linked map[domain.TraceID]bool, running *TraceVersion, after time.Duration, now time.Time) RetentionPlan {
	retired := retiredAt(traces)
	var plan RetentionPlan
	for _, s := range traces {
		at, ok := retired[s.ID]
		if !ok {
			continue
		}
		e := TraceExpiry{Trace: s.ID, RetiredAt: at, ExpiresAt: at.Add(after)}
		current := running != nil && running.Equal(versionOf(s))
		switch {
		case current && linked[s.ID]:
			// 使っているバージョンで、ゴールにも結んでいるので、消える見込みがない。
		case current:
			plan.Running = append(plan.Running, e)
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

// retiredAt は、バージョンが使われなくなったトレースと、その時刻を返す。traces は新しいものから並ぶので、同じバージョンのトレースの
// うち一番新しいもの（newest）のすぐ前（traces[newest-1]）が、そのバージョンを使わなくなった最初の記録になる。
func retiredAt(traces []domain.TraceSummary) map[domain.TraceID]time.Time {
	out := map[domain.TraceID]time.Time{}
	for i, s := range traces {
		newest := newestOfVersion(traces, i)
		if newest == 0 {
			continue // このバージョンで一番新しく記録したトレースが、一覧で一番新しい。今も使っているバージョン。
		}
		out[s.ID] = traces[newest-1].StartedAt
	}
	return out
}

// newestOfVersion は、traces[i] と同じバージョンで記録した、traces の中で一番新しいトレースの添字を返す。
func newestOfVersion(traces []domain.TraceSummary, i int) int {
	for j := range i {
		if sameVersion(traces[j], traces[i]) {
			return j
		}
	}
	return i
}

// sameVersion は、2つのトレースが同じバージョンで動いたかを返す。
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
	// Running は、今動いているクラスタのバージョンを返す。クラスタを起動していないなど、分からなければ false。nil なら
	// 分からないものとして扱う（一番新しいトレースのバージョンだけを使っているバージョンとみなす）。
	Running func() (TraceVersion, bool)
	// After は、起動オプションで指定した、バージョンが使われなくなってから消すまでの時間。0 なら指定なしで、Saved か
	// DefaultTraceRetention を使う。負の値はエラー。
	After time.Duration
	// Saved は、画面で保存した時間。0 なら保存していない。
	Saved time.Duration
	// SavedErr は、画面で保存した時間を読めなかった理由。あれば、After がない限り、保存し直すまで MaxTraceRetention を使う。
	SavedErr error
	// Save は、画面で変えた時間を残す（0 は、保存した値をやめること）。nil なら ChangeAfter は domain.ErrNotReady を返す。
	Save func(time.Duration) error
	// Now は今の時刻。nil なら time.Now。
	Now func() time.Time
}

// TraceRetention は、トレースを消すユースケース。古いバージョンのトレースは Prune で（起動したときと、記録を終えたときに呼ぶ）、使う人が
// 選んだトレースは Delete で消す（tracedeletion.go）。
type TraceRetention struct {
	traces   port.TraceStore
	goals    *Goals
	captures port.CaptureStore
	running  func() (TraceVersion, bool)
	period   *retentionPeriod
	now      func() time.Time
	// pruning は、期限を過ぎたトレースを消すあいだ、1つ入れておく（lockPruning）。
	pruning chan struct{}
}

// NewTraceRetention は TraceRetention を返す。入力に欠けがあれば error を返す。
func NewTraceRetention(cfg TraceRetentionConfig) (*TraceRetention, error) {
	switch {
	case cfg.Traces == nil:
		return nil, errors.New("trace retention: missing Traces")
	case cfg.Goals == nil:
		return nil, errors.New("trace retention: missing Goals")
	}
	period, err := newRetentionPeriod(cfg)
	if err != nil {
		return nil, fmt.Errorf("trace retention: %w", err)
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	running := cfg.Running
	if running == nil {
		running = func() (TraceVersion, bool) { return TraceVersion{}, false }
	}
	return &TraceRetention{traces: cfg.Traces, goals: cfg.Goals, captures: cfg.Captures, running: running, period: period, now: now, pruning: make(chan struct{}, 1)}, nil
}

// Plan は、今の時刻での消す計画を返す。何も消さない。読めないゴールかトレースがあれば *domain.UnreadableError を返す。
func (r *TraceRetention) Plan(ctx context.Context) (RetentionPlan, error) {
	in, err := r.read(ctx, r.Setting().After)
	if unreadable := in.unreadable(); err == nil && len(unreadable) > 0 {
		err = fmt.Errorf("plan trace retention: %w", domain.NewUnreadableError(unreadable))
	}
	if err != nil {
		return RetentionPlan{}, err
	}
	return in.plan, nil
}

// retentionInput は、消す計画と、それを作るのに読んだもの。
type retentionInput struct {
	traces []domain.TraceSummary
	goals  []domain.Goal
	linked map[domain.TraceID]bool
	// running は、今動いているクラスタのバージョン。分からなければ nil。
	running *TraceVersion
	// unreadableTraces と unreadableGoals は、読めないトレースとゴール。あれば plan は当てにならない。
	unreadableTraces, unreadableGoals []domain.Unreadable
	plan                              RetentionPlan
}

// unreadable は、読めないトレースとゴールを合わせて返す。
func (in retentionInput) unreadable() []domain.Unreadable {
	return slices.Concat(in.unreadableTraces, in.unreadableGoals)
}

// read は、トレースとゴールを1回ずつ読み、消すまでの時間を after として、今の時刻での消す計画を作る。
func (r *TraceRetention) read(ctx context.Context, after time.Duration) (retentionInput, error) {
	traces, brokenTraces, err := domain.SplitUnreadable(r.traces.List(ctx, domain.TraceFilter{}))
	if err != nil {
		return retentionInput{}, fmt.Errorf("plan trace retention: %w", err)
	}
	goals, brokenGoals, err := domain.SplitUnreadable(r.goals.List(ctx))
	if err != nil {
		return retentionInput{}, fmt.Errorf("plan trace retention: %w", err)
	}
	var running *TraceVersion
	if v, ok := r.running(); ok {
		running = &v
	}
	linked := linkedTraces(goals)
	return retentionInput{
		traces: traces, goals: goals, linked: linked, running: running,
		unreadableTraces: brokenTraces, unreadableGoals: brokenGoals,
		plan: r.plan(traces, linked, running, after),
	}, nil
}

// plan は、消すまでの時間を after として、今の時刻での消す計画を作る（PlanTraceRetention）。
func (r *TraceRetention) plan(traces []domain.TraceSummary, linked map[domain.TraceID]bool, running *TraceVersion, after time.Duration) RetentionPlan {
	return PlanTraceRetention(traces, linked, running, after, r.now())
}

// TraceKeepState は、トレースが自動で消えるかの分け方。
type TraceKeepState string

const (
	// TraceInUse は、いま使っているバージョンのトレース。別のバージョンで記録を始めるまで、期限は決まらない。
	TraceInUse TraceKeepState = "in-use"
	// TraceRunning は、使われなくなったことがあるが、今動いているクラスタのバージョンなので、まだ消えないトレース。別のバージョンに
	// 替えると、TraceScheduled に戻る。期限は、前に使われなくなったときに決まっている。
	TraceRunning TraceKeepState = "running"
	// TraceScheduled は、使われなくなったバージョンのトレース。期限を過ぎると消える。
	TraceScheduled TraceKeepState = "scheduled"
	// TraceLinked は、ゴールに結んだトレース。自動では消えない。
	TraceLinked TraceKeepState = "linked"
	// TraceHeld は、読めないゴールかトレースがあるため、いつ消えるかを決められず、それがなくなるまで自動では消えないトレース。
	TraceHeld TraceKeepState = "held"
)

// TraceKeeping は、トレース1本がいつ自動で消えるか。
type TraceKeeping struct {
	State TraceKeepState
	// ExpiresAt は、TraceScheduled と TraceRunning の期限。TraceScheduled で過ぎていれば、次の Prune で消える。ほかの State では
	// ゼロ値。
	ExpiresAt time.Time
	// After は、バージョンが使われなくなってから消すまでの時間。
	After time.Duration
}

// Keeping は、トレース id が、今の時刻でいつ消えるかを返す。何も消さない。知らない id なら domain.ErrNotFound を返す。読めない
// トレースも知らない id として返す。すべてのトレースの要約を読むので、トレースの数と大きさに応じて時間がかかる。
func (r *TraceRetention) Keeping(ctx context.Context, id domain.TraceID) (TraceKeeping, error) {
	after := r.Setting().After
	in, err := r.read(ctx, after)
	if err != nil {
		return TraceKeeping{}, fmt.Errorf("retention of trace %s: %w", id, err)
	}
	if !slices.ContainsFunc(in.traces, func(s domain.TraceSummary) bool { return s.ID == id }) {
		return TraceKeeping{}, fmt.Errorf("retention of trace %s: %w", id, domain.ErrNotFound)
	}
	if in.linked[id] {
		return TraceKeeping{State: TraceLinked, After: after}, nil
	}
	if len(in.unreadable()) > 0 {
		return TraceKeeping{State: TraceHeld, After: after}, nil
	}
	if at, ok := expiryOf(in.plan.Running, id); ok {
		return TraceKeeping{State: TraceRunning, ExpiresAt: at, After: after}, nil
	}
	if at, ok := expiryOf(slices.Concat(in.plan.Pending, in.plan.Expired), id); ok {
		return TraceKeeping{State: TraceScheduled, ExpiresAt: at, After: after}, nil
	}
	return TraceKeeping{State: TraceInUse, After: after}, nil
}

// expiryOf は、list の中のトレース id の期限を返す。なければ false。
func expiryOf(list []TraceExpiry, id domain.TraceID) (time.Time, bool) {
	i := slices.IndexFunc(list, func(e TraceExpiry) bool { return e.Trace == id })
	if i < 0 {
		return time.Time{}, false
	}
	return list[i].ExpiresAt, true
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
// エラーとしては返さない。計画を作れなかったときだけ error を返す。
func (r *TraceRetention) Prune(ctx context.Context) (PruneResult, error) {
	release, err := r.lockPruning(ctx)
	if err != nil {
		return PruneResult{}, err
	}
	defer release()
	plan, err := r.Plan(ctx)
	if err != nil {
		return PruneResult{}, err
	}
	expired := make([]domain.TraceID, 0, len(plan.Expired))
	for _, e := range plan.Expired {
		expired = append(expired, e.Trace)
	}
	return r.deleteExpired(ctx, expired), nil
}

// deleteExpired は、Prune と ChangeAfter が消すと決めたトレース ids を順に消す。lockPruning で排他を取ってから呼ぶ。
func (r *TraceRetention) deleteExpired(ctx context.Context, ids []domain.TraceID) PruneResult {
	var res PruneResult
	for _, id := range ids {
		captures, err := r.deleteUnlinked(ctx, id, func(domain.Trace) error { return nil })
		res.Captures = append(res.Captures, captures...)
		switch {
		case errors.Is(err, errLinked):
			continue // 計画のあとでゴールに結んだ。残す。
		case err != nil:
			if res.Failed == nil {
				res.Failed = map[domain.TraceID]error{}
			}
			res.Failed[id] = err
		default:
			res.Deleted = append(res.Deleted, id)
		}
	}
	return res
}

// errLinked は、ゴールに結んだトレースを消そうとしたこと。
var errLinked = fmt.Errorf("trace is linked to a goal: %w", domain.ErrConflict)

// deleteUnlinked は、ゴールに結んでいないことを確かめてから、スナップショット、トレースの順に消す。スナップショットを
// 消せなければトレースを残す（トレースを先に消すと、スナップショットを指すものがなくなり、上限を使い続けるため）。
// 消す前に読んだトレースを check に渡し、エラーなら何も消さずにそれを返す。
// 消したスナップショットの ID を返す（途中で失敗しても、それまでに消したもの）。
func (r *TraceRetention) deleteUnlinked(ctx context.Context, id domain.TraceID, check func(domain.Trace) error) ([]domain.CaptureID, error) {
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
	if err := check(t); err != nil {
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

// linked は、どれかのゴール（閉じたゴールを含む）に結んだトレースの集まりを返す。読めないゴールがあれば、読めたゴールの分を
// *domain.UnreadableError と一緒に返す。
func (r *TraceRetention) linked(ctx context.Context) (map[domain.TraceID]bool, error) {
	goals, unreadable, err := domain.SplitUnreadable(r.goals.List(ctx))
	if err != nil {
		return nil, err
	}
	return linkedTraces(goals), domain.NewUnreadableError(unreadable)
}

// linkedTraces は、goals のどれかに結んだトレースの集まりを返す。
func linkedTraces(goals []domain.Goal) map[domain.TraceID]bool {
	out := map[domain.TraceID]bool{}
	for _, g := range goals {
		for _, id := range g.Traces {
			out[id] = true
		}
	}
	return out
}
