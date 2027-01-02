package httpapi

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/traceproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// RecordingConfig は、トレースとその記録（TraceService）、記録するものの指定（ProbeService、DetailedFunctionService）に使うもの。
type RecordingConfig struct {
	// Traces は、保存したトレースの読み出し元（トレースの一覧、取得、ステップの値）。
	Traces port.TraceStore
	// Control は、記録の開始と停止。nil なら記録の操作は failed_precondition を返し、送信しても記録を始めない。
	Control Recording
	// Overhead は追跡の重さの測定（usecase.OverheadMeter）。nil なら測る要求は failed_precondition を返す。
	// 測定は Config.Context の寿命で裏で続ける。
	Overhead OverheadMeter
	// Probes は、観測する箇所の一覧と、足す・外す・戻す。nil なら failed_precondition を返す。
	Probes Probes
	// DetailedFunctions は、詳しく記録する関数の一覧と指定。nil なら一覧は空、指定と解除は failed_precondition を返す。
	DetailedFunctions DetailedFunctions
	// Retention は、トレースがいつ自動で消えるか。nil なら GetTraceRetention は何も知らせない。
	Retention TraceRetention
	// Deletion は、選んだトレースを消す前の確認と、消す操作。nil なら PreviewTraceDeletion と DeleteTrace は failed_precondition を返す。
	Deletion TraceDeletion
}

// TraceRetention は、トレース id がいつ自動で消えるかを返す。*usecase.TraceRetention が満たす。
type TraceRetention interface {
	Keeping(ctx context.Context, id domain.TraceID) (usecase.TraceKeeping, error)
}

func (c RecordingConfig) check() error {
	if c.Traces == nil {
		return errors.New("httpapi: Recording.Traces is required")
	}
	return nil
}

// traceService は TraceService の実装。一覧、取得、ステップの値を、トレースの保存先にそのまま問い合わせる。
type traceService struct {
	store     port.TraceStore
	recording Recording
	// goals は、goal_id を添えて記録を始めたとき、トレースを足すゴールの操作。nil なら goal_id を添えると failed_precondition。
	goals GoalTraces
	// space は、evict_captures を添えて記録を始めたとき、その直前に古いスナップショットを消す。nil なら消さない。
	space CaptureSpace
	// namespaces は、重さを測るために送るオブジェクトの namespace を、送信した先にそろえる。nil ならマニフェストのまま。
	namespaces NamespaceResolver
	// overhead は追跡の重さの測定。RecordingConfig.Overhead がなければ nil。
	overhead *overheadJob
	// retention は RecordingConfig.Retention。
	retention TraceRetention
	// deletion は RecordingConfig.Deletion。
	deletion TraceDeletion
	// closeCaptures は、消したスナップショットを開いていれば閉じる。
	closeCaptures func([]domain.CaptureID)
}

var _ uiv1connect.TraceServiceHandler = traceService{}

// ListTraces は uiv1connect.TraceServiceHandler を満たす。
func (t traceService) ListTraces(ctx context.Context, req *connect.Request[uiv1.ListTracesRequest]) (*connect.Response[uiv1.ListTracesResponse], error) {
	summaries, unreadable, err := domain.SplitUnreadable(t.store.List(ctx, traceFilterFromProto(req.Msg)))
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
	return connect.NewResponse(&uiv1.ListTracesResponse{Traces: out, Unreadable: commonproto.Map(unreadable, unreadableToProto)}), nil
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
	p, err := traceToProto(tr.InFlowOrder())
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetTraceResponse{Trace: p}), nil
}

// GetTraceRetention は uiv1connect.TraceServiceHandler を満たす。
func (t traceService) GetTraceRetention(ctx context.Context, req *connect.Request[uiv1.GetTraceRetentionRequest]) (*connect.Response[uiv1.GetTraceRetentionResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if t.retention == nil {
		return connect.NewResponse(&uiv1.GetTraceRetentionResponse{}), nil
	}
	k, err := t.retention.Keeping(ctx, domain.TraceID(req.Msg.GetId()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetTraceRetentionResponse{Retention: &uiv1.TraceRetention{
		State: keepStates[k.State], ExpiresAt: commonproto.TimeToProto(k.ExpiresAt), After: durationpb.New(k.After),
	}}), nil
}

var keepStates = map[usecase.TraceKeepState]uiv1.TraceRetentionState{
	usecase.TraceInUse:     uiv1.TraceRetentionState_TRACE_RETENTION_STATE_IN_USE,
	usecase.TraceScheduled: uiv1.TraceRetentionState_TRACE_RETENTION_STATE_SCHEDULED,
	usecase.TraceRunning:   uiv1.TraceRetentionState_TRACE_RETENTION_STATE_RUNNING,
	usecase.TraceLinked:    uiv1.TraceRetentionState_TRACE_RETENTION_STATE_LINKED,
	usecase.TraceHeld:      uiv1.TraceRetentionState_TRACE_RETENTION_STATE_HELD,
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
		Id:           string(s.ID),
		Object:       obj,
		Commit:       s.Commit,
		StartedAt:    commonproto.TimeToProto(s.StartedAt),
		FinishedAt:   commonproto.TimeToProto(s.FinishedAt),
		StepCount:    int32(s.StepCount),
		Finished:     s.Finished,
		Interrupted:  s.Interrupted,
		SubmitFailed: s.SubmitFailed,
		StartFailed:  s.StartFailed,
		Edits:        traceproto.EditsToProto(s.Edits),
		Startup:      traceproto.ComponentsToProto(s.Startup),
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
