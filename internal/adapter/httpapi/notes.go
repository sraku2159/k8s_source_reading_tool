package httpapi

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// Notes はメモを作り、並べ、書き換え、消す（usecase.Notes が満たす）。
type Notes interface {
	Create(ctx context.Context, body string, links []domain.NoteLink) (domain.Note, error)
	List(ctx context.Context) ([]domain.Note, error)
	Update(ctx context.Context, id domain.NoteID, base usecase.NoteRevision, body string, links []domain.NoteLink) (domain.Note, error)
	Delete(ctx context.Context, id domain.NoteID) error
	Revision(n domain.Note) usecase.NoteRevision
}

var _ Notes = (*usecase.Notes)(nil)

// noteService は NoteService の実装。notes が nil なら failed_precondition を返す。
type noteService struct{ notes Notes }

var _ uiv1connect.NoteServiceHandler = noteService{}

var errNoNotes = fmt.Errorf("note store is not configured: %w", domain.ErrNotReady)

func (s noteService) ready() error {
	if s.notes == nil {
		return toConnectError(errNoNotes)
	}
	return nil
}

// CreateNote は uiv1connect.NoteServiceHandler を満たす。
func (s noteService) CreateNote(ctx context.Context, req *connect.Request[uiv1.CreateNoteRequest]) (*connect.Response[uiv1.CreateNoteResponse], error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	links, err := noteLinksFromProto(req.Msg.GetNote().GetLinks())
	if err != nil {
		return nil, toConnectError(err)
	}
	n, err := s.notes.Create(ctx, req.Msg.GetNote().GetBody(), links)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.CreateNoteResponse{Note: s.noteToProto(n)}), nil
}

// ListNotes は uiv1connect.NoteServiceHandler を満たす。
func (s noteService) ListNotes(ctx context.Context, _ *connect.Request[uiv1.ListNotesRequest]) (*connect.Response[uiv1.ListNotesResponse], error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ns, unreadable, err := domain.SplitUnreadable(s.notes.List(ctx))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListNotesResponse{
		Notes: commonproto.Map(ns, s.noteToProto), Unreadable: commonproto.Map(unreadable, unreadableToProto),
	}), nil
}

// UpdateNote は uiv1connect.NoteServiceHandler を満たす。
func (s noteService) UpdateNote(ctx context.Context, req *connect.Request[uiv1.UpdateNoteRequest]) (*connect.Response[uiv1.UpdateNoteResponse], error) {
	m, rev := req.Msg.GetNote(), req.Msg.GetRevision()
	if m.GetId() == "" || rev == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("an id and a revision are required"))
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	links, err := noteLinksFromProto(m.GetLinks())
	if err != nil {
		return nil, toConnectError(err)
	}
	n, err := s.notes.Update(ctx, domain.NoteID(m.GetId()), usecase.NoteRevision(rev), m.GetBody(), links)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.UpdateNoteResponse{Note: s.noteToProto(n)}), nil
}

// DeleteNote は uiv1connect.NoteServiceHandler を満たす。
func (s noteService) DeleteNote(ctx context.Context, req *connect.Request[uiv1.DeleteNoteRequest]) (*connect.Response[uiv1.DeleteNoteResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	if err := s.notes.Delete(ctx, domain.NoteID(req.Msg.GetId())); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.DeleteNoteResponse{}), nil
}

func (s noteService) noteToProto(n domain.Note) *uiv1.Note {
	return &uiv1.Note{
		Id: string(n.ID), Body: n.Body, Links: commonproto.Map(n.Links, noteLinkToProto),
		CreatedAt: commonproto.TimeToProto(n.CreatedAt), UpdatedAt: commonproto.TimeToProto(n.UpdatedAt),
		Revision: string(s.notes.Revision(n)),
	}
}

func noteLinkToProto(l domain.NoteLink) *uiv1.NoteLink {
	switch l := l.(type) {
	case domain.GoalLink:
		return &uiv1.NoteLink{Target: &uiv1.NoteLink_Goal{Goal: &uiv1.NoteGoalLink{GoalId: string(l.Goal)}}}
	case domain.SubgoalLink:
		return &uiv1.NoteLink{Target: &uiv1.NoteLink_Subgoal{Subgoal: &uiv1.NoteSubgoalLink{GoalId: string(l.Goal), SubgoalId: string(l.Subgoal)}}}
	case domain.StepLink:
		return &uiv1.NoteLink{Target: &uiv1.NoteLink_Step{Step: &uiv1.NoteStepLink{TraceId: string(l.Trace), StepId: string(l.Step)}}}
	case domain.CodeLink:
		return &uiv1.NoteLink{Target: &uiv1.NoteLink_Code{Code: &uiv1.NoteCodeLink{
			Source: string(l.Source), Commit: l.Commit, Ref: l.Ref, File: l.File, Line: int32(l.Line), Function: l.Function, Text: l.Text,
		}}}
	default:
		// domain.NoteLink を満たす型は domain の4つだけ。
		return &uiv1.NoteLink{}
	}
}

// noteLinksFromProto は付いている先を読む。種類の入っていないものがあれば domain.ErrInvalidArgument を返す。
func noteLinksFromProto(ms []*uiv1.NoteLink) ([]domain.NoteLink, error) {
	var out []domain.NoteLink
	for i, m := range ms {
		switch t := m.GetTarget().(type) {
		case *uiv1.NoteLink_Goal:
			out = append(out, domain.GoalLink{Goal: domain.GoalID(t.Goal.GetGoalId())})
		case *uiv1.NoteLink_Subgoal:
			out = append(out, domain.SubgoalLink{Goal: domain.GoalID(t.Subgoal.GetGoalId()), Subgoal: domain.SubgoalID(t.Subgoal.GetSubgoalId())})
		case *uiv1.NoteLink_Step:
			out = append(out, domain.StepLink{Trace: domain.TraceID(t.Step.GetTraceId()), Step: domain.StepID(t.Step.GetStepId())})
		case *uiv1.NoteLink_Code:
			c := t.Code
			out = append(out, domain.CodeLink{
				Source: domain.SourceName(c.GetSource()), Commit: c.GetCommit(), Ref: c.GetRef(), File: c.GetFile(), Line: int(c.GetLine()),
				Function: c.GetFunction(), Text: c.GetText(),
			})
		default:
			return nil, fmt.Errorf("note link %d has no target: %w", i, domain.ErrInvalidArgument)
		}
	}
	return out, nil
}
