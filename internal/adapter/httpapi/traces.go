package httpapi

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// traceService は TraceService の実装。一覧、取得、ステップの値を、トレースの保存先にそのまま問い合わせる。
type traceService struct {
	store     port.TraceStore
	recording Recording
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
	return connect.NewResponse(&uiv1.GetStepValuesResponse{Values: stepValuesToProto(v)}), nil
}

// 以下は domain のトレースの型から api/trace/v1 と api/ui/v1 のメッセージへの変換。どれも入力だけで決まる関数。
// tracestore/file にも同じメッセージへの変換（版 4 の保存形式）があるが、そちらは保存形式の往復のための
// 双方向の変換で、アダプターどうしで import しないよう、ここでは表示に要る向きだけを持つ。

func traceFilterFromProto(r *uiv1.ListTracesRequest) domain.TraceFilter {
	return domain.TraceFilter{Kind: r.GetKind(), Commit: r.GetCommit(), Since: commonproto.TimeFromProto(r.GetSince())}
}

var traceOperations = map[domain.Operation]tracev1.Operation{
	"":                     tracev1.Operation_OPERATION_UNSPECIFIED,
	domain.OperationCreate: tracev1.Operation_OPERATION_CREATE,
	domain.OperationUpdate: tracev1.Operation_OPERATION_UPDATE,
	domain.OperationDelete: tracev1.Operation_OPERATION_DELETE,
}

func submittedObjectToProto(o domain.SubmittedObject) (*tracev1.SubmittedObject, error) {
	op, ok := traceOperations[o.Operation]
	if !ok {
		return nil, fmt.Errorf("trace: unknown operation %q", o.Operation)
	}
	return &tracev1.SubmittedObject{
		Gvk:       &tracev1.GroupVersionKind{Group: o.GVK.Group, Version: o.GVK.Version, Kind: o.GVK.Kind},
		Namespace: o.Namespace,
		Name:      o.Name,
		Operation: op,
	}, nil
}

func traceSummaryToProto(s domain.TraceSummary) (*uiv1.TraceSummary, error) {
	obj, err := submittedObjectToProto(s.Object)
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
	}, nil
}

func traceToProto(t domain.Trace) (*uiv1.Trace, error) {
	header, err := traceHeaderToProto(t.Header)
	if err != nil {
		return nil, err
	}
	var result *tracev1.Result
	var overhead *domain.Overhead
	if t.Result != nil {
		result = traceResultToProto(*t.Result)
		overhead = t.Result.Overhead
	}
	return &uiv1.Trace{
		Id:          string(t.ID),
		Header:      header,
		Steps:       commonproto.Map(t.Steps, traceStepToProto),
		Snapshots:   commonproto.Map(t.Snapshots, snapshotMarkToProto),
		Result:      result,
		Repetitions: commonproto.Map(t.Repetitions(), repetitionToProto),
		Restarts:    commonproto.Map(t.Restarts, restartMarkToProto),

		OverheadSummary: overheadSummaryToProto(overhead),
	}, nil
}

func traceHeaderToProto(h domain.TraceHeader) (*tracev1.Header, error) {
	obj, err := submittedObjectToProto(h.Object)
	if err != nil {
		return nil, err
	}
	var settings map[string]*commonv1.Settings
	if len(h.Settings) > 0 {
		settings = make(map[string]*commonv1.Settings, len(h.Settings))
		for name, s := range h.Settings {
			settings[string(name)] = commonproto.SettingsToProto(s)
		}
	}
	return &tracev1.Header{
		Object:    obj,
		Source:    commonproto.ResolvedSourceToProto(h.Source),
		Settings:  settings,
		StartedAt: commonproto.TimeToProto(h.StartedAt),
	}, nil
}

func correlationKeyToProto(k domain.CorrelationKey) *tracev1.CorrelationKey {
	return &tracev1.CorrelationKey{Kind: string(k.Kind), Value: k.Value}
}

func stepIDsToProto(ids []domain.StepID) []string {
	return commonproto.Map(ids, func(id domain.StepID) string { return string(id) })
}

