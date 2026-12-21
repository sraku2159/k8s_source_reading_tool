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
	if s.names == nil {
		return nil, toConnectError(errNoNameDefinitions)
	}
	d, err := s.names.Kind(ctx, domain.GroupVersionKind{Group: k.GetGroup(), Version: k.GetVersion(), Kind: k.GetKind()})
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
	if s.names == nil {
		return nil, toConnectError(errNoNameDefinitions)
	}
	d, err := s.names.Flag(ctx, domain.ComponentName(req.Msg.GetComponent()), req.Msg.GetName())
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.FindFlagDefinitionResponse{
		Component: string(d.Component), Links: commonproto.Map(d.Links, sourceLinkToProto),
	}), nil
}
