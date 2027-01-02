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

// DetailedFunctions は、詳しく記録する関数の一覧と、その指定と解除（usecase.DetailedFunctions が満たす）。
type DetailedFunctions interface {
	List() []domain.DetailedFunction
	Set(ctx context.Context, f domain.DetailedFunction) error
	Remove(ctx context.Context, component domain.ComponentName, function string) error
	// DefaultLimit は、回数を決めずに足したときの回数。
	DefaultLimit() int
}

var _ DetailedFunctions = (*usecase.DetailedFunctions)(nil)

// detailedFunctionService は DetailedFunctionService の実装。
type detailedFunctionService struct {
	detailed DetailedFunctions
}

var _ uiv1connect.DetailedFunctionServiceHandler = detailedFunctionService{}

var errNoDetailedFunctions = fmt.Errorf("detailed functions are not configured: %w", domain.ErrNotReady)

// ListDetailedFunctions は uiv1connect.DetailedFunctionServiceHandler を満たす。一覧がなければ空を返す。
func (d detailedFunctionService) ListDetailedFunctions(context.Context, *connect.Request[uiv1.ListDetailedFunctionsRequest]) (*connect.Response[uiv1.ListDetailedFunctionsResponse], error) {
	var fns []domain.DetailedFunction
	limit := domain.DefaultCaptureLimit
	if d.detailed != nil {
		fns, limit = d.detailed.List(), d.detailed.DefaultLimit()
	}
	return connect.NewResponse(&uiv1.ListDetailedFunctionsResponse{
		Functions:    commonproto.Map(fns, detailedFunctionToProto),
		DefaultLimit: int32(limit),
		MaxLimit:     domain.MaxCaptureLimit,
	}), nil
}

// SetDetailedFunction は uiv1connect.DetailedFunctionServiceHandler を満たす。
func (d detailedFunctionService) SetDetailedFunction(ctx context.Context, req *connect.Request[uiv1.SetDetailedFunctionRequest]) (*connect.Response[uiv1.SetDetailedFunctionResponse], error) {
	if req.Msg.GetFunction() == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("function is required"))
	}
	if d.detailed == nil {
		return nil, toConnectError(errNoDetailedFunctions)
	}
	f := detailedFunctionFromProto(req.Msg.GetFunction())
	if err := d.detailed.Set(ctx, f); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.SetDetailedFunctionResponse{Function: detailedFunctionToProto(f)}), nil
}

// RemoveDetailedFunction は uiv1connect.DetailedFunctionServiceHandler を満たす。
func (d detailedFunctionService) RemoveDetailedFunction(ctx context.Context, req *connect.Request[uiv1.RemoveDetailedFunctionRequest]) (*connect.Response[uiv1.RemoveDetailedFunctionResponse], error) {
	if d.detailed == nil {
		return nil, toConnectError(errNoDetailedFunctions)
	}
	if err := d.detailed.Remove(ctx, domain.ComponentName(req.Msg.GetComponent()), req.Msg.GetFunction()); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.RemoveDetailedFunctionResponse{}), nil
}

func detailedFunctionToProto(f domain.DetailedFunction) *uiv1.DetailedFunction {
	return &uiv1.DetailedFunction{Component: string(f.Component), Function: f.Function, Limit: int32(f.Limit)}
}

func detailedFunctionFromProto(f *uiv1.DetailedFunction) domain.DetailedFunction {
	return domain.DetailedFunction{Component: domain.ComponentName(f.GetComponent()), Function: f.GetFunction(), Limit: int(f.GetLimit())}
}
