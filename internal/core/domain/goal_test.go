package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func validGoal() domain.Goal {
	return domain.Goal{
		Title:     "Deployment を作ると Pod ができるまでを追う",
		Subgoals:  []domain.Subgoal{{Title: "kube-apiserver が受け取る"}, {Title: "etcd に書く", Done: true}},
		Traces:    []domain.TraceID{"t1", "t2"},
		StepNotes: []domain.StepNote{{Trace: "t1", Step: "s1", Note: "ここで書く"}, {Trace: "t2", Step: "s1"}},
		Breakpoints: []domain.GoalBreakpoint{
			{Component: "kube-controller-manager", Location: domain.Location{Function: "syncDeployment"}},
			{Component: "kube-controller-manager", Location: domain.Location{File: "pkg/controller/deployment/sync.go", Line: 10}},
		},
		Snapshots: []domain.SnapshotID{"snap-1"},
	}
}

func TestGoalValidate(t *testing.T) {
	tests := []struct {
		name   string
		change func(g *domain.Goal)
		ok     bool
	}{
		{"valid", func(*domain.Goal) {}, true},
		{"only a title", func(g *domain.Goal) { *g = domain.Goal{Title: "a"} }, true},
		{"blank title", func(g *domain.Goal) { g.Title = " \n" }, false},
		{"blank subgoal title", func(g *domain.Goal) { g.Subgoals[1].Title = "" }, false},
		{"subgoal with steps", func(g *domain.Goal) { g.Subgoals[0].Steps = domain.StepRange{Trace: "t1", From: "s1", To: "s3"} }, true},
		{"subgoal steps without trace", func(g *domain.Goal) { g.Subgoals[0].Steps = domain.StepRange{From: "s1", To: "s3"} }, false},
		{"subgoal steps without an end", func(g *domain.Goal) { g.Subgoals[0].Steps = domain.StepRange{Trace: "t1", From: "s1"} }, false},
		{"empty trace", func(g *domain.Goal) { g.Traces = append(g.Traces, "") }, false},
		{"same trace twice", func(g *domain.Goal) { g.Traces = append(g.Traces, "t1") }, false},
		{"same snapshot twice", func(g *domain.Goal) { g.Snapshots = append(g.Snapshots, "snap-1") }, false},
		{"step note without step", func(g *domain.Goal) { g.StepNotes[0].Step = "" }, false},
		{"two notes for one step", func(g *domain.Goal) { g.StepNotes[1].Trace = "t1" }, false},
		{"breakpoint without component", func(g *domain.Goal) { g.Breakpoints[0].Component = "" }, false},
		{"breakpoint without line", func(g *domain.Goal) { g.Breakpoints[1].Location.Line = 0 }, false},
		{"same breakpoint twice", func(g *domain.Goal) { g.Breakpoints = append(g.Breakpoints, g.Breakpoints[0]) }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := validGoal()
			tt.change(&g)
			err := g.Validate()
			if tt.ok && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if !tt.ok && !errors.Is(err, domain.ErrInvalidArgument) {
				t.Fatalf("Validate() = %v, want ErrInvalidArgument", err)
			}
		})
	}
}

func TestGoalClosed(t *testing.T) {
	g := validGoal()
	if g.Closed() {
		t.Fatalf("Closed() = true for an open goal")
	}
	g.ClosedAt = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	if !g.Closed() {
		t.Fatalf("Closed() = false for a closed goal")
	}
}

func TestGoalCloneDoesNotShare(t *testing.T) {
	g := validGoal()
	c := g.Clone()
	c.Subgoals[0].Title = "changed"
	c.Traces[0] = "changed"
	c.StepNotes[0].Note = "changed"
	c.Breakpoints[0].Component = "changed"
	c.Snapshots[0] = "changed"
	want := validGoal()
	if g.Subgoals[0] != want.Subgoals[0] || g.Traces[0] != want.Traces[0] || g.StepNotes[0] != want.StepNotes[0] ||
		g.Breakpoints[0] != want.Breakpoints[0] || g.Snapshots[0] != want.Snapshots[0] {
		t.Fatalf("Clone shares slices with the original: got %+v, want %+v", g, want)
	}
}
