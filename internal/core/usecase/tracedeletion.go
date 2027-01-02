package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 使う人がトレースを選んで消す操作（docs/decisions/0029-source-edit-versions.md の「トレースを手で消す」）。消す前に
// PreviewDelete で、消えるものと残すものを確かめ、Delete で1つずつ消す。自動で消す処理（Prune）と同じ型のメソッドにしたのは、
// ゴールに結んだトレースを残し、スナップショットを先に消す処理を共有するためと、手で消すと、残ったトレースの自動で消える期限も変わるため。

// TraceKeepReason は、選んだトレースを消さずに残す理由。
type TraceKeepReason string

const (
	// KeepLinked は、ゴール（閉じたゴールを含む）に結んであること。
	KeepLinked TraceKeepReason = "linked"
	// KeepUnfinished は、記録の途中か、記録は終わったのに結果を保存し終えていないこと。記録の途中に消すと、続きを書けない。
	// 保存し終えるまでは、どのスナップショットを取ったかがトレースにないので、消すとスナップショットだけが残る。
	KeepUnfinished TraceKeepReason = "unfinished"
	// KeepUnknownLink は、読めないゴールがあり、そのゴールに結んであるかを確かめられないこと。
	KeepUnknownLink TraceKeepReason = "unknown-link"
)

// KeptTrace は、選んだのに消さずに残すトレース1本と、その理由。
type KeptTrace struct {
	Trace  domain.TraceID
	Reason TraceKeepReason
	// Goals は、KeepLinked のとき、結んであるゴール。
	Goals []domain.Goal
}

// TraceDeletionPlan は、選んだトレースのうち、消すものと残すもの。どちらもトレースの一覧の順（StartedAt の新しいものから）。
// 選んだのにどちらにもないトレースは、もう一覧にない。
type TraceDeletionPlan struct {
	Delete []domain.TraceID
	Keep   []KeptTrace
}

// TraceDeletionPreview は、選んだトレースを消すと何が起きるか。
type TraceDeletionPreview struct {
	TraceDeletionPlan
	// Captures は、トレースと一緒に消す、関数の入口で取ったスナップショット。
	Captures []domain.Capture
	// CaptureBytes は、Captures を消すと空くディスクの大きさ。残るスナップショットと共有するバイナリは数えない。
	CaptureBytes int64
	// CapturesErr は、スナップショットの目録を読めなかった理由。nil でなければ Captures は空で、スナップショットの付いた
	// トレースは、消そうとしても残ることがある。
	CapturesErr error
	// Sooner は、残るトレースのうち、選んだものを消すと、自動で消える期限が新しく決まるか早まるものと、その期限。
	Sooner []TraceExpiry
	// UnreadableGoals は、読めないゴール。あれば、ゴールに結んであると分からないトレースは KeepUnknownLink で残す。
	UnreadableGoals []domain.Unreadable
}

// PlanTraceDeletion は、traces（port.TraceStore.List の順）のうち選んだもの selected を、消すものと残すものに分ける（純粋な関数）。
// goals は読めたゴールで、goalsComplete は、読めないゴールがないこと。引数は書き換えない。
func PlanTraceDeletion(traces []domain.TraceSummary, goals []domain.Goal, goalsComplete bool, selected map[domain.TraceID]bool) TraceDeletionPlan {
	linked := goalsByTrace(goals)
	var plan TraceDeletionPlan
	for _, s := range traces {
		if !selected[s.ID] {
			continue
		}
		switch {
		case len(linked[s.ID]) > 0:
			plan.Keep = append(plan.Keep, KeptTrace{Trace: s.ID, Reason: KeepLinked, Goals: linked[s.ID]})
		case !s.Finished:
			plan.Keep = append(plan.Keep, KeptTrace{Trace: s.ID, Reason: KeepUnfinished})
		case !goalsComplete:
			plan.Keep = append(plan.Keep, KeptTrace{Trace: s.ID, Reason: KeepUnknownLink})
		default:
			plan.Delete = append(plan.Delete, s.ID)
		}
	}
	return plan
}

// goalsByTrace は、トレースごとに、それを結んだゴールを goals の順で返す。
func goalsByTrace(goals []domain.Goal) map[domain.TraceID][]domain.Goal {
	out := map[domain.TraceID][]domain.Goal{}
	for _, g := range goals {
		for _, id := range g.Traces {
			out[id] = append(out[id], g)
		}
	}
	return out
}

