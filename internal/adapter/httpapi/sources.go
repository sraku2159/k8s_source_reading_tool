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
	Tokens(ctx context.Context, component domain.ComponentName, path string) ([]domain.SourceToken, error)
}

var _ Sources = (*usecase.SourceView)(nil)

// TraceReadings は、トレースを記録したときのソースで答える Sources と LineDetails を返す（usecase.TraceReadings が満たす）。
type TraceReadings interface {
	At(ctx context.Context, id domain.TraceID, component domain.ComponentName) (usecase.TraceReading, error)
}

var _ TraceReadings = (*usecase.TraceReadings)(nil)

// SourceConfig は、ソースコードの閲覧（SourceService）と書き換え（SourceEditService）に使うもの。
type SourceConfig struct {
	// View は、スタックのフレームから開くソースコードと、定義と実装と呼び出し元の一覧。nil なら failed_precondition を返す。
	View Sources
	// Lines は、ソースコードで選んだ行の周辺情報（行を変更した PR、行で判定している feature gate）。
	// nil なら failed_precondition を返す。
	Lines LineDetails
	// Traces は、トレースを記録したときのソース（usecase.TraceReadings）。nil なら、trace_id を添えた要求に
	// failed_precondition を返す。
	Traces TraceReadings
	// Definitions は、名前から引く定義の位置（説明パネルの定義）。nil なら failed_precondition を返す。
	Definitions NameDefinitions
	// References は、名前を使っている箇所（説明パネルの関連）。nil なら failed_precondition を返す。
	References NameReferences
	// UsageDocs は、名前が出てくる公式ドキュメントのページ（説明パネルの使い方）。nil なら failed_precondition を返す。
	UsageDocs UsageDocs
	// Edits は、書き換えたソースのバージョンを残し、返す。nil なら SourceEditService と、書き換えたバージョンを重ねる RebuildComponent は
	// failed_precondition を返す。
	Edits SourceEdits
}

// sourceService は SourceService の実装。
type sourceService struct{ cfg SourceConfig }

var _ uiv1connect.SourceServiceHandler = sourceService{}

var (
	errNoSources       = fmt.Errorf("source browsing is not configured: %w", domain.ErrNotReady)
	errNoTraceReadings = fmt.Errorf("reading the source of a trace is not configured: %w", domain.ErrNotReady)
)

// errNoNavigation は、CodeNavigator に聞けない理由 b のエラー。
func errNoNavigation(b usecase.NavigationBlock) error {
	return fmt.Errorf("definitions, references and colors are not available in the source of the trace (%s): %w", b, domain.ErrNotReady)
}

// reader は、要求に答える Sources と LineDetails を返す。traceID が空なら最後のビルドのソースで答えるもの（origin は nil）、
// 空でなければトレースを記録したときのソースで答えるもの。
func (s sourceService) reader(ctx context.Context, traceID, component string) (Sources, LineDetails, *usecase.TraceOrigin, error) {
	if traceID == "" {
		return s.cfg.View, s.cfg.Lines, nil, nil
	}
	if s.cfg.Traces == nil {
		return nil, nil, nil, toConnectError(errNoTraceReadings)
	}
	r, err := s.cfg.Traces.At(ctx, domain.TraceID(traceID), domain.ComponentName(component))
	if err != nil {
		return nil, nil, nil, toConnectError(err)
	}
	return r.Sources, r.Lines, &r.Origin, nil
}

// navigator は、reader のうち、CodeNavigator への問い合わせに答える Sources を返す。トレースのソースで
// 答えられなければ failed_precondition を返す。
func (s sourceService) navigator(ctx context.Context, traceID, component string) (Sources, error) {
	sources, _, origin, err := s.reader(ctx, traceID, component)
	if err == nil && origin != nil && origin.Navigation != usecase.NavigationAvailable {
		return nil, toConnectError(errNoNavigation(origin.Navigation))
	}
	return sources, err
}

// traceSourceToProto は、どのソースで開いたかを変換する。nil なら nil を返す。
func traceSourceToProto(o *usecase.TraceOrigin) *uiv1.TraceSource {
	if o == nil {
		return nil
	}
	out := &uiv1.TraceSource{Match: string(o.Match), Ref: o.Source.Resolved.Spec.Ref, Edit: string(o.Source.Edit), Navigation: string(o.Navigation)}
	if o.Current != nil {
		out.CurrentRef, out.CurrentCommit, out.CurrentEdit = o.Current.Resolved.Spec.Ref, o.Current.Resolved.Commit, string(o.Current.Edit)
	}
	return out
}