func traceStepToProto(s domain.Step) *tracev1.Step {
	return &tracev1.Step{
		Id:        string(s.ID),
		Probe:     string(s.Probe),
		Component: string(s.Component),
		Kind:      s.Kind,
		Function:  s.Function,
		Goroutine: int64(s.Goroutine),
		Time:      commonproto.TimeToProto(s.Time),
		Stack:     commonproto.FramesToProto(s.Stack),
		Keys:      commonproto.Map(s.Keys, correlationKeyToProto),
		Lost:      int64(s.Lost),
	}
}

func restartMarkToProto(m domain.RestartMark) *tracev1.RestartMark {
	return &tracev1.RestartMark{Component: string(m.Component), At: commonproto.TimeToProto(m.At), Reason: string(m.Reason)}
}

func snapshotMarkToProto(m domain.SnapshotMark) *tracev1.SnapshotMark {
	return &tracev1.SnapshotMark{Id: string(m.ID), TakenAt: commonproto.TimeToProto(m.TakenAt)}
}

func captureMarkToProto(m domain.CaptureMark) *tracev1.CaptureMark {
	return &tracev1.CaptureMark{
		Capture: string(m.Capture), Component: string(m.Component), Function: m.Function, Goroutine: int64(m.Goroutine),
		At: commonproto.TimeToProto(m.At), Paused: durationpb.New(m.Paused), Step: string(m.Step),
	}
}

func captureSkipMarkToProto(m domain.CaptureSkipMark) *tracev1.CaptureSkipMark {
	return &tracev1.CaptureSkipMark{
		Component: string(m.Component), Function: m.Function, Goroutine: int64(m.Goroutine),
		At: commonproto.TimeToProto(m.At), Reason: string(m.Reason), Step: string(m.Step),
	}
}

func traceResultToProto(r domain.TraceResult) *tracev1.Result {
	var overhead *tracev1.Overhead
	if r.Overhead != nil {
		overhead = &tracev1.Overhead{
			WithTracing:    durationpb.New(r.Overhead.WithTracing),
			WithoutTracing: durationpb.New(r.Overhead.WithoutTracing),
			Runs: commonproto.Map(r.Overhead.Runs, func(run domain.OverheadRun) *tracev1.OverheadRun {
				return &tracev1.OverheadRun{WithTracing: durationpb.New(run.WithTracing), WithoutTracing: durationpb.New(run.WithoutTracing)}
			}),
		}
	}
	return &tracev1.Result{
		Links: commonproto.Map(r.Links, func(l domain.Link) *tracev1.Link {
			return &tracev1.Link{From: string(l.From), To: string(l.To), Rule: l.Rule, Basis: commonproto.Map(l.Basis, correlationKeyToProto)}
		}),
		Merges: commonproto.Map(r.Merges, func(m domain.MergeGroup) *tracev1.MergeGroup {
			var key *tracev1.CorrelationKey
			if m.Key != (domain.CorrelationKey{}) {
				key = correlationKeyToProto(m.Key)
			}
			return &tracev1.MergeGroup{Steps: stepIDsToProto(m.Steps), Key: key}
		}),
		Uncorrelated: stepIDsToProto(r.Uncorrelated),
		Unrelated:    stepIDsToProto(r.Unrelated),
		Captures:     commonproto.Map(r.Captures, captureMarkToProto),
		CaptureSkips: commonproto.Map(r.CaptureSkips, captureSkipMarkToProto),
		Overhead:     overhead,
		FinishedAt:   commonproto.TimeToProto(r.FinishedAt),
	}
}

func repetitionToProto(r domain.Repetition) *uiv1.Repetition {
	return &uiv1.Repetition{Component: string(r.Component), Probe: string(r.Probe), Key: r.Key, Steps: stepIDsToProto(r.Steps)}
}

func stepValuesToProto(v domain.StepValues) *tracev1.StepValues {
	return &tracev1.StepValues{Frames: commonproto.FrameValuesToProto(v.Frames)}
}
