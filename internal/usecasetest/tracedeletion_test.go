package usecasetest_test

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 読めないゴールがあるあいだは、選んだトレースを1つも消さず、確かめられないことを知らせる。元に戻すと消せる（ファイルの保存先）。
func TestDeleteTraceWhileAGoalIsUnreadable(t *testing.T) {
	ctx := t.Context()
	s := newDiskStores(t)
	linked := versionedTrace(t, s.traces, 0, "")
	free := versionedTrace(t, s.traces, 1, "")
	goal := linkedGoal(t, s.goals, linked)
	r := newRetention(t, s.traces, s.goals, nil, retentionStart.AddDate(0, 0, 2), nil)
	both := []domain.TraceID{free, linked}

	restore := truncate(t, s.goalFile(goal))
	p, err := r.PreviewDelete(ctx, both)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range p.Keep {
		if k.Reason != usecase.KeepUnknownLink {
			t.Errorf("Keep %s for %q, want %q", k.Trace, k.Reason, usecase.KeepUnknownLink)
		}
	}
	if len(p.Keep) != 2 || len(p.Delete) != 0 || !slices.Equal(unreadableIDs(p.UnreadableGoals), []string{"goal " + string(goal)}) {
		t.Errorf("PreviewDelete = %+v, want both kept and the goal unreadable", p)
	}
	for _, id := range both {
		if _, err := r.Delete(ctx, id); err == nil {
			t.Errorf("Delete(%s) succeeded, want an error", id)
		}
		if !exists(t, s.traces, id) {
			t.Errorf("trace %s was deleted", id)
		}
	}

	restore()
	if p, err = r.PreviewDelete(ctx, both); err != nil || !slices.Equal(p.Delete, []domain.TraceID{free}) || len(p.Keep) != 1 || p.Keep[0].Reason != usecase.KeepLinked {
		t.Errorf("PreviewDelete after restoring = %+v, %v, want only %s deleted", p, err, free)
	}
	if _, err := r.Delete(ctx, free); err != nil {
		t.Errorf("Delete after restoring = %v", err)
	}
}

// 記録を終えていないトレースは消さず、終えたら消せる（ファイルの保存先）。
func TestDeleteUnfinishedTrace(t *testing.T) {
	ctx := t.Context()
	s := newDiskStores(t)
	id, err := s.traces.Create(ctx, domain.TraceHeader{StartedAt: retentionStart})
	if err != nil {
		t.Fatal(err)
	}
	r := newRetention(t, s.traces, s.goals, nil, retentionStart, nil)
	if _, err := r.Delete(ctx, id); !errors.Is(err, domain.ErrNotReady) || !exists(t, s.traces, id) {
		t.Errorf("Delete(unfinished) = %v, want ErrNotReady and the trace kept", err)
	}
	if err := s.traces.Finish(ctx, id, domain.TraceResult{}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Delete(ctx, id); err != nil || exists(t, s.traces, id) {
		t.Errorf("Delete(finished) = %v, want the trace deleted", err)
	}
}

// ステップの行だけが壊れたトレースは、一覧には出るが読めない。一緒に消すスナップショットが分からないので残し、ほかは消せる（ファイルの
// 保存先）。
func TestDeleteTraceWithBrokenSteps(t *testing.T) {
	ctx := t.Context()
	s := newDiskStores(t)
	broken, healthy := versionedTrace(t, s.traces, 0, ""), versionedTrace(t, s.traces, 1, "")
	if err := os.WriteFile(s.traceFile(broken, "steps.jsonl"), []byte("{\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRetention(t, s.traces, s.goals, nil, retentionStart, nil)
	var unreadable *domain.UnreadableError
	if _, err := r.Delete(ctx, broken); !errors.As(err, &unreadable) {
		t.Errorf("Delete(broken) = %v, want an UnreadableError", err)
	}
	if _, err := r.Delete(ctx, healthy); err != nil {
		t.Errorf("Delete(healthy) = %v", err)
	}
	list, err := s.traces.List(ctx, domain.TraceFilter{})
	if err != nil || len(list) != 1 || list[0].ID != broken {
		t.Errorf("traces after deleting = %v, %v, want only %s", list, err, broken)
	}
}
