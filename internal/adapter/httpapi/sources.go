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

// Sources は、スタックのフレームからソースコードを開き、定義と実装と呼び出し元の一覧を返す（usecase.SourceView が満たす）。
type Sources interface {
	Open(ctx context.Context, req usecase.SourceRequest) (usecase.SourcePage, error)
	ListDir(ctx context.Context, component domain.ComponentName, dir string) ([]domain.DirEntry, error)
	Definition(ctx context.Context, component domain.ComponentName, pos domain.Position) ([]usecase.SourceLink, error)
	Implementations(ctx context.Context, component domain.ComponentName, pos domain.Position) ([]usecase.SourceLink, error)
	Callers(ctx context.Context, component domain.ComponentName, pos domain.Position) ([]usecase.SourceLink, error)
}

var _ Sources = (*usecase.SourceView)(nil)

// sourceService は SourceService の実装。
type sourceService struct {
	sources Sources
	// lines は、選んだ行の周辺情報（行を変更した PR と、行で判定している feature gate）。nil なら failed_precondition。
	lines LineDetails
	// names は、名前から引く定義の位置（説明パネルの定義）。nil なら failed_precondition。
	names NameDefinitions
	// refs は、名前を使っている箇所（説明パネルの関連）。nil なら failed_precondition。
	refs NameReferences
}

var _ uiv1connect.SourceServiceHandler = sourceService{}

var errNoSources = fmt.Errorf("source browsing is not configured: %w", domain.ErrNotReady)

// ready は、ソースコードの閲覧がなければ failed_precondition を返す。
func (s sourceService) ready() error {
	if s.sources == nil {
		return toConnectError(errNoSources)
	}
	return nil
}

// OpenSource は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) OpenSource(ctx context.Context, req *connect.Request[uiv1.OpenSourceRequest]) (*connect.Response[uiv1.OpenSourceResponse], error) {
	if err := requireComponent(req.Msg.GetComponent()); err != nil {
		return nil, err
	}
	if req.Msg.GetFile() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("file is required"))
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	page, err := s.sources.Open(ctx, usecase.SourceRequest{
		Component: domain.ComponentName(req.Msg.GetComponent()),
		File:      req.Msg.GetFile(),
		Line:      int(req.Msg.GetLine()),
	})
	if errors.Is(err, usecase.ErrOutsideRepository) {
		return connect.NewResponse(&uiv1.OpenSourceResponse{
			Component: req.Msg.GetComponent(), Line: req.Msg.GetLine(), OutsideRepository: true,
		}), nil
	}
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.OpenSourceResponse{
		Component:       string(page.Component),
		Path:            page.Path,
		Line:            int64(page.Line),
		Content:         string(page.Content),
		Commit:          page.Commit,
		Permalink:       page.Permalink,
		Dirty:           page.Dirty,
		Edit:            string(page.Edit),
		Edited:          page.Edited,
		OriginalContent: string(page.Original),
	}), nil
}

// ListSourceDir は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) ListSourceDir(ctx context.Context, req *connect.Request[uiv1.ListSourceDirRequest]) (*connect.Response[uiv1.ListSourceDirResponse], error) {
	if err := requireComponent(req.Msg.GetComponent()); err != nil {
		return nil, err
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	entries, err := s.sources.ListDir(ctx, domain.ComponentName(req.Msg.GetComponent()), req.Msg.GetDir())
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListSourceDirResponse{Entries: commonproto.Map(entries, dirEntryToProto)}), nil
}

// FindDefinition は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) FindDefinition(ctx context.Context, req *connect.Request[uiv1.FindDefinitionRequest]) (*connect.Response[uiv1.FindDefinitionResponse], error) {
	links, err := s.navigate(ctx, req.Msg.GetComponent(), req.Msg.GetPosition(), Sources.Definition)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.FindDefinitionResponse{Links: links}), nil
}

// FindImplementations は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) FindImplementations(ctx context.Context, req *connect.Request[uiv1.FindImplementationsRequest]) (*connect.Response[uiv1.FindImplementationsResponse], error) {
	links, err := s.navigate(ctx, req.Msg.GetComponent(), req.Msg.GetPosition(), Sources.Implementations)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.FindImplementationsResponse{Links: links}), nil
}

// FindCallers は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) FindCallers(ctx context.Context, req *connect.Request[uiv1.FindCallersRequest]) (*connect.Response[uiv1.FindCallersResponse], error) {
	links, err := s.navigate(ctx, req.Msg.GetComponent(), req.Msg.GetPosition(), Sources.Callers)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.FindCallersResponse{Links: links}), nil
}

// navigate は、component の pos から find（定義か実装か呼び出し元）で位置を引き、proto の形にして返す。
func (s sourceService) navigate(
	ctx context.Context, component string, pos *uiv1.SourcePosition,
	find func(Sources, context.Context, domain.ComponentName, domain.Position) ([]usecase.SourceLink, error),
) ([]*uiv1.SourceLink, error) {
	if err := requireComponent(component); err != nil {
		return nil, err
	}
	if pos.GetPath() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("position.path is required"))
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	links, err := find(s.sources, ctx, domain.ComponentName(component), domain.Position{
		File: pos.GetPath(), Line: int(pos.GetLine()), Column: int(pos.GetColumn()),
	})
	if err != nil {
		return nil, toConnectError(err)
	}
	return commonproto.Map(links, sourceLinkToProto), nil
}

func sourceLinkToProto(l usecase.SourceLink) *uiv1.SourceLink {
	return &uiv1.SourceLink{
		Position: &uiv1.SourcePosition{
			Path: l.Position.File, Line: int64(l.Position.Line), Column: int64(l.Position.Column),
		},
		Permalink: l.Permalink,
	}
}

func dirEntryToProto(e domain.DirEntry) *uiv1.SourceDirEntry {
	return &uiv1.SourceDirEntry{Name: e.Name, Dir: e.Dir}
}
