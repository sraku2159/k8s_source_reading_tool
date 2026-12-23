package httpapi

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/docsite"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// UsageDocs は、説明パネルの「使い方」のために、名前が出てくる公式ドキュメントのページと、その本文を返す
// （usecase.UsageDocs が満たす）。
type UsageDocs interface {
	Kind(ctx context.Context, gvk domain.GroupVersionKind) (usecase.UsagePages, error)
	FeatureGate(ctx context.Context, name string) (usecase.UsagePages, error)
	Flag(ctx context.Context, component domain.ComponentName, name string) (usecase.UsagePages, error)
	Page(ctx context.Context, version domain.KubeVersion, path string) (usecase.UsagePage, error)
}

var _ UsageDocs = (*usecase.UsageDocs)(nil)

var errNoUsageDocs = fmt.Errorf("usage docs are not configured: %w", domain.ErrNotReady)

// FindNameDocs は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) FindNameDocs(ctx context.Context, req *connect.Request[uiv1.FindNameDocsRequest]) (*connect.Response[uiv1.FindNameDocsResponse], error) {
	find, err := s.nameDocsQuery(req.Msg)
	if err != nil {
		return nil, err
	}
	if s.cfg.UsageDocs == nil {
		return nil, toConnectError(errNoUsageDocs)
	}
	pages, err := find(ctx, s.cfg.UsageDocs)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.FindNameDocsResponse{
		Source: docsSourceToProto(pages.Source),
		Name:   pages.Name,
		Pages:  commonproto.Map(pages.Pages, docMatchToProto),
	}), nil
}

// nameDocsQuery は、要求の名前を確かめ、UsageDocs に問い合わせる関数を返す。
func (s sourceService) nameDocsQuery(msg *uiv1.FindNameDocsRequest) (func(context.Context, UsageDocs) (usecase.UsagePages, error), error) {
	switch subject := msg.GetSubject().(type) {
	case *uiv1.FindNameDocsRequest_Kind:
		k := subject.Kind
		if k.GetVersion() == "" || k.GetKind() == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("kind.version and kind.kind are required"))
		}
		gvk := domain.GroupVersionKind{Group: k.GetGroup(), Version: k.GetVersion(), Kind: k.GetKind()}
		return func(ctx context.Context, u UsageDocs) (usecase.UsagePages, error) { return u.Kind(ctx, gvk) }, nil
	case *uiv1.FindNameDocsRequest_FeatureGate:
		name := subject.FeatureGate.GetName()
		if name == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name is required"))
		}
		return func(ctx context.Context, u UsageDocs) (usecase.UsagePages, error) { return u.FeatureGate(ctx, name) }, nil
	case *uiv1.FindNameDocsRequest_Flag:
		f := subject.Flag
		if err := requireComponent(f.GetComponent()); err != nil {
			return nil, err
		}
		if f.GetName() == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name is required"))
		}
		component, name := domain.ComponentName(f.GetComponent()), f.GetName()
		return func(ctx context.Context, u UsageDocs) (usecase.UsagePages, error) {
			return u.Flag(ctx, component, name)
		}, nil
	}
	return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("one of kind, feature_gate and flag is required"))
}

// GetDocPage は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) GetDocPage(ctx context.Context, req *connect.Request[uiv1.GetDocPageRequest]) (*connect.Response[uiv1.GetDocPageResponse], error) {
	version, err := domain.ParseKubeVersion(req.Msg.GetVersion())
	if err != nil {
		return nil, toConnectError(err)
	}
	if !domain.IsDocsPagePath(req.Msg.GetPath()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("path %q is not a Markdown file", req.Msg.GetPath()))
	}
	if s.cfg.UsageDocs == nil {
		return nil, toConnectError(errNoUsageDocs)
	}
	p, err := s.cfg.UsageDocs.Page(ctx, version, req.Msg.GetPath())
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetDocPageResponse{
		Source: docsSourceToProto(p.Source), Path: p.Path, Title: p.Title, Markdown: p.Markdown, Link: p.Link,
	}), nil
}

func docsSourceToProto(s usecase.UsageSource) *uiv1.DocsSource {
	return &uiv1.DocsSource{Version: s.Version.String(), Branch: s.Branch, Commit: s.Commit}
}

func docMatchToProto(m docsite.Match) *uiv1.DocPageMatch {
	return &uiv1.DocPageMatch{Path: m.Path, Title: m.Title, Snippet: m.Snippet, Count: int32(min(m.Count, 1<<30)), Primary: m.Primary}
}
