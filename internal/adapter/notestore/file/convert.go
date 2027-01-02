package file

import (
	"fmt"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	notev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/note/v1"
)

// toProto はメモを保存形式に変換する。
func toProto(n domain.Note) (*notev1.Note, error) {
	m := &notev1.Note{
		Format: formatName, Version: formatVersion, Id: string(n.ID), Body: n.Body,
		CreatedAt: timestamppb.New(n.CreatedAt), UpdatedAt: timestamppb.New(n.UpdatedAt),
	}
	for _, l := range n.Links {
		p, err := linkToProto(l)
		if err != nil {
			return nil, err
		}
		m.Links = append(m.Links, p)
	}
	return m, nil
}

func linkToProto(l domain.NoteLink) (*notev1.Link, error) {
	switch l := l.(type) {
	case domain.GoalLink:
		return &notev1.Link{Target: &notev1.Link_Goal{Goal: &notev1.GoalLink{Goal: string(l.Goal)}}}, nil
	case domain.SubgoalLink:
		return &notev1.Link{Target: &notev1.Link_Subgoal{Subgoal: &notev1.SubgoalLink{Goal: string(l.Goal), Subgoal: string(l.Subgoal)}}}, nil
	case domain.StepLink:
		return &notev1.Link{Target: &notev1.Link_Step{Step: &notev1.StepLink{Trace: string(l.Trace), Step: string(l.Step)}}}, nil
	case domain.CodeLink:
		return &notev1.Link{Target: &notev1.Link_Code{Code: &notev1.CodeLink{
			Source: string(l.Source), Commit: l.Commit, Ref: l.Ref, File: l.File, Line: int32(l.Line), Function: l.Function, Text: l.Text,
		}}}, nil
	default:
		return nil, fmt.Errorf("note link %T has no stored form", l)
	}
}

// fromProto は保存形式からメモを作る。知らない種類の先に付いていれば、付いている先を落とさないようにエラーを返す。
func fromProto(m *notev1.Note) (domain.Note, error) {
	n := domain.Note{
		ID: domain.NoteID(m.GetId()), Body: m.GetBody(), CreatedAt: m.GetCreatedAt().AsTime(), UpdatedAt: m.GetUpdatedAt().AsTime(),
	}
	for i, p := range m.GetLinks() {
		l, err := linkFromProto(p)
		if err != nil {
			return domain.Note{}, fmt.Errorf("link %d: %w", i, err)
		}
		n.Links = append(n.Links, l)
	}
	return n, nil
}

func linkFromProto(m *notev1.Link) (domain.NoteLink, error) {
	switch t := m.GetTarget().(type) {
	case *notev1.Link_Goal:
		return domain.GoalLink{Goal: domain.GoalID(t.Goal.GetGoal())}, nil
	case *notev1.Link_Subgoal:
		return domain.SubgoalLink{Goal: domain.GoalID(t.Subgoal.GetGoal()), Subgoal: domain.SubgoalID(t.Subgoal.GetSubgoal())}, nil
	case *notev1.Link_Step:
		return domain.StepLink{Trace: domain.TraceID(t.Step.GetTrace()), Step: domain.StepID(t.Step.GetStep())}, nil
	case *notev1.Link_Code:
		c := t.Code
		return domain.CodeLink{
			Source: domain.SourceName(c.GetSource()), Commit: c.GetCommit(), Ref: c.GetRef(), File: c.GetFile(), Line: int(c.GetLine()),
			Function: c.GetFunction(), Text: c.GetText(),
		}, nil
	default:
		return nil, fmt.Errorf("unknown kind of note link")
	}
}
