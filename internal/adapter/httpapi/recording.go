package httpapi

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// Recording は記録の開始と停止。usecase.Tracing を、トレースの見出し（参照先と設定値）を埋める形で包んだもの。
type Recording interface {
	// Start は記録を始める。object は送信したオブジェクトで、名前が空なら関係する処理に絞らない。記録の途中なら
	// domain.ErrAlreadyExists、追跡するプロセスがなければ domain.ErrNotReady を返す。
	Start(ctx context.Context, object domain.SubmittedObject) (domain.TraceID, error)
	// Stop は記録を終えて、完了したトレースの ID を返す。記録していなければ domain.ErrNotFound を返す。
	Stop(ctx context.Context) (domain.TraceID, error)
	// Current は記録の途中のトレースの ID を返す。
	Current() (domain.TraceID, bool)
}

var errNoRecording = fmt.Errorf("recording is not configured: %w", domain.ErrNotReady)

// StartRecording は uiv1connect.TraceServiceHandler を満たす。
func (t traceService) StartRecording(ctx context.Context, _ *connect.Request[uiv1.StartRecordingRequest]) (*connect.Response[uiv1.StartRecordingResponse], error) {
	if t.recording == nil {
		return nil, toConnectError(errNoRecording)
	}
	id, err := t.recording.Start(ctx, domain.SubmittedObject{})
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.StartRecordingResponse{TraceId: string(id)}), nil
}

// StopRecording は uiv1connect.TraceServiceHandler を満たす。
func (t traceService) StopRecording(ctx context.Context, _ *connect.Request[uiv1.StopRecordingRequest]) (*connect.Response[uiv1.StopRecordingResponse], error) {
	if t.recording == nil {
		return nil, toConnectError(errNoRecording)
	}
	id, err := t.recording.Stop(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.StopRecordingResponse{TraceId: string(id)}), nil
}

// GetRecording は uiv1connect.TraceServiceHandler を満たす。記録の操作がなければ、記録していないと答える。
func (t traceService) GetRecording(context.Context, *connect.Request[uiv1.GetRecordingRequest]) (*connect.Response[uiv1.GetRecordingResponse], error) {
	if t.recording == nil {
		return connect.NewResponse(&uiv1.GetRecordingResponse{}), nil
	}
	id, ok := t.recording.Current()
	return connect.NewResponse(&uiv1.GetRecordingResponse{Recording: ok, TraceId: string(id)}), nil
}

// startRecordingFor は、UI から送信する前に、記録の途中でなければ、送信するオブジェクトを起点に記録を始める。
// 記録の途中なら、その記録に任せる（kubectl のために先に始めた記録や、続けて送信したとき）。
func startRecordingFor(ctx context.Context, r Recording, obj domain.Object, op domain.Operation) error {
	if r == nil {
		return nil
	}
	if _, ok := r.Current(); ok {
		return nil
	}
	_, err := r.Start(ctx, domain.SubmittedObject{GVK: obj.GVK, Namespace: obj.Namespace, Name: obj.Name, Operation: op})
	if errors.Is(err, domain.ErrAlreadyExists) {
		// Current を見てから Start するまでに、ほかの送信が記録を始めた。
		return nil
	}
	if err != nil {
		return fmt.Errorf("start recording: %w", err)
	}
	return nil
}

// recordingStartError は、送信の前に記録を始められなかった誤り err を、failed_precondition の Connect の誤りにし、
// 理由（uiv1.RecordingStartFailure）を誤りの詳細に付ける（docs/decisions/0017-submit-when-recording-fails.md）。
// 呼び出しの取り消しと期限切れは、記録の失敗ではないので、ほかの誤りと同じに返す。
func recordingStartError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return toConnectError(err)
	}
	ce := connect.NewError(connect.CodeFailedPrecondition, err)
	if d, derr := connect.NewErrorDetail(recordingStartFailure(err)); derr == nil {
		ce.AddDetail(d)
	}
	return ce
}

// recordingStartFailure は、記録を始められなかった誤り err から、どのコンポーネントで、どの種類の理由で
// 失敗したかを取り出す。コンポーネントは domain.ComponentError から、理由は domain の誤りから見分ける。
func recordingStartFailure(err error) *uiv1.RecordingStartFailure {
	f := &uiv1.RecordingStartFailure{Reason: recordingFailureReason(err), Message: err.Error()}
	var ce domain.ComponentError
	if errors.As(err, &ce) {
		f.Component = string(ce.Component)
	}
	return f
}

// recordingFailureReason は、記録を始められなかった誤り err の理由の種類を返す。
func recordingFailureReason(err error) uiv1.RecordingFailureReason {
	switch {
	case errors.Is(err, domain.ErrTracefsMissing):
		return uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_TRACEFS_MISSING
	case errors.Is(err, domain.ErrTracingPermission):
		return uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_PERMISSION_DENIED
	case errors.Is(err, domain.ErrAgentUnreachable):
		return uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_AGENT_UNREACHABLE
	}
	return uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_OTHER
}

// withoutUnrelated は、送信したデータに関係しない処理（Result.Unrelated）のステップを除いたトレースを返す
// （docs/decisions/0016-trace-filtering.md の扱い1）。除いたステップを指す関連付けとまとまりも除き、スナップショットのマークと
// スナップショットを取らなかったマークは残して、除いたステップとの結びつき（Step）だけを空にする。
// 入力は変えない。記録の途中のトレース（Result がない）はそのまま返す。
func withoutUnrelated(t domain.Trace) domain.Trace {
	if t.Result == nil || len(t.Result.Unrelated) == 0 {
		return t
	}
	drop := make(map[domain.StepID]bool, len(t.Result.Unrelated))
	for _, id := range t.Result.Unrelated {
		drop[id] = true
	}
	dropped := func(id domain.StepID) bool { return drop[id] }
	out := t
	out.Steps = slices.DeleteFunc(slices.Clone(t.Steps), func(s domain.Step) bool { return drop[s.ID] })
	r := *t.Result
	r.Unrelated = nil
	r.Links = slices.DeleteFunc(slices.Clone(r.Links), func(l domain.Link) bool { return drop[l.From] || drop[l.To] })
	r.Merges = slices.DeleteFunc(slices.Clone(r.Merges), func(m domain.MergeGroup) bool { return slices.ContainsFunc(m.Steps, dropped) })
	r.Uncorrelated = slices.DeleteFunc(slices.Clone(r.Uncorrelated), dropped)
	// スナップショットのマークは残し（スナップショットはあるので）、除いたステップを指していれば、結んだステップだけを空にする。
	r.Captures = commonproto.Map(r.Captures, func(m domain.CaptureMark) domain.CaptureMark {
		if drop[m.Step] {
			m.Step = ""
		}
		return m
	})
	r.CaptureSkips = commonproto.Map(r.CaptureSkips, func(m domain.CaptureSkipMark) domain.CaptureSkipMark {
		if drop[m.Step] {
			m.Step = ""
		}
		return m
	})
	out.Result = &r
	return out
}
