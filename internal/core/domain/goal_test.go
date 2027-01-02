package domain_test

import (
	"errors"
	"reflect"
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
		Probes: domain.GoalProbes{
			Added: []domain.AddedProbe{
				{Probe: entryProbe("sync-entry")},
				{Probe: lineProbe("sync-line"), Commit: "abc123"},
			},
			Removed: []domain.ProbeRef{{Component: "kube-controller-manager", ID: "builtin-1"}},
		},
	}
}

func entryProbe(id domain.ProbeID) domain.Probe {
	return domain.Probe{
		ID: id, Component: "kube-controller-manager", Detail: domain.DetailStep, StepKind: "deployment-sync",
		Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
		Extract:  []domain.Extraction{{Name: "key", Expr: "key"}},
	}
}

func lineProbe(id domain.ProbeID) domain.Probe {
	p := entryProbe(id)
	p.File, p.Line = "pkg/controller/deployment/sync.go", 10
	return p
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
		{"same subgoal ID twice", func(g *domain.Goal) { g.Subgoals[0].ID, g.Subgoals[1].ID = "sg-1", "sg-1" }, false},
		{"subgoals with and without IDs", func(g *domain.Goal) {
			g.Subgoals[0].ID = "sg-1"
			g.Subgoals = append(g.Subgoals, domain.Subgoal{Title: "c"})
		}, true},
		{"subgoal with steps", func(g *domain.Goal) { g.Subgoals[0].Steps = domain.StepRange{Trace: "t1", From: "s1", To: "s3"} }, true},
		{"subgoal with every step", func(g *domain.Goal) {
			g.Subgoals[0].Steps = domain.StepRange{Trace: "t1", From: "s2", To: "s3", StepIDs: []domain.StepID{"s2", "s1", "s3"}}
		}, true},
		{"subgoal with only one step", func(g *domain.Goal) {
			g.Subgoals[0].Steps = domain.StepRange{Trace: "t1", From: "s2", To: "s2", StepIDs: []domain.StepID{"s2"}}
		}, true},
		{"subgoal steps that start elsewhere", func(g *domain.Goal) {
			g.Subgoals[0].Steps = domain.StepRange{Trace: "t1", From: "s1", To: "s3", StepIDs: []domain.StepID{"s2", "s1", "s3"}}
		}, false},
		{"subgoal steps that end elsewhere", func(g *domain.Goal) {
			g.Subgoals[0].Steps = domain.StepRange{Trace: "t1", From: "s2", To: "s1", StepIDs: []domain.StepID{"s2", "s1", "s3"}}
		}, false},
		{"same subgoal step twice", func(g *domain.Goal) {
			g.Subgoals[0].Steps = domain.StepRange{Trace: "t1", From: "s1", To: "s3", StepIDs: []domain.StepID{"s1", "s2", "s2", "s3"}}
		}, false},
		{"subgoal steps without the range", func(g *domain.Goal) {
			g.Subgoals[0].Steps = domain.StepRange{StepIDs: []domain.StepID{"s1"}}
		}, false},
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
		{"invalid added probe", func(g *domain.Goal) { g.Probes.Added[0].Probe.StepKind = "" }, false},
		{"line probe without commit", func(g *domain.Goal) { g.Probes.Added[1].Commit = "" }, false},
		{"entry probe with commit", func(g *domain.Goal) { g.Probes.Added[0].Commit = "abc123" }, false},
		{"same added probe twice", func(g *domain.Goal) { g.Probes.Added = append(g.Probes.Added, g.Probes.Added[0]) }, false},
		{"added probe in another component", func(g *domain.Goal) {
			p := entryProbe("sync-entry")
			p.Component = "kube-scheduler"
			g.Probes.Added = append(g.Probes.Added, domain.AddedProbe{Probe: p})
		}, true},
		{"removed probe without ID", func(g *domain.Goal) { g.Probes.Removed[0].ID = "" }, false},
		{"same removed probe twice", func(g *domain.Goal) { g.Probes.Removed = append(g.Probes.Removed, g.Probes.Removed[0]) }, false},
		{"added and removed the same ID", func(g *domain.Goal) {
			g.Probes.Removed = append(g.Probes.Removed, g.Probes.Added[0].Ref())
		}, true},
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
	withRange := func() domain.Goal {
		g := validGoal()
		g.Subgoals[0].Steps = domain.StepRange{Trace: "t1", From: "s2", To: "s1", StepIDs: []domain.StepID{"s2", "s1"}}
		return g
	}
	g := withRange()
	c := g.Clone()
	c.Subgoals[0].Title = "changed"
	c.Subgoals[0].Steps.StepIDs[0] = "changed"
	c.Traces[0] = "changed"
	c.StepNotes[0].Note = "changed"
	c.Breakpoints[0].Component = "changed"
	c.Snapshots[0] = "changed"
	c.Probes.Added[0].Probe.Extract[0].Expr = "changed"
	c.Probes.Removed[0].ID = "changed"
	want := withRange()
	if !reflect.DeepEqual(g.Subgoals[0], want.Subgoals[0]) || g.Traces[0] != want.Traces[0] || g.StepNotes[0] != want.StepNotes[0] ||
		g.Breakpoints[0] != want.Breakpoints[0] || g.Snapshots[0] != want.Snapshots[0] ||
		g.Probes.Added[0].Probe.Extract[0] != want.Probes.Added[0].Probe.Extract[0] || g.Probes.Removed[0] != want.Probes.Removed[0] {
		t.Fatalf("Clone shares slices with the original: got %+v, want %+v", g, want)
	}
}
