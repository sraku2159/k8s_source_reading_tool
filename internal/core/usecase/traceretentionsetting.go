package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// トレースを残す時間（TraceRetention の after）の設定（docs/decisions/0040-tool-settings.md）。起動オプション、画面で保存した値、
// デフォルトの順に使う。保存した値は TraceRetentionConfig.Save で残す。

const (
	// MinTraceRetention と MaxTraceRetention は、画面から保存できる時間の範囲。起動オプションはこの範囲に縛らない。
	MinTraceRetention = 24 * time.Hour
	MaxTraceRetention = 3650 * 24 * time.Hour
)

// TraceRetentionSource は、トレースを残す時間を、どこの値で決めたか。
type TraceRetentionSource string

const (
	// RetentionFromDefault は、どこでも指定していないので、DefaultTraceRetention を使っていること。
	RetentionFromDefault TraceRetentionSource = "default"
	// RetentionFromSaved は、画面で保存した値を使っていること。
	RetentionFromSaved TraceRetentionSource = "saved"
	// RetentionFromOption は、起動オプションの値を使っていること。画面で保存した値は使わない。
	RetentionFromOption TraceRetentionSource = "option"
	// RetentionUnreadable は、保存した値を読めないこと。デフォルトに戻すと、もっと長く残すつもりだったトレースを消しうるので、
	// MaxTraceRetention を使う。
	RetentionUnreadable TraceRetentionSource = "unreadable"
)

// TraceRetentionSetting は、いま使っているトレースを残す時間と、その決め方。
type TraceRetentionSetting struct {
	After  time.Duration
	Source TraceRetentionSource
	// Saved は、画面で保存した値。なければ 0。Source が RetentionFromOption のときは、使っていない値。
	Saved time.Duration
	// Problem は、保存した値を読めない理由。読めていれば nil。
	Problem error
}

// traceRetentionSetting は、起動オプション option、保存した値 saved（どちらも、なければ 0）と、保存した値を読めない理由 problem から、
// 使う時間を決める（純粋な関数）。
func traceRetentionSetting(option, saved time.Duration, problem error) TraceRetentionSetting {
	s := TraceRetentionSetting{Saved: saved, Problem: problem}
	switch {
	case option != 0:
		s.After, s.Source = option, RetentionFromOption
	case problem != nil:
		s.After, s.Source = MaxTraceRetention, RetentionUnreadable
	case saved != 0:
		s.After, s.Source = saved, RetentionFromSaved
	default:
		s.After, s.Source = DefaultTraceRetention, RetentionFromDefault
	}
	return s
}

// checkTraceRetention は、保存できる時間かを確かめる。
func checkTraceRetention(after time.Duration) error {
	if after < MinTraceRetention || after > MaxTraceRetention {
		return fmt.Errorf("trace retention %v is not between %v and %v: %w", after, MinTraceRetention, MaxTraceRetention, domain.ErrInvalidArgument)
	}
	return nil
}

// retentionPeriod は、いま使っている時間を持つ。画面から変えるのと、消す計画を作るのが同時に起きうるので、排他で守る。
type retentionPeriod struct {
	option time.Duration
	save   func(time.Duration) error

	mu      sync.Mutex
	saved   time.Duration
	problem error
}

func (p *retentionPeriod) setting() TraceRetentionSetting {
	p.mu.Lock()
	defer p.mu.Unlock()
	return traceRetentionSetting(p.option, p.saved, p.problem)
}

// set は、saved を残してから使い始める。残せなければ、前の値のままにする。
func (p *retentionPeriod) set(saved time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.save(saved); err != nil {
		return err
	}
	p.saved, p.problem = saved, nil
	return nil
}

// Setting は、いま使っている時間と、その決め方を返す。
func (r *TraceRetention) Setting() TraceRetentionSetting { return r.period.setting() }

// TraceRetentionPreview は、トレースを残す時間を After に変えると、どのトレースが消えるかの見込み。
type TraceRetentionPreview struct {
	After time.Duration
	// Expired は、変えるとすぐに消えるトレース。StartedAt の新しいものから。いまの時間でも期限を過ぎているものも入る。
	Expired []domain.TraceSummary
	// Pending は、使われなくなったバージョンのトレースのうち、After では、まだ期限の前のものの数。
	Pending int
	// Linked は、使われなくなったバージョンのトレースのうち、ゴールに結んであるので消えないものの数。
	Linked int
	// Unreadable は、読めないトレースとゴール。1つでもあれば、それがなくなるまで、どのトレースも消えない。そのとき Expired、Pending、
	// Linked は空。
	Unreadable []domain.Unreadable
}

