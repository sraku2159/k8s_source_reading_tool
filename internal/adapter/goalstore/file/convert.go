package file

import (
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	goalv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/goal/v1"
)

// toProto は、ゴールを保存形式に変換する。seq は最後に書いた順の番号。
func toProto(g domain.Goal, seq int64) *goalv1.Goal {
	m := &goalv1.Goal{
		Format: formatName, Version: formatVersion,
		Id: string(g.ID), Title: g.Title, Object: g.Object, Note: g.Note, Conclusion: g.Conclusion, NotesMoved: g.NotesMoved,
		CreatedAt: timestamppb.New(g.CreatedAt), UpdatedAt: timestamppb.New(g.UpdatedAt), Seq: seq,
	}
	if g.Closed() {
		m.ClosedAt = timestamppb.New(g.ClosedAt)
	}
	for _, s := range g.Subgoals {
		m.Subgoals = append(m.Subgoals, &goalv1.Subgoal{Id: string(s.ID), Title: s.Title, Done: s.Done, Note: s.Note, Steps: stepRangeToProto(s.Steps)})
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
	m.Probes = probesToProto(g.Probes)
	return m
}

// fromProto は、保存形式からゴールを作る。
func fromProto(m *goalv1.Goal) domain.Goal {
	g := domain.Goal{
		ID: domain.GoalID(m.GetId()), Title: m.GetTitle(), Object: m.GetObject(), Note: m.GetNote(), Conclusion: m.GetConclusion(), NotesMoved: m.GetNotesMoved(),
		CreatedAt: m.GetCreatedAt().AsTime(), UpdatedAt: m.GetUpdatedAt().AsTime(),
	}
	if m.GetClosedAt() != nil {
		g.ClosedAt = m.GetClosedAt().AsTime()
	}
	for _, s := range m.GetSubgoals() {
		g.Subgoals = append(g.Subgoals, domain.Subgoal{ID: domain.SubgoalID(s.GetId()), Title: s.GetTitle(), Done: s.GetDone(), Note: s.GetNote(), Steps: stepRangeFromProto(s.GetSteps())})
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
	g.Probes = probesFromProto(m.GetProbes())
	return g
}

// probesToProto は、ゴールで重ねる観測する箇所を保存形式に変換する。何も重ねていなければ書かない。
func probesToProto(p domain.GoalProbes) *goalv1.Probes {
	if p.IsZero() {
		return nil
	}
	m := &goalv1.Probes{}
	for _, a := range p.Added {
		m.Added = append(m.Added, addedProbeToProto(a))
	}
	for _, r := range p.Removed {
		m.Removed = append(m.Removed, &goalv1.ProbeRef{Component: string(r.Component), Id: string(r.ID)})
	}
	return m
}

func addedProbeToProto(a domain.AddedProbe) *goalv1.AddedProbe {
	p := a.Probe
	m := &goalv1.AddedProbe{
		Id: string(p.ID), Component: string(p.Component), Function: p.Function, File: p.File, Line: int32(p.Line),
		Return: p.Return, Detail: string(p.Detail), Condition: p.Condition, StepKind: p.StepKind,
		Description: p.Description, Commit: a.Commit,
	}
	for _, x := range p.Extract {
		m.Extract = append(m.Extract, &goalv1.ProbeExtraction{Name: x.Name, Expr: x.Expr})
	}
	return m
}

// probesFromProto は、保存形式からゴールで重ねる観測する箇所を作る。書いていなければゼロ値を返す。
func probesFromProto(m *goalv1.Probes) domain.GoalProbes {
	var p domain.GoalProbes
	for _, a := range m.GetAdded() {
		p.Added = append(p.Added, addedProbeFromProto(a))
	}
	for _, r := range m.GetRemoved() {
		p.Removed = append(p.Removed, domain.ProbeRef{Component: domain.ComponentName(r.GetComponent()), ID: domain.ProbeID(r.GetId())})
	}
	return p
}

func addedProbeFromProto(m *goalv1.AddedProbe) domain.AddedProbe {
	p := domain.Probe{
		ID: domain.ProbeID(m.GetId()), Component: domain.ComponentName(m.GetComponent()), Function: m.GetFunction(),
		File: m.GetFile(), Line: int(m.GetLine()), Return: m.GetReturn(), Detail: domain.DetailLevel(m.GetDetail()),
		Condition: m.GetCondition(), StepKind: m.GetStepKind(), Description: m.GetDescription(),
	}
	for _, x := range m.GetExtract() {
		p.Extract = append(p.Extract, domain.Extraction{Name: x.GetName(), Expr: x.GetExpr()})
	}
	return domain.AddedProbe{Probe: p, Commit: m.GetCommit()}
}

// stepRangeToProto は、サブゴールのステップの範囲を保存形式に変換する。範囲がなければ書かない。
func stepRangeToProto(r domain.StepRange) *goalv1.StepRange {
	if r.IsZero() {
		return nil
	}
	return &goalv1.StepRange{
		Trace: string(r.Trace), From: string(r.From), To: string(r.To),
		StepIds: commonproto.Map(r.StepIDs, func(id domain.StepID) string { return string(id) }),
	}
}

func stepRangeFromProto(m *goalv1.StepRange) domain.StepRange {
	return domain.StepRange{
		Trace: domain.TraceID(m.GetTrace()), From: domain.StepID(m.GetFrom()), To: domain.StepID(m.GetTo()),
		StepIDs: commonproto.Map(m.GetStepIds(), func(id string) domain.StepID { return domain.StepID(id) }),
	}
}
