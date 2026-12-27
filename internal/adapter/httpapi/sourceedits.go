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

// SourceEdits は、読む画面やエージェントがソースを書き換えたバージョンを残し、返す（usecase.SourceEditor が満たす）。
type SourceEdits interface {
	Save(ctx context.Context, req usecase.EditRequest) (domain.EditVersionID, error)
	List(ctx context.Context, component domain.ComponentName) ([]domain.EditVersion, error)
	Get(ctx context.Context, id domain.EditVersionID) (domain.EditVersion, error)
}

var _ SourceEdits = (*usecase.SourceEditor)(nil)

// sourceEditService は SourceEditService の実装。
type sourceEditService struct {
	// edits はバージョンの保存先。nil なら failed_precondition を返す。
	edits SourceEdits
}

var _ uiv1connect.SourceEditServiceHandler = sourceEditService{}

var errNoSourceEdits = fmt.Errorf("source edits are not configured: %w", domain.ErrNotReady)

// ready は、バージョンの保存先がなければ failed_precondition を返す。
func (s sourceEditService) ready() error {
	if s.edits == nil {
		return toConnectError(errNoSourceEdits)
	}
	return nil
}

// SaveSourceEdit は uiv1connect.SourceEditServiceHandler を満たす。
func (s sourceEditService) SaveSourceEdit(ctx context.Context, req *connect.Request[uiv1.SaveSourceEditRequest]) (*connect.Response[uiv1.SaveSourceEditResponse], error) {
	if err := requireComponent(req.Msg.GetComponent()); err != nil {
		return nil, err
	}
	author, ok := editAuthorFromProto(req.Msg.GetAuthor())
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("author %v is not human or agent", req.Msg.GetAuthor()))
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	id, err := s.edits.Save(ctx, usecase.EditRequest{
		Component: domain.ComponentName(req.Msg.GetComponent()),
		Base:      domain.EditVersionID(req.Msg.GetBase()),
		Path:      req.Msg.GetPath(),
		Content:   []byte(req.Msg.GetContent()),
		Author:    author,
		Note:      req.Msg.GetNote(),
	})
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.SaveSourceEditResponse{Id: string(id)}), nil
}

// ListSourceEdits は uiv1connect.SourceEditServiceHandler を満たす。
func (s sourceEditService) ListSourceEdits(ctx context.Context, req *connect.Request[uiv1.ListSourceEditsRequest]) (*connect.Response[uiv1.ListSourceEditsResponse], error) {
	if err := requireComponent(req.Msg.GetComponent()); err != nil {
		return nil, err
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	vs, unreadable, err := domain.SplitUnreadable(s.edits.List(ctx, domain.ComponentName(req.Msg.GetComponent())))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListSourceEditsResponse{
		Edits: commonproto.Map(vs, sourceEditToProto), Unreadable: commonproto.Map(unreadable, unreadableToProto),
	}), nil
}

// GetSourceEdit は uiv1connect.SourceEditServiceHandler を満たす。
func (s sourceEditService) GetSourceEdit(ctx context.Context, req *connect.Request[uiv1.GetSourceEditRequest]) (*connect.Response[uiv1.GetSourceEditResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	v, err := s.edits.Get(ctx, domain.EditVersionID(req.Msg.GetId()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetSourceEditResponse{Edit: sourceEditToProto(v)}), nil
}

func sourceEditToProto(v domain.EditVersion) *uiv1.SourceEdit {
	return &uiv1.SourceEdit{
		Id:        string(v.ID),
		Source:    string(v.Source),
		Commit:    v.Commit,
		Parent:    string(v.Parent),
		Author:    editAuthorToProto(v.Author),
		Note:      v.Note,
		CreatedAt: commonproto.TimeToProto(v.CreatedAt),
		Files: commonproto.Map(v.Files, func(f domain.EditedFile) *uiv1.SourceEditFile {
			return &uiv1.SourceEditFile{Path: f.Path, Content: string(f.Content)}
		}),
	}
}

func editAuthorToProto(a domain.EditAuthorKind) uiv1.SourceEditAuthor {
	switch a {
	case domain.EditByHuman:
		return uiv1.SourceEditAuthor_SOURCE_EDIT_AUTHOR_HUMAN
	case domain.EditByAgent:
		return uiv1.SourceEditAuthor_SOURCE_EDIT_AUTHOR_AGENT
	default:
		return uiv1.SourceEditAuthor_SOURCE_EDIT_AUTHOR_UNSPECIFIED
	}
}

func editAuthorFromProto(a uiv1.SourceEditAuthor) (domain.EditAuthorKind, bool) {
	switch a {
	case uiv1.SourceEditAuthor_SOURCE_EDIT_AUTHOR_HUMAN:
		return domain.EditByHuman, true
	case uiv1.SourceEditAuthor_SOURCE_EDIT_AUTHOR_AGENT:
		return domain.EditByAgent, true
	default:
		return "", false
	}
}
