package httpapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/traceproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// traceService は TraceService の実装。一覧、取得、ステップの値を、トレースの保存先にそのまま問い合わせる。
type traceService struct {
	store     port.TraceStore
	recording Recording
	// goals は、goal_id を添えて記録を始めたとき、トレースを足すゴールの操作。nil なら goal_id を添えると failed_precondition。
	goals GoalTraces
	// space は、evict_captures を添えて記録を始めたとき、その直前に古いスナップショットを消す。nil なら消さない。
	space CaptureSpace
	// overhead は追跡の重さの測定。Config.Overhead がなければ nil。
	overhead *overheadJob
}

var _ uiv1connect.TraceServiceHandler = traceService{}

// ListTraces は uiv1connect.TraceServiceHandler を満たす。
func (t traceService) ListTraces(ctx context.Context, req *connect.Request[uiv1.ListTracesRequest]) (*connect.Response[uiv1.ListTracesResponse], error) {
	summaries, err := t.store.List(ctx, traceFilterFromProto(req.Msg))
	if err != nil {
		return nil, toConnectError(err)
	}
	out := make([]*uiv1.TraceSummary, 0, len(summaries))
	for _, s := range summaries {
		p, err := traceSummaryToProto(s)
		if err != nil {
			return nil, toConnectError(err)
		}
		out = append(out, p)
	}
	return connect.NewResponse(&uiv1.ListTracesResponse{Traces: out}), nil
}

// GetTrace は uiv1connect.TraceServiceHandler を満たす。
func (t traceService) GetTrace(ctx context.Context, req *connect.Request[uiv1.GetTraceRequest]) (*connect.Response[uiv1.GetTraceResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	tr, err := t.store.Get(ctx, domain.TraceID(req.Msg.GetId()))
	if err != nil {
		return nil, toConnectError(err)
	}
	if !req.Msg.GetIncludeUnrelated() {
		tr = withoutUnrelated(tr)
	}
	p, err := traceToProto(tr)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetTraceResponse{Trace: p}), nil
}

// GetStepValues は uiv1connect.TraceServiceHandler を満たす。
func (t traceService) GetStepValues(ctx context.Context, req *connect.Request[uiv1.GetStepValuesRequest]) (*connect.Response[uiv1.GetStepValuesResponse], error) {
	if req.Msg.GetTraceId() == "" || req.Msg.GetStepId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("trace_id and step_id are required"))
	}
	v, err := t.store.LoadValues(ctx, domain.TraceID(req.Msg.GetTraceId()), domain.StepID(req.Msg.GetStepId()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetStepValuesResponse{Values: traceproto.StepValuesToProto(v)}), nil
}

// 以下は domain のトレースの型から api/ui/v1 のメッセージへの変換。どれも入力だけで決まる関数。
// api/trace/v1 のメッセージへの変換は、トレースの保存形式（tracestore/file）と共有する traceproto に置く。

func traceFilterFromProto(r *uiv1.ListTracesRequest) domain.TraceFilter {
	return domain.TraceFilter{Kind: r.GetKind(), Commit: r.GetCommit(), Since: commonproto.TimeFromProto(r.GetSince())}
}

func traceSummaryToProto(s domain.TraceSummary) (*uiv1.TraceSummary, error) {
	obj, err := traceproto.SubmittedObjectToProto(s.Object)
	if err != nil {
		return nil, err
	}
	return &uiv1.TraceSummary{
		Id:         string(s.ID),
		Object:     obj,
		Commit:     s.Commit,
		StartedAt:  commonproto.TimeToProto(s.StartedAt),
		FinishedAt: commonproto.TimeToProto(s.FinishedAt),
		StepCount:  int32(s.StepCount),
		Finished:   s.Finished,
		Edits:      traceproto.EditsToProto(s.Edits),
		Startup:    traceproto.ComponentsToProto(s.Startup),
	}, nil
}

func traceToProto(t domain.Trace) (*uiv1.Trace, error) {
	header, err := traceproto.HeaderToProto(t.Header)
	if err != nil {
		return nil, err
	}
	var result *tracev1.Result
	var overhead *domain.Overhead
	if t.Result != nil {
		result = traceproto.ResultToProto(*t.Result)
		overhead = t.Result.Overhead
	}
	return &uiv1.Trace{
		Id:          string(t.ID),
		Header:      header,
		Steps:       commonproto.Map(t.Steps, traceproto.StepToProto),
		Snapshots:   commonproto.Map(t.Snapshots, traceproto.SnapshotMarkToProto),
		Result:      result,
		Repetitions: commonproto.Map(t.Repetitions(), repetitionToProto),
		Restarts:    commonproto.Map(t.Restarts, traceproto.RestartMarkToProto),
		Accesses:    commonproto.Map(t.Accesses, traceproto.AccessToProto),
		Losses:      commonproto.Map(t.Losses, traceproto.LossToProto),

		CaptureDeletions: commonproto.Map(t.CaptureDeletions, traceproto.CaptureDeletionToProto),

		OverheadSummary: overheadSummaryToProto(overhead),
	}, nil
}

func repetitionToProto(r domain.Repetition) *uiv1.Repetition {
	return &uiv1.Repetition{Component: string(r.Component), Probe: string(r.Probe), Key: r.Key, Steps: traceproto.StepIDsToProto(r.Steps)}
}
