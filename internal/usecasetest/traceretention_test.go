package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// deletableCaptures は、消したスナップショットを覚える目録。fail にある ID の Delete は失敗し、gone にある ID は
// ErrNotFound を返す。
type deletableCaptures struct {
	port.CaptureStore
	deleted []domain.CaptureID
	fail    map[domain.CaptureID]bool
	gone    map[domain.CaptureID]bool
}

func (c *deletableCaptures) Delete(_ context.Context, id domain.CaptureID) error {
	switch {
	case c.fail[id]:
		return domain.ErrAgentUnreachable
	case c.gone[id]:
		return domain.ErrNotFound
	}
	c.deleted = append(c.deleted, id)
	return nil
}

var retentionStart = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// versionedTrace は、day 日目に edit のバージョンで記録し、captures のマークを付けて終えたトレースを作る。
func versionedTrace(t *testing.T, traces port.TraceStore, day int, edit domain.EditVersionID, captures ...domain.CaptureID) domain.TraceID {
	t.Helper()
	h := domain.TraceHeader{Source: domain.ResolvedSource{Commit: "aaa"}, StartedAt: retentionStart.AddDate(0, 0, day)}
	if edit != "" {
		h.Edits = map[domain.ComponentName]domain.EditVersionID{"kube-scheduler": edit}
	}
	id, err := traces.Create(t.Context(), h)
	if err != nil {
		t.Fatal(err)
	}
	var marks []domain.CaptureMark
	for _, c := range captures {
		marks = append(marks, domain.CaptureMark{Capture: c})
	}
	if err := traces.Finish(t.Context(), id, domain.TraceResult{Captures: marks}); err != nil {
		t.Fatal(err)
	}
	return id
}

