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

// LineDetails は、ソースコードの閲覧で選んだ行の周辺情報を返す（usecase.LineDetails が満たす）。
// Info と FeatureGates は別に呼び、片方の取得元が失敗しても、もう片方は返せる。
type LineDetails interface {
	Info(ctx context.Context, component domain.ComponentName, path string, line int) (domain.LineInfo, error)
	FeatureGates(ctx context.Context, component domain.ComponentName, path string, line int) ([]domain.FeatureGate, error)
	Function(ctx context.Context, component domain.ComponentName, path string, line int) (string, error)
}

var _ LineDetails = (*usecase.LineDetails)(nil)

var errNoLineDetails = fmt.Errorf("line details are not configured: %w", domain.ErrNotReady)

// GetLineInfo は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) GetLineInfo(ctx context.Context, req *connect.Request[uiv1.GetLineInfoRequest]) (*connect.Response[uiv1.GetLineInfoResponse], error) {
	lines, component, err := s.lineRequest(ctx, req.Msg.GetTraceId(), req.Msg.GetComponent(), req.Msg.GetPath())
	if err != nil {
		return nil, err
	}
	info, err := lines.Info(ctx, component, req.Msg.GetPath(), int(req.Msg.GetLine()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetLineInfoResponse{
		PullRequests: commonproto.Map(info.PullRequests, pullRequestToProto),
		Docs:         commonproto.Map(info.Docs, docLinkToProto),
		KepsSkipped:  info.KEPsSkipped,
	}), nil
}

// GetLineFeatureGates は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) GetLineFeatureGates(ctx context.Context, req *connect.Request[uiv1.GetLineFeatureGatesRequest]) (*connect.Response[uiv1.GetLineFeatureGatesResponse], error) {
	lines, component, err := s.lineRequest(ctx, req.Msg.GetTraceId(), req.Msg.GetComponent(), req.Msg.GetPath())
	if err != nil {
		return nil, err
	}
	gates, err := lines.FeatureGates(ctx, component, req.Msg.GetPath(), int(req.Msg.GetLine()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetLineFeatureGatesResponse{Gates: commonproto.Map(gates, featureGateToProto)}), nil
}

// GetLineFunction は uiv1connect.SourceServiceHandler を満たす。
func (s sourceService) GetLineFunction(ctx context.Context, req *connect.Request[uiv1.GetLineFunctionRequest]) (*connect.Response[uiv1.GetLineFunctionResponse], error) {
	lines, component, err := s.lineRequest(ctx, "", req.Msg.GetComponent(), req.Msg.GetPath())
	if err != nil {
		return nil, err
	}
	fn, err := lines.Function(ctx, component, req.Msg.GetPath(), int(req.Msg.GetLine()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetLineFunctionResponse{Function: fn}), nil
}

// lineRequest は、行の周辺情報の要求の component と path を確かめ、答えるもの（reader）と component を返す。周辺情報がなければ
// failed_precondition を返す。
func (s sourceService) lineRequest(ctx context.Context, traceID, component, path string) (LineDetails, domain.ComponentName, error) {
	if err := requireComponent(component); err != nil {
		return nil, "", err
	}
	if path == "" {
		return nil, "", connect.NewError(connect.CodeInvalidArgument, errors.New("path is required"))
	}
	if s.cfg.Lines == nil {
		return nil, "", toConnectError(errNoLineDetails)
	}
	_, lines, _, err := s.reader(ctx, traceID, component)
	return lines, domain.ComponentName(component), err
}

func pullRequestToProto(p domain.PullRequest) *uiv1.PullRequest {
	return &uiv1.PullRequest{
		Number:   int64(p.Number),
		Title:    p.Title,
		Url:      p.URL,
		Keps:     commonproto.Map(p.KEPs, func(k domain.KEP) *uiv1.KEP { return kepToProto(&k) }),
		MergedAt: commonproto.TimeToProto(p.MergedAt),
	}
}

func docLinkToProto(d domain.DocLink) *uiv1.DocLink {
	return &uiv1.DocLink{Title: d.Title, Url: d.URL}
}

func featureGateToProto(g domain.FeatureGate) *uiv1.FeatureGate {
	return &uiv1.FeatureGate{
		Name:          g.Name,
		Default:       g.Default,
		Stage:         string(g.Stage),
		LockToDefault: g.LockToDefault,
		Kep:           kepToProto(g.KEP),
		Definition:    definitionToProto(g.Definition),
	}
}
