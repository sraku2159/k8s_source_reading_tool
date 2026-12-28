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

// unfinishedTrace は、記録を終えたのに、まだ完了していないトレース。
type unfinishedTrace struct {
	id domain.TraceID
	// known は、記録しているあいだにメモリにだけ残したもの。前のバックエンドが残したトレースでは空。
	known knownOutcome
}

// knownOutcome は、完了するときに TraceResult に入れる、保存先から読み戻せないもの。ステップとアクセスは届くたびに保存するが、
// これらは記録を終えるまでメモリにだけある。
type knownOutcome struct {
	captures      []domain.CaptureMark
	captureSkips  []domain.CaptureSkipMark
	overhead      *domain.Overhead
	startError    string
	submitFailure *domain.SubmitFailure
	unplaced      map[domain.ComponentName][]domain.UnplacedProbe
}

// addTo は、保存したステップ steps と関連付けから作った結果 result に k を足して返す。純粋な関数。
func (k knownOutcome) addTo(result domain.TraceResult, steps []domain.Step) domain.TraceResult {
	result.Captures, result.CaptureSkips = linkCaptureMarks(k.captures, k.captureSkips, steps)
	result.Overhead = k.overhead
	result.StartError = k.startError
	result.SubmitFailure = k.submitFailure
	result.Unplaced = k.unplaced
	return result
}

// FinishInterrupted は、記録の途中のまま残っているトレースを、保存したステップとアクセスから関連付けて完了し、途中で終わったことを
// 残す（domain.TraceResult.Interrupted）。記録はバックエンドの中で続けるので、強制終了したバックエンドの記録は、だれも終えない。
// 残すと、画面には記録中と出続け、関数の入口で取ったスナップショットも、記録の途中のものとして空きを作るときに消せない。
//
// 記録していないときに呼ぶ（記録の途中に呼ぶと、いまの記録も完了してしまう）。バックエンドを起動したときに呼ぶ。読めないトレースと、
// 完了できないトレースがあっても、ほかは完了し、エラーをまとめて返す。left は、完了できずに残ったトレース。
func (r *Recorder) FinishInterrupted(ctx context.Context) (left []domain.TraceID, err error) {
	summaries, unreadable, err := domain.SplitUnreadable(r.store.List(ctx, domain.TraceFilter{}))
	if err != nil {
		return nil, fmt.Errorf("list traces: %w", err)
	}
	var errs []error
	for _, u := range unreadable {
		errs = append(errs, fmt.Errorf("skip the unreadable trace %s: %w", u.ID, u.Err))
	}
	for _, s := range summaries {
		if s.Finished {
			continue
		}
		if err := r.finishInterrupted(ctx, unfinishedTrace{id: s.ID}); err != nil {
			left = append(left, s.ID)
			errs = append(errs, err)
		}
	}
	return left, errors.Join(errs...)
}

// finishInterrupted は、記録を終えたトレース u を、保存した分と u.known だけで、途中で終わったものとして完了する。トレースが消されて
// いるか、もう完了していれば、することはないので nil を返す。
func (r *Recorder) finishInterrupted(ctx context.Context, u unfinishedTrace) error {
	t, err := r.store.Get(ctx, u.id)
	if err == nil {
		obs, ids := storedObservations(t)
		result := u.known.addTo(r.resolve(t.Header.Object, len(t.Header.Startup) > 0, obs, ids), t.Steps)
		result.Interrupted = true
		result.FinishedAt = lastRecordedAt(t, result)
		err = r.store.Finish(ctx, u.id, result)
	}
	if err == nil || errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrTraceFinished) {
		return nil
	}
	return fmt.Errorf("finish trace %s as interrupted: %w", u.id, err)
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

// lastRecordedAt は、トレース t と、完了するときに足すマーク（result）のうち、最後に記録したものの時刻を返す。何も記録して
// いなければ、記録を始めた時刻。マークも見るのは、スナップショットを取った時刻が、記録を始めてから終わるまでに入るようにするため
// （captureOwnerCandidates）。
func lastRecordedAt(t domain.Trace, result domain.TraceResult) time.Time {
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
	for _, m := range result.Captures {
		see(m.At)
	}
	for _, m := range result.CaptureSkips {
		see(m.At)
	}
	return last
}