// PreviewAfter は、トレースを残す時間を after に変えると、どのトレースが消えるかを返す。何も変えない。after が 0 なら、保存した値を
// やめてデフォルトに戻すときの見込みを返す。
func (r *TraceRetention) PreviewAfter(ctx context.Context, after time.Duration) (TraceRetentionPreview, error) {
	next := after
	if next == 0 {
		next = DefaultTraceRetention
	} else if err := checkTraceRetention(next); err != nil {
		return TraceRetentionPreview{}, err
	}
	in, err := r.read(ctx, next)
	if err != nil {
		return TraceRetentionPreview{}, err
	}
	p := TraceRetentionPreview{After: next, Unreadable: in.unreadable()}
	if len(p.Unreadable) > 0 {
		return p, nil
	}
	p.Expired = slices.DeleteFunc(slices.Clone(in.traces), func(s domain.TraceSummary) bool {
		_, expired := expiryOf(in.plan.Expired, s.ID)
		return !expired
	})
	p.Pending, p.Linked = len(in.plan.Pending), len(in.plan.Kept)
	return p, nil
}

// errRetentionFixed は、トレースを残す時間を、画面から変えられないこと。
var errRetentionFixed = fmt.Errorf("the trace retention is decided by the start option: %w", domain.ErrNotReady)

// ChangeAfter は、トレースを残す時間を after に変えて残し、期限を過ぎたトレースをすぐに消す。after が 0 なら、保存した値をやめて
// デフォルトに戻す。confirmed は、読み手が消えると確かめたトレース（PreviewAfter の Expired）。ほかのトレースも消えるようになって
// いたら、何も変えずに domain.ErrConflict を返す。読めないトレースかゴールがあって、消えるトレースを先に確かめられないときに、いまより
// 短くしようとしても同じ。起動オプションで決まっているときは domain.ErrNotReady を返す。
// error を返すのは、時間を変えなかったとき。変えたあとで消せなかったトレースは、PruneResult.Failed に入れる。
func (r *TraceRetention) ChangeAfter(ctx context.Context, after time.Duration, confirmed []domain.TraceID) (PruneResult, error) {
	if r.period.save == nil || r.Setting().Source == RetentionFromOption {
		return PruneResult{}, errRetentionFixed
	}
	// 期限を過ぎたトレースを消す処理と重ねない。前の時間で作った計画で、変えたあとに消さないため。
	release, err := r.lockPruning(ctx)
	if err != nil {
		return PruneResult{}, err
	}
	defer release()
	p, err := r.PreviewAfter(ctx, after)
	if err != nil {
		return PruneResult{}, err
	}
	if len(p.Unreadable) > 0 && p.After < r.Setting().After {
		return PruneResult{}, fmt.Errorf("which traces a shorter retention deletes cannot be confirmed while %d traces or goals are unreadable: %w", len(p.Unreadable), domain.ErrConflict)
	}
	expired := make([]domain.TraceID, 0, len(p.Expired))
	for _, s := range p.Expired {
		if !slices.Contains(confirmed, s.ID) {
			return PruneResult{}, fmt.Errorf("trace %s would be deleted too, which was not confirmed: %w", s.ID, domain.ErrConflict)
		}
		expired = append(expired, s.ID)
	}
	if err := r.period.set(after); err != nil {
		return PruneResult{}, fmt.Errorf("save the trace retention: %w", err)
	}
	return r.deleteExpired(ctx, expired), nil
}

// lockPruning は、期限を過ぎたトレースを消す処理を1つだけにする。返した関数で放す。ctx が終わるまで待つ。
func (r *TraceRetention) lockPruning(ctx context.Context) (release func(), err error) {
	select {
	case r.pruning <- struct{}{}:
		return func() { <-r.pruning }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// newRetentionPeriod は、cfg の時間の指定を確かめて retentionPeriod を作る。保存した値が範囲の外なら、読めなかったものとして扱う。
func newRetentionPeriod(cfg TraceRetentionConfig) (*retentionPeriod, error) {
	if cfg.After < 0 {
		return nil, fmt.Errorf("After %v is negative: %w", cfg.After, domain.ErrInvalidArgument)
	}
	p := &retentionPeriod{option: cfg.After, save: cfg.Save, saved: cfg.Saved, problem: cfg.SavedErr}
	if p.saved != 0 {
		p.problem = errors.Join(p.problem, checkTraceRetention(p.saved))
	}
	if p.problem != nil {
		p.saved = 0
	}
	return p, nil
}
