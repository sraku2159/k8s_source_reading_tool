package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// FinishInterrupted は、記録の途中のまま残っているトレースを、保存したステップとアクセスから関連付けて完了し、途中で終わったことを
// 残す（domain.TraceResult.Interrupted）。記録はバックエンドの中で続けるので、強制終了したバックエンドの記録は、だれも終えない。
// ディスクの空きがないなどで、記録を終えるときに完了できなかったトレースも残る。
// 残すと、画面には記録中と出続け、関数の入口で取ったスナップショットも、記録の途中のものとして空きを作るときに消せない。
//
// 記録していないときに呼ぶ（記録の途中に呼ぶと、いまの記録も完了してしまう）。バックエンドを起動したときと、記録を終えるのに失敗した
// あとで次の記録を始めるときに呼ぶ。読めないトレースと、完了できないトレースがあっても、ほかは完了し、エラーをまとめて返す。
func (r *Recorder) FinishInterrupted(ctx context.Context) error {
	summaries, unreadable, err := domain.SplitUnreadable(r.store.List(ctx, domain.TraceFilter{}))
	if err != nil {
		return fmt.Errorf("list traces: %w", err)
	}
	var errs []error
	for _, u := range unreadable {
		errs = append(errs, fmt.Errorf("skip the unreadable trace %s: %w", u.ID, u.Err))
	}
	for _, s := range summaries {
		if s.Finished {
			continue
		}
		if err := r.finishInterrupted(ctx, s.ID); err != nil && !errors.Is(err, domain.ErrNotFound) {
			errs = append(errs, fmt.Errorf("finish the interrupted trace %s: %w", s.ID, err))
		}
	}
	return errors.Join(errs...)
}

// finishInterrupted は、記録を終えたトレース id を、保存した分だけで、途中で終わったものとして完了する。
func (r *Recorder) finishInterrupted(ctx context.Context, id domain.TraceID) error {
	t, err := r.store.Get(ctx, id)
	if err != nil {
		return err
	}
	obs, ids := storedObservations(t)
	result := r.resolve(t.Header.Object, len(t.Header.Startup) > 0, obs, ids)
	result.Interrupted = true
	result.FinishedAt = lastRecordedAt(t)
	return r.store.Finish(ctx, id, result)
}

// storedObservations は、トレースに保存したステップとアクセスを、記録したときの観測に戻し、届いた順に ID と一緒に返す。フレームの値は
// 戻さない（関連付けのルールと port.ObjectIdentifier は、取り出した値だけを読む）。
func storedObservations(t domain.Trace) ([]domain.Observation, []domain.StepID) {
	type stored struct {
		id domain.StepID
		o  domain.Observation
	}
	all := make([]stored, 0, len(t.Steps)+len(t.Accesses))
	for _, s := range t.Steps {
		all = append(all, stored{s.ID, domain.ObservedEvent(domain.Event{
			Probe: s.Probe, Component: s.Component, Function: s.Function, Goroutine: s.Goroutine, Time: s.Time, Stack: s.Stack, Extracted: s.Extracted,
		})})
	}
	for _, a := range t.Accesses {
		all = append(all, stored{a.ID, domain.ObservedAccess(a.Access)})
	}
	// ID は届いた順の番号なので、桁の少ないものを先にする（s9 は s10 より前）。
	slices.SortStableFunc(all, func(x, y stored) int {
		return cmp.Or(cmp.Compare(len(x.id), len(y.id)), strings.Compare(string(x.id), string(y.id)))
	})
	obs, ids := make([]domain.Observation, len(all)), make([]domain.StepID, len(all))
	for i, v := range all {
		obs[i], ids[i] = v.o, v.id
	}
	return obs, ids
}

// lastRecordedAt は、トレースに最後に記録したものの時刻を返す。何も記録していなければ、記録を始めた時刻。
func lastRecordedAt(t domain.Trace) time.Time {
	last := t.Header.StartedAt
	see := func(at time.Time) {
		if at.After(last) {
			last = at
		}
	}
	for _, s := range t.Steps {
		see(s.Time)
	}
	for _, a := range t.Accesses {
		see(a.Access.Time)
	}
	for _, l := range t.Losses {
		see(l.Lost.Time)
	}
	for _, m := range t.Snapshots {
		see(m.TakenAt)
	}
	for _, m := range t.Restarts {
		see(m.At)
	}
	return last
}