func newRetention(t *testing.T, traces port.TraceStore, goals *usecase.Goals, captures port.CaptureStore, now time.Time, running func() (usecase.TraceVersion, bool)) *usecase.TraceRetention {
	t.Helper()
	r, err := usecase.NewTraceRetention(usecase.TraceRetentionConfig{
		Traces: traces, Goals: goals, Captures: captures, Running: running,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func exists(t *testing.T, traces port.TraceStore, id domain.TraceID) bool {
	t.Helper()
	_, err := traces.Get(t.Context(), id)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	return err == nil
}

// Prune は、使われなくなってから7日（デフォルト）たった古いバージョンのトレースを、関数の入口のスナップショットと一緒に消す。
// ゴールに結んだトレース（閉じたゴールを含む）、使っているバージョンのトレース、期限の前のトレースは消さない。スナップショットを
// 消せなかったトレースは残し、ほかは続ける。目録にないスナップショットは消えたものとして扱う。
func TestPruneTraces(t *testing.T) {
	ctx := t.Context()
	traces := tracestorefake.New()
	goals := newPlainGoals(t)
	old := versionedTrace(t, traces, 0, "v1", "c1", "c2")   // v1 は 2日目に使われなくなる
	linked := versionedTrace(t, traces, 0, "v1", "c3")      // 閉じたゴールに結ぶ
	unreachable := versionedTrace(t, traces, 1, "v1", "c4") // スナップショットを消せない
	goneCapture := versionedTrace(t, traces, 1, "v1", "c5") // スナップショットはもうない
	recent := versionedTrace(t, traces, 2, "v2")            // v2 は 10日目に使われなくなる（期限の前）
	current := versionedTrace(t, traces, 10, "", "c6")      // 一番新しいバージョン
	g := createGoal(t, goals, "Pod ができるまで")
	if err := goals.AddTrace(ctx, g, linked); err != nil {
		t.Fatal(err)
	}
	read, err := goals.Get(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	if err := goals.Update(ctx, g, goals.Revision(read), usecase.GoalChange{Goal: read, Closed: true}); err != nil {
		t.Fatal(err)
	}
	captures := &deletableCaptures{fail: map[domain.CaptureID]bool{"c4": true}, gone: map[domain.CaptureID]bool{"c5": true}}
	r := newRetention(t, traces, goals, captures, retentionStart.AddDate(0, 0, 11), nil)

	res, err := r.Prune(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.TraceID{goneCapture, old}; !slices.Equal(slices.Sorted(slices.Values(res.Deleted)), slices.Sorted(slices.Values(want))) {
		t.Errorf("Deleted = %v, want %v", res.Deleted, want)
	}
	if want := []domain.CaptureID{"c1", "c2"}; !slices.Equal(captures.deleted, want) || !slices.Equal(res.Captures, want) {
		t.Errorf("deleted captures = %v (result %v), want %v", captures.deleted, res.Captures, want)
	}
	if err := res.Failed[unreachable]; !errors.Is(err, domain.ErrAgentUnreachable) || len(res.Failed) != 1 {
		t.Errorf("Failed = %v, want only %s with ErrAgentUnreachable", res.Failed, unreachable)
	}
	for id, want := range map[domain.TraceID]bool{old: false, goneCapture: false, linked: true, unreachable: true, recent: true, current: true} {
		if got := exists(t, traces, id); got != want {
			t.Errorf("trace %s exists = %v, want %v", id, got, want)
		}
	}
}

// Keeping は、トレースがいつ消えるかを、Prune が消すものと同じ決まりで返す。
func TestTraceKeeping(t *testing.T) {
	ctx := t.Context()
	traces := tracestorefake.New()
	goals := newPlainGoals(t)
	expired := versionedTrace(t, traces, 0, "v1") // v1 は 2日目に使われなくなる
	linked := versionedTrace(t, traces, 1, "v1")
	recent := versionedTrace(t, traces, 2, "v2") // v2 は 10日目に使われなくなる
	current := versionedTrace(t, traces, 10, "")
	if err := goals.AddTrace(ctx, createGoal(t, goals, "Pod ができるまで"), linked); err != nil {
		t.Fatal(err)
	}
	r := newRetention(t, traces, goals, nil, retentionStart.AddDate(0, 0, 11), nil)
	week := usecase.DefaultTraceRetention
	for id, want := range map[domain.TraceID]usecase.TraceKeeping{
		expired: {State: usecase.TraceScheduled, ExpiresAt: retentionStart.AddDate(0, 0, 2).Add(week), After: week},
		recent:  {State: usecase.TraceScheduled, ExpiresAt: retentionStart.AddDate(0, 0, 10).Add(week), After: week},
		linked:  {State: usecase.TraceLinked, After: week},
		current: {State: usecase.TraceInUse, After: week},
	} {
		if got, err := r.Keeping(ctx, id); err != nil || got != want {
			t.Errorf("Keeping(%s) = %+v, %v, want %+v", id, got, err, want)
		}
	}
	if _, err := r.Keeping(ctx, "trace-404"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Keeping(unknown) = %v, want ErrNotFound", err)
	}
}

// 前のバージョンに戻しただけで、まだ記録していないトレースは、消えないが、期限は前に決まったまま。別のバージョンに替えるとすぐに消えうるので、「使っている
// バージョン」と分けて返す。
func TestTraceKeepingOfTheRunningVersion(t *testing.T) {
	traces := tracestorefake.New()
	goals := newPlainGoals(t)
	back := versionedTrace(t, traces, 0, "v1")
	versionedTrace(t, traces, 2, "v2")
	running := func() (usecase.TraceVersion, bool) {
		return usecase.TraceVersion{Commit: "aaa", Edits: map[domain.ComponentName]domain.EditVersionID{"kube-scheduler": "v1"}}, true
	}
	now := retentionStart.AddDate(0, 0, 30)
	week := usecase.DefaultTraceRetention
	expires := retentionStart.AddDate(0, 0, 2).Add(week)
	for _, tt := range []struct {
		name    string
		running func() (usecase.TraceVersion, bool)
		want    usecase.TraceKeepState
	}{
		{"running", running, usecase.TraceRunning},
		{"another version", nil, usecase.TraceScheduled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := usecase.TraceKeeping{State: tt.want, ExpiresAt: expires, After: week}
			if got, err := newRetention(t, traces, goals, nil, now, tt.running).Keeping(t.Context(), back); err != nil || got != want {
				t.Errorf("Keeping = %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

// 今動いているバージョンのトレースは、一番新しいトレースとバージョンが違っても消さない（前のバージョンに戻してビルドし直したとき）。
func TestPruneKeepsRunningVersion(t *testing.T) {
	traces := tracestorefake.New()
	back := versionedTrace(t, traces, 0, "v1")
	versionedTrace(t, traces, 1, "v2")
	running := func() (usecase.TraceVersion, bool) {
		return usecase.TraceVersion{Commit: "aaa", Edits: map[domain.ComponentName]domain.EditVersionID{"kube-scheduler": "v1"}}, true
	}
	r := newRetention(t, traces, newPlainGoals(t), nil, retentionStart.AddDate(0, 1, 0), running)
	res, err := r.Prune(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 0 || !exists(t, traces, back) {
		t.Errorf("Prune deleted %v, want nothing (v1 is running)", res.Deleted)
	}
}

// Delete は、ゴールに結んでいないトレースをスナップショットと一緒に消し、結んだトレースは ErrConflict で残す。
func TestDeleteTrace(t *testing.T) {
	ctx := t.Context()
	traces := tracestorefake.New()
	goals := newPlainGoals(t)
	free := versionedTrace(t, traces, 0, "", "c1")
	linked := versionedTrace(t, traces, 1, "", "c2")
	if err := goals.AddTrace(ctx, createGoal(t, goals, "Pod ができるまで"), linked); err != nil {
		t.Fatal(err)
	}
	captures := &deletableCaptures{}
	r := newRetention(t, traces, goals, captures, retentionStart, nil)

	if got, err := r.Delete(ctx, free); err != nil || !slices.Equal(got, []domain.CaptureID{"c1"}) {
		t.Errorf("Delete(free) = %v, %v, want [c1]", got, err)
	}
	if _, err := r.Delete(ctx, linked); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("Delete(linked) = %v, want ErrConflict", err)
	}
	if _, err := r.Delete(ctx, "trace-404"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Delete(unknown) = %v, want ErrNotFound", err)
	}
	if exists(t, traces, free) || !exists(t, traces, linked) || !slices.Equal(captures.deleted, []domain.CaptureID{"c1"}) {
		t.Errorf("after Delete: free exists %v, linked exists %v, captures %v", exists(t, traces, free), exists(t, traces, linked), captures.deleted)
	}
}

func TestNewTraceRetentionChecksConfig(t *testing.T) {
	traces, goals := tracestorefake.New(), newPlainGoals(t)
	for name, cfg := range map[string]usecase.TraceRetentionConfig{
		"no Traces":      {Goals: goals},
		"no Goals":       {Traces: traces},
		"negative After": {Traces: traces, Goals: goals, After: -time.Hour},
	} {
		if _, err := usecase.NewTraceRetention(cfg); err == nil {
			t.Errorf("NewTraceRetention with %s = nil error", name)
		}
	}
}