// ready は、ソースコードの閲覧がなければ failed_precondition を返す。
func (s sourceService) ready() error {
	if s.cfg.View == nil {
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
	sources, _, origin, err := s.reader(ctx, req.Msg.GetTraceId(), req.Msg.GetComponent())
	if err != nil {
		return nil, err
	}
	page, err := sources.Open(ctx, usecase.SourceRequest{
		Component: domain.ComponentName(req.Msg.GetComponent()),
		File:      req.Msg.GetFile(),
		Line:      int(req.Msg.GetLine()),
	})
	if errors.Is(err, usecase.ErrOutsideRepository) {
		return connect.NewResponse(&uiv1.OpenSourceResponse{
			Component: req.Msg.GetComponent(), Line: req.Msg.GetLine(), OutsideRepository: true, TraceSource: traceSourceToProto(origin),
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
		TraceSource:     traceSourceToProto(origin),
		Library:         libraryToProto(page.Library),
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
	entries, err := s.cfg.View.ListDir(ctx, domain.ComponentName(req.Msg.GetComponent()), req.Msg.GetDir())
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListSourceDirResponse{Entries: commonproto.Map(entries, dirEntryToProto)}), nil
}

// FindDefinition は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) FindDefinition(ctx context.Context, req *connect.Request[uiv1.FindDefinitionRequest]) (*connect.Response[uiv1.FindDefinitionResponse], error) {
	links, err := s.navigate(ctx, req.Msg.GetTraceId(), req.Msg.GetComponent(), req.Msg.GetPosition(), Sources.Definition)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.FindDefinitionResponse{Links: links}), nil
}

// FindImplementations は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) FindImplementations(ctx context.Context, req *connect.Request[uiv1.FindImplementationsRequest]) (*connect.Response[uiv1.FindImplementationsResponse], error) {
	links, err := s.navigate(ctx, req.Msg.GetTraceId(), req.Msg.GetComponent(), req.Msg.GetPosition(), Sources.Implementations)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.FindImplementationsResponse{Links: links}), nil
}

// FindCallers は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) FindCallers(ctx context.Context, req *connect.Request[uiv1.FindCallersRequest]) (*connect.Response[uiv1.FindCallersResponse], error) {
	links, err := s.navigate(ctx, req.Msg.GetTraceId(), req.Msg.GetComponent(), req.Msg.GetPosition(), Sources.Callers)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.FindCallersResponse{Links: links}), nil
}

// GetSourceTokens は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) GetSourceTokens(ctx context.Context, req *connect.Request[uiv1.GetSourceTokensRequest]) (*connect.Response[uiv1.GetSourceTokensResponse], error) {
	if err := requireComponent(req.Msg.GetComponent()); err != nil {
		return nil, err
	}
	if req.Msg.GetPath() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("path is required"))
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	sources, err := s.navigator(ctx, req.Msg.GetTraceId(), req.Msg.GetComponent())
	if err != nil {
		return nil, err
	}
	tokens, err := sources.Tokens(ctx, domain.ComponentName(req.Msg.GetComponent()), req.Msg.GetPath())
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetSourceTokensResponse{Data: sourceTokensData(tokens)}), nil
}

// sourceTokenKinds は、語の種類ごとの proto の値。
var sourceTokenKinds = map[domain.SourceTokenKind]uiv1.SourceTokenKind{
	domain.SourceTokenKeyword:         uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_KEYWORD,
	domain.SourceTokenComment:         uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_COMMENT,
	domain.SourceTokenString:          uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_STRING,
	domain.SourceTokenNumber:          uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_NUMBER,
	domain.SourceTokenPackage:         uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_PACKAGE,
	domain.SourceTokenType:            uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_TYPE,
	domain.SourceTokenTypeParameter:   uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_TYPE_PARAMETER,
	domain.SourceTokenParameter:       uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_PARAMETER,
	domain.SourceTokenLocalVariable:   uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_LOCAL_VARIABLE,
	domain.SourceTokenPackageVariable: uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_PACKAGE_VARIABLE,
	domain.SourceTokenConstant:        uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_CONSTANT,
	domain.SourceTokenField:           uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_FIELD,
	domain.SourceTokenFunction:        uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_FUNCTION,
	domain.SourceTokenMethod:          uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_METHOD,
	domain.SourceTokenLabel:           uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_LABEL,
}

// sourceTokensData は、語を GetSourceTokensResponse.data の形（語ごとに、行、列、長さ、種類の4つの数）にする。
// proto に種類のない語（決まった種類でないもの）は落とす。
func sourceTokensData(tokens []domain.SourceToken) []uint32 {
	data := make([]uint32, 0, 4*len(tokens))
	for _, t := range tokens {
		kind, ok := sourceTokenKinds[t.Kind]
		if !ok || t.Line < 1 || t.Column < 1 || t.Length < 1 {
			continue
		}
		data = append(data, uint32(t.Line), uint32(t.Column), uint32(t.Length), uint32(kind))
	}
	return data
}

// navigate は、component（traceID が空でなければ、そのトレースを記録したときのソース）の pos から find（定義か実装か呼び出し元）で位置を引き、proto の形にして返す。
func (s sourceService) navigate(
	ctx context.Context, traceID, component string, pos *uiv1.SourcePosition,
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
	sources, err := s.navigator(ctx, traceID, component)
	if err != nil {
		return nil, err
	}
	links, err := find(sources, ctx, domain.ComponentName(component), domain.Position{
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
		Library:   libraryToProto(l.Library),
	}
}

// libraryToProto は、ライブラリのファイルを変換する。nil（リポジトリのファイル）なら nil を返す。
func libraryToProto(f *domain.LibraryFile) *uiv1.LibraryFile {
	if f == nil {
		return nil
	}
	return &uiv1.LibraryFile{Module: f.Module, Version: f.Version, Path: f.Path}
}

func dirEntryToProto(e domain.DirEntry) *uiv1.SourceDirEntry {
	return &uiv1.SourceDirEntry{Name: e.Name, Dir: e.Dir}
}
