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
)

// NameDefinitions は、説明パネルの定義のタブのために、名前から定義の位置を返す（usecase.NameDefinitions が満たす）。
type NameDefinitions interface {
	Kind(ctx context.Context, gvk domain.GroupVersionKind) (usecase.Definitions, error)
	Flag(ctx context.Context, component domain.ComponentName, name string) (usecase.Definitions, error)
}

var _ NameDefinitions = (*usecase.NameDefinitions)(nil)

var errNoNameDefinitions = fmt.Errorf("name definitions are not configured: %w", domain.ErrNotReady)

// FindKindDefinition は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) FindKindDefinition(ctx context.Context, req *connect.Request[uiv1.FindKindDefinitionRequest]) (*connect.Response[uiv1.FindKindDefinitionResponse], error) {
	k := req.Msg.GetKind()
	if k.GetVersion() == "" || k.GetKind() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("kind.version and kind.kind are required"))
	}
	if s.cfg.Definitions == nil {
		return nil, toConnectError(errNoNameDefinitions)
	}
	d, err := s.cfg.Definitions.Kind(ctx, domain.GroupVersionKind{Group: k.GetGroup(), Version: k.GetVersion(), Kind: k.GetKind()})
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.FindKindDefinitionResponse{
		Component: string(d.Component), Links: commonproto.Map(d.Links, sourceLinkToProto),
	}), nil
}

// FindFlagDefinition は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) FindFlagDefinition(ctx context.Context, req *connect.Request[uiv1.FindFlagDefinitionRequest]) (*connect.Response[uiv1.FindFlagDefinitionResponse], error) {
	if err := requireComponent(req.Msg.GetComponent()); err != nil {
		return nil, err
	}
	if req.Msg.GetName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name is required"))
	}
	if s.cfg.Definitions == nil {
		return nil, toConnectError(errNoNameDefinitions)
	}
	d, err := s.cfg.Definitions.Flag(ctx, domain.ComponentName(req.Msg.GetComponent()), req.Msg.GetName())
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.FindFlagDefinitionResponse{
		Component: string(d.Component), Links: commonproto.Map(d.Links, sourceLinkToProto),
	}), nil
}

// NameReferences は、説明パネルの「関連」のために、名前を使っている箇所を返す（usecase.NameReferences が満たす）。
type NameReferences interface {
	Kind(ctx context.Context, gvk domain.GroupVersionKind) (usecase.References, error)
	FeatureGate(ctx context.Context, component domain.ComponentName, name string) (usecase.References, error)
	Flag(ctx context.Context, component domain.ComponentName, name string) (usecase.References, error)
}

var _ NameReferences = (*usecase.NameReferences)(nil)

var errNoNameReferences = fmt.Errorf("name references are not configured: %w", domain.ErrNotReady)

// FindNameReferences は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) FindNameReferences(ctx context.Context, req *connect.Request[uiv1.FindNameReferencesRequest]) (*connect.Response[uiv1.FindNameReferencesResponse], error) {
	refs, err := s.findNameReferences(ctx, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.FindNameReferencesResponse{
		Component:  string(refs.Component),
		Searched:   refs.Searched,
		References: commonproto.Map(refs.Items, nameReferenceToProto),
	}), nil
}

func (s sourceService) findNameReferences(ctx context.Context, msg *uiv1.FindNameReferencesRequest) (usecase.References, error) {
	setting := func(n *uiv1.NamedSetting) (domain.ComponentName, string, error) {
		if err := requireComponent(n.GetComponent()); err != nil {
			return "", "", err
		}
		if n.GetName() == "" {
			return "", "", connect.NewError(connect.CodeInvalidArgument, errors.New("name is required"))
		}
		return domain.ComponentName(n.GetComponent()), n.GetName(), nil
	}
	var (
		refs usecase.References
		err  error
	)
	switch subject := msg.GetSubject().(type) {
	case *uiv1.FindNameReferencesRequest_Kind:
		k := subject.Kind
		if k.GetVersion() == "" || k.GetKind() == "" {
			return usecase.References{}, connect.NewError(connect.CodeInvalidArgument, errors.New("kind.version and kind.kind are required"))
		}
		if s.cfg.References == nil {
			return usecase.References{}, toConnectError(errNoNameReferences)
		}
		refs, err = s.cfg.References.Kind(ctx, domain.GroupVersionKind{Group: k.GetGroup(), Version: k.GetVersion(), Kind: k.GetKind()})
	case *uiv1.FindNameReferencesRequest_FeatureGate:
		component, name, perr := setting(subject.FeatureGate)
		if perr != nil {
			return usecase.References{}, perr
		}
		if s.cfg.References == nil {
			return usecase.References{}, toConnectError(errNoNameReferences)
		}
		refs, err = s.cfg.References.FeatureGate(ctx, component, name)
	case *uiv1.FindNameReferencesRequest_Flag:
		component, name, perr := setting(subject.Flag)
		if perr != nil {
			return usecase.References{}, perr
		}
		if s.cfg.References == nil {
			return usecase.References{}, toConnectError(errNoNameReferences)
		}
		refs, err = s.cfg.References.Flag(ctx, component, name)
	default:
		return usecase.References{}, connect.NewError(connect.CodeInvalidArgument, errors.New("one of kind, feature_gate and flag is required"))
	}
	if err != nil {
		return usecase.References{}, toConnectError(err)
	}
	return refs, nil
}

func nameReferenceToProto(r usecase.NameReference) *uiv1.NameReference {
	return &uiv1.NameReference{Link: sourceLinkToProto(r.Link), Function: r.Function}
}
