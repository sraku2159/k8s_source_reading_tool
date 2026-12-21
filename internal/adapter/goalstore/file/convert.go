package file

import (
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	goalv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/goal/v1"
)

// toProto は、ゴールを保存形式に写す。seq は最後に書いた順の番号。
func toProto(g domain.Goal, seq int64) *goalv1.Goal {
	m := &goalv1.Goal{
		Format: formatName, Version: formatVersion,
		Id: string(g.ID), Title: g.Title, Object: g.Object, Note: g.Note, Conclusion: g.Conclusion,
		CreatedAt: timestamppb.New(g.CreatedAt), UpdatedAt: timestamppb.New(g.UpdatedAt), Seq: seq,
	}
	if g.Closed() {
		m.ClosedAt = timestamppb.New(g.ClosedAt)
	}
	for _, s := range g.Subgoals {
		m.Subgoals = append(m.Subgoals, &goalv1.Subgoal{Title: s.Title, Done: s.Done, Note: s.Note, Steps: stepRangeToProto(s.Steps)})
	}
	for _, t := range g.Traces {
		m.Traces = append(m.Traces, string(t))
	}
	for _, n := range g.StepNotes {
		m.StepNotes = append(m.StepNotes, &goalv1.StepNote{Trace: string(n.Trace), Step: string(n.Step), Note: n.Note})
	}
	for _, b := range g.Breakpoints {
		m.Breakpoints = append(m.Breakpoints, &goalv1.Breakpoint{
			Component: string(b.Component), File: b.Location.File, Line: int32(b.Location.Line), Function: b.Location.Function,
		})
	}
	for _, s := range g.Snapshots {
		m.Snapshots = append(m.Snapshots, string(s))
	}
	return m
}

// fromProto は、保存形式からゴールを作る。
func fromProto(m *goalv1.Goal) domain.Goal {
	g := domain.Goal{
		ID: domain.GoalID(m.GetId()), Title: m.GetTitle(), Object: m.GetObject(), Note: m.GetNote(), Conclusion: m.GetConclusion(),
		CreatedAt: m.GetCreatedAt().AsTime(), UpdatedAt: m.GetUpdatedAt().AsTime(),
	}
	if m.GetClosedAt() != nil {
		g.ClosedAt = m.GetClosedAt().AsTime()
	}
	for _, s := range m.GetSubgoals() {
		g.Subgoals = append(g.Subgoals, domain.Subgoal{Title: s.GetTitle(), Done: s.GetDone(), Note: s.GetNote(), Steps: stepRangeFromProto(s.GetSteps())})
	}
	for _, t := range m.GetTraces() {
		g.Traces = append(g.Traces, domain.TraceID(t))
	}
	for _, n := range m.GetStepNotes() {
		g.StepNotes = append(g.StepNotes, domain.StepNote{Trace: domain.TraceID(n.GetTrace()), Step: domain.StepID(n.GetStep()), Note: n.GetNote()})
	}
	for _, b := range m.GetBreakpoints() {
		g.Breakpoints = append(g.Breakpoints, domain.GoalBreakpoint{
			Component: domain.ComponentName(b.GetComponent()),
			Location:  domain.Location{File: b.GetFile(), Line: int(b.GetLine()), Function: b.GetFunction()},
		})
	}
	for _, s := range m.GetSnapshots() {
		g.Snapshots = append(g.Snapshots, domain.SnapshotID(s))
	}
	return g
}

// stepRangeToProto は、サブゴールのステップの範囲を保存形式に写す。範囲がなければ書かない。
func stepRangeToProto(r domain.StepRange) *goalv1.StepRange {
	if r.IsZero() {
		return nil
	}
	return &goalv1.StepRange{Trace: string(r.Trace), From: string(r.From), To: string(r.To)}
}

func stepRangeFromProto(m *goalv1.StepRange) domain.StepRange {
	return domain.StepRange{Trace: domain.TraceID(m.GetTrace()), From: domain.StepID(m.GetFrom()), To: domain.StepID(m.GetTo())}
}
