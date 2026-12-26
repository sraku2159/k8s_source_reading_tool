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

// Breakpoints は、ブレークポイントを置き、外し、止まったコンポーネントのスタックと値を見て、続きを実行する
// （usecase.Breakpoints と、置く・外すを今のゴールに残す usecase.GoalBreakpoints が満たす）。
type Breakpoints interface {
	Set(ctx context.Context, component domain.ComponentName, loc domain.Location) (usecase.BreakpointInfo, error)
	Clear(ctx context.Context, id domain.BreakpointID) error
	List() []usecase.BreakpointInfo
	Stops() []usecase.BreakpointStop
	Stack(ctx context.Context, component domain.ComponentName, depth int) ([]domain.Frame, []domain.FrameValues, error)
	LoadValue(ctx context.Context, component domain.ComponentName, ref domain.ValueRef) (domain.Value, error)
	Continue(ctx context.Context, component domain.ComponentName) error
}

var (
	_ Breakpoints = (*usecase.Breakpoints)(nil)
	_ Breakpoints = (*usecase.GoalBreakpoints)(nil)
)

// breakpointService は BreakpointService の実装。
type breakpointService struct {
	breakpoints Breakpoints
}

var _ uiv1connect.BreakpointServiceHandler = breakpointService{}

var errNoBreakpoints = fmt.Errorf("breakpoints are not configured: %w", domain.ErrNotReady)

// ready は、ブレークポイントの操作がなければ failed_precondition を返す。
func (b breakpointService) ready() error {
	if b.breakpoints == nil {
		return toConnectError(errNoBreakpoints)
	}
	return nil
}

func requireComponent(component string) error {
	if component == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("component is required"))
	}
	return nil
}

// SetBreakpoint は uiv1connect.BreakpointServiceHandler を満たす。
func (b breakpointService) SetBreakpoint(ctx context.Context, req *connect.Request[uiv1.SetBreakpointRequest]) (*connect.Response[uiv1.SetBreakpointResponse], error) {
	if err := requireComponent(req.Msg.GetComponent()); err != nil {
		return nil, err
	}
	if err := b.ready(); err != nil {
		return nil, err
	}
	info, err := b.breakpoints.Set(ctx, domain.ComponentName(req.Msg.GetComponent()), locationFromProto(req.Msg.GetLocation()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.SetBreakpointResponse{Breakpoint: breakpointToProto(info)}), nil
}

// ClearBreakpoint は uiv1connect.BreakpointServiceHandler を満たす。
func (b breakpointService) ClearBreakpoint(ctx context.Context, req *connect.Request[uiv1.ClearBreakpointRequest]) (*connect.Response[uiv1.ClearBreakpointResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if err := b.ready(); err != nil {
		return nil, err
	}
	if err := b.breakpoints.Clear(ctx, domain.BreakpointID(req.Msg.GetId())); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ClearBreakpointResponse{}), nil
}

// ListBreakpoints は uiv1connect.BreakpointServiceHandler を満たす。ブレークポイントの操作がなければ空を返す。
func (b breakpointService) ListBreakpoints(context.Context, *connect.Request[uiv1.ListBreakpointsRequest]) (*connect.Response[uiv1.ListBreakpointsResponse], error) {
	if b.breakpoints == nil {
		return connect.NewResponse(&uiv1.ListBreakpointsResponse{}), nil
	}
	return connect.NewResponse(&uiv1.ListBreakpointsResponse{
		Breakpoints: commonproto.Map(b.breakpoints.List(), breakpointToProto),
		Stops:       commonproto.Map(b.breakpoints.Stops(), breakpointStopToProto),
	}), nil
}

// GetBreakpointStack は uiv1connect.BreakpointServiceHandler を満たす。すべてのフレームを返す。
// コンポーネントが止まっていなければ（Breakpoints.Stack の domain.ErrNotReady）、エラーにせず running を true にして返す。
// 画面は止まったことのイベントを受けて読み始めるが、読む前に続きを実行し始めることがあり、それは失敗ではないため
// （Issue #749）。エラーにすると Connect は failed_precondition を HTTP 400 で返し、ブラウザがコンソールにエラーを出す。
func (b breakpointService) GetBreakpointStack(ctx context.Context, req *connect.Request[uiv1.GetBreakpointStackRequest]) (*connect.Response[uiv1.GetBreakpointStackResponse], error) {
	if err := requireComponent(req.Msg.GetComponent()); err != nil {
		return nil, err
	}
	if err := b.ready(); err != nil {
		return nil, err
	}
	frames, values, err := b.breakpoints.Stack(ctx, domain.ComponentName(req.Msg.GetComponent()), 0)
	if errors.Is(err, domain.ErrNotReady) {
		return connect.NewResponse(&uiv1.GetBreakpointStackResponse{Running: true}), nil
	}
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetBreakpointStackResponse{
		Frames: commonproto.FramesToProto(frames),
		Values: commonproto.FrameValuesToProto(values),
	}), nil
}

// LoadBreakpointValue は uiv1connect.BreakpointServiceHandler を満たす。
func (b breakpointService) LoadBreakpointValue(ctx context.Context, req *connect.Request[uiv1.LoadBreakpointValueRequest]) (*connect.Response[uiv1.LoadBreakpointValueResponse], error) {
	if err := requireComponent(req.Msg.GetComponent()); err != nil {
		return nil, err
	}
	if req.Msg.GetRef() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("ref is required"))
	}
	if err := b.ready(); err != nil {
		return nil, err
	}
	v, err := b.breakpoints.LoadValue(ctx, domain.ComponentName(req.Msg.GetComponent()), domain.ValueRef(req.Msg.GetRef()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.LoadBreakpointValueResponse{Value: commonproto.ValueToProto(v)}), nil
}

// ContinueBreakpoint は uiv1connect.BreakpointServiceHandler を満たす。
func (b breakpointService) ContinueBreakpoint(ctx context.Context, req *connect.Request[uiv1.ContinueBreakpointRequest]) (*connect.Response[uiv1.ContinueBreakpointResponse], error) {
	if err := requireComponent(req.Msg.GetComponent()); err != nil {
		return nil, err
	}
	if err := b.ready(); err != nil {
		return nil, err
	}
	if err := b.breakpoints.Continue(ctx, domain.ComponentName(req.Msg.GetComponent())); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ContinueBreakpointResponse{}), nil
}

func locationFromProto(l *uiv1.BreakpointLocation) domain.Location {
	return domain.Location{File: l.GetFile(), Line: int(l.GetLine()), Function: l.GetFunction()}
}

func locationToProto(l domain.Location) *uiv1.BreakpointLocation {
	return &uiv1.BreakpointLocation{File: l.File, Line: int64(l.Line), Function: l.Function}
}

func breakpointToProto(b usecase.BreakpointInfo) *uiv1.Breakpoint {
	overlaps := make([]string, len(b.Overlaps))
	for i, id := range b.Overlaps {
		overlaps[i] = string(id)
	}
	return &uiv1.Breakpoint{
		Id:        string(b.ID),
		Component: string(b.Component),
		Location:  locationToProto(b.Location),
		Overlaps:  overlaps,
		State:     string(b.State),
		Error:     b.Error,
		Reason:    string(b.Reason),
	}
}

func breakpointStopToProto(s usecase.BreakpointStop) *uiv1.BreakpointStopped {
	return &uiv1.BreakpointStopped{
		BreakpointId: string(s.Breakpoint),
		Component:    string(s.Component),
		Goroutine:    int64(s.Goroutine),
		Time:         commonproto.TimeToProto(s.Time),
	}
}
