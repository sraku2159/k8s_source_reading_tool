package usecase

import (
	"errors"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func baseGoal() domain.Goal {
	return domain.Goal{
		ID:         "goal-1",
		Title:      "Deployment から Pod ができるまで",
		Object:     "kind: Deployment",
		Subgoals:   []domain.Subgoal{{Title: "ReplicaSet", Done: true, Note: "n"}},
		Note:       "メモ",
		Conclusion: "結論",
		Traces:     []domain.TraceID{"t1"},
		StepNotes:  []domain.StepNote{{Trace: "t1", Step: "s1", Note: "n"}},
		Snapshots:  []domain.SnapshotID{"s1"},
		Breakpoints: []domain.GoalBreakpoint{
			{Component: "kube-scheduler", Location: domain.Location{Function: "f"}},
		},
		CreatedAt: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC),
	}
}

// バージョンは、UpdateGoal で書き換える項目だけで決まる。
func TestContentRevision(t *testing.T) {
	jst := time.FixedZone("JST", 9*60*60)
	closed := time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		edit func(g domain.Goal) domain.Goal
		same bool
	}{
		{"ID", func(g domain.Goal) domain.Goal { g.ID = "goal-2"; return g }, true},
		{"時刻", func(g domain.Goal) domain.Goal {
			g.UpdatedAt = g.UpdatedAt.Add(time.Hour)
			g.CreatedAt = time.Time{}
			return g
		}, true},
		{"ブレークポイント", func(g domain.Goal) domain.Goal { g.Breakpoints = nil; return g }, true},
		{"スナップショット", func(g domain.Goal) domain.Goal { g.Snapshots = nil; return g }, true},
		{"トレース", func(g domain.Goal) domain.Goal { g.Traces = append(g.Clone().Traces, "t2"); return g }, true},
		{"文", func(g domain.Goal) domain.Goal { g.Title += "!"; return g }, false},
		{"YAML", func(g domain.Goal) domain.Goal { g.Object = ""; return g }, false},
		{"メモ", func(g domain.Goal) domain.Goal { g.Note = "別のメモ"; return g }, false},
		{"結論", func(g domain.Goal) domain.Goal { g.Conclusion = ""; return g }, false},
		{"閉じる", func(g domain.Goal) domain.Goal { g.ClosedAt = closed; return g }, false},
		{"サブゴールを読み終える", func(g domain.Goal) domain.Goal {
			g.Subgoals = []domain.Subgoal{{Title: "ReplicaSet", Done: false, Note: "n"}}
			return g
		}, false},
		{"サブゴールの範囲のステップ", func(g domain.Goal) domain.Goal {
			g = g.Clone()
			g.Subgoals[0].Steps = domain.StepRange{Trace: "t1", From: "s1", To: "s2", StepIDs: []domain.StepID{"s1", "s3", "s2"}}
			return g
		}, false},
		{"サブゴールの範囲", func(g domain.Goal) domain.Goal {
			g.Subgoals = []domain.Subgoal{{Title: "ReplicaSet", Done: true, Note: "n", Steps: domain.StepRange{Trace: "t1", From: "s1", To: "s2"}}}
			return g
		}, false},
		{"ステップのメモ", func(g domain.Goal) domain.Goal { g.StepNotes = nil; return g }, false},
		// 長さを前に付けるので、項目の境目がずれた中身は別のバージョンになる。
		{"境目", func(g domain.Goal) domain.Goal { g.Title, g.Object = g.Title+g.Object, ""; return g }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := baseGoal()
			got := contentRevision(tc.edit(g.Clone())) == contentRevision(g)
			if got != tc.same {
				t.Errorf("same revision = %v, want %v", got, tc.same)
			}
		})
	}

	a, b := baseGoal(), baseGoal()
	a.ClosedAt, b.ClosedAt = closed, closed.In(jst)
	if contentRevision(a) != contentRevision(b) {
		t.Error("the same closing time in another time zone changed the revision")
	}
	empty, nilSlices := domain.Goal{Title: "t", Subgoals: []domain.Subgoal{}}, domain.Goal{Title: "t"}
	if contentRevision(empty) != contentRevision(nilSlices) {
		t.Error("an empty slice and nil gave different revisions")
	}
}

func TestCASGoalsMerge(t *testing.T) {
	current := baseGoal()
	proposed := baseGoal()
	proposed.Note = "書き換えたメモ"
	var c CASGoals

	got, err := c.Merge(c.Revision(current), current, proposed)
	if err != nil {
		t.Fatalf("Merge with the current revision: %v", err)
	}
	if got.Note != proposed.Note {
		t.Errorf("Merge with the current revision: Note = %q, want %q", got.Note, proposed.Note)
	}

	stale := c.Revision(proposed) // 別のタブが保存する前に読んだバージョンのつもり
	if _, err := c.Merge(stale, current, proposed); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("Merge with a stale revision: got %v, want ErrConflict", err)
	}
	if _, err := c.Merge("", current, proposed); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("Merge with an empty revision: got %v, want ErrConflict", err)
	}
}