// soonerExpiries は、計画 before を、いくつかのトレースを消したあとの計画 after と比べ、期限が新しく決まるか早まるトレースを、after の
// 期限で返す（純粋な関数）。あるバージョンで一番新しいトレースを消すと、残ったトレースのバージョンは、もっと前から使われて
// いなかったことになるので起きる。
func soonerExpiries(before, after RetentionPlan) []TraceExpiry {
	old := slices.Concat(before.Pending, before.Expired)
	var out []TraceExpiry
	for _, e := range slices.Concat(after.Pending, after.Expired) {
		if at, ok := expiryOf(old, e.Trace); !ok || e.ExpiresAt.Before(at) {
			out = append(out, e)
		}
	}
	return out
}

// PreviewDelete は、トレース ids を消すと何が起きるかを返す。何も消さない。すべてのトレースの要約を読むので、トレースの数と
// 大きさに応じて時間がかかる。
func (r *TraceRetention) PreviewDelete(ctx context.Context, ids []domain.TraceID) (TraceDeletionPreview, error) {
	after := r.Setting().After
	in, err := r.read(ctx, after)
	if err != nil {
		return TraceDeletionPreview{}, fmt.Errorf("preview trace deletion: %w", err)
	}
	selected := make(map[domain.TraceID]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	p := TraceDeletionPreview{
		TraceDeletionPlan: PlanTraceDeletion(in.traces, in.goals, len(in.unreadableGoals) == 0, selected),
		UnreadableGoals:   in.unreadableGoals,
	}
	deleting := make(map[domain.TraceID]bool, len(p.Delete))
	for _, id := range p.Delete {
		deleting[id] = true
	}
	gone := func(s domain.TraceSummary) bool { return deleting[s.ID] }
	if len(in.unreadable()) == 0 { // 読めないものがあるあいだは、自動では何も消えない。
		rest := slices.DeleteFunc(slices.Clone(in.traces), gone)
		p.Sooner = soonerExpiries(in.plan, r.plan(rest, in.linked, in.running, after))
	}
	targets := slices.DeleteFunc(slices.Clone(in.traces), func(s domain.TraceSummary) bool { return !gone(s) })
	p.Captures, p.CaptureBytes, p.CapturesErr = r.capturesOf(ctx, targets)
	return p, ctx.Err()
}

// capturesOf は、トレース traces のマークが指す、関数の入口で取ったスナップショットのうち、まだあるものと、それを消すと空くディスクの
// 大きさを返す。マークを読むにはトレースを丸ごと読むので、時刻の合うトレース（captureOwnerCandidates）だけを読む。読めないトレース
// （ステップの行だけが壊れたものは、一覧には読めるものとして出る）は、Delete も断って残すので飛ばす。
func (r *TraceRetention) capturesOf(ctx context.Context, traces []domain.TraceSummary) ([]domain.Capture, int64, error) {
	if r.captures == nil || len(traces) == 0 {
		return nil, 0, nil
	}
	stored, _, err := domain.SplitUnreadable(r.captures.List(ctx)) // 目録を読めないものも、ID と大きさは stored に入っている。
	if err != nil {
		return nil, 0, err
	}
	marked := map[domain.CaptureID]bool{}
	for id := range captureOwnerCandidates(traces, stored) {
		t, unreadable, err := domain.SplitUnreadable(r.traces.Get(ctx, id))
		if errors.Is(err, domain.ErrNotFound) || len(unreadable) > 0 {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		for _, m := range captureMarks(t) {
			marked[m.Capture] = true
		}
	}
	rest := slices.DeleteFunc(slices.Clone(stored), func(c domain.Capture) bool { return marked[c.ID] })
	return keepCaptures(stored, marked), domain.CaptureDiskUsage(stored) - domain.CaptureDiskUsage(rest), nil
}

// errUnfinished は、記録を終えて保存し終えていないトレースを消そうとしたこと（KeepUnfinished）。
var errUnfinished = fmt.Errorf("trace is not finished: %w", domain.ErrNotReady)

// Delete は、トレース id を、そのマークが指す関数の入口のスナップショットと一緒に消す。どれかのゴールに結んだトレースは消さず
// domain.ErrConflict を、記録を終えて保存し終えていないトレースは消さず domain.ErrNotReady を返す（KeepUnfinished）。知らない ID には
// domain.ErrNotFound を、読めないゴールがあるか、トレースを読めなければ *domain.UnreadableError を返す。消したスナップショットの ID を返す（失敗したときも、
// それまでに消したもの）。
func (r *TraceRetention) Delete(ctx context.Context, id domain.TraceID) ([]domain.CaptureID, error) {
	captures, err := r.deleteUnlinked(ctx, id, func(t domain.Trace) error {
		if t.Result == nil {
			return errUnfinished
		}
		return nil
	})
	if err != nil {
		return captures, fmt.Errorf("delete trace %s: %w", id, err)
	}
	return captures, nil
}
