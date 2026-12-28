package httpapi

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/traceproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// Recording は記録の開始と停止。usecase.Tracing を、トレースの見出し（参照先と設定値）を埋める形で包んだもの。
type Recording interface {
	// Start は記録を始める。object は送信したオブジェクトで、名前が空なら、記録の中で最初に作られたオブジェクトを基準に、
	// 関係する処理を分ける。記録の途中なら domain.ErrAlreadyExists、追跡するプロセスがなければ domain.ErrNotReady を返す。
	Start(ctx context.Context, object domain.SubmittedObject) (domain.TraceID, error)
	// Stop は記録を終えて、完了したトレースの ID を返す。記録していなければ domain.ErrNotFound を返す。
	Stop(ctx context.Context) (domain.TraceID, error)
	// StopTrace は、トレース id の記録の途中なら終える。id を記録していなければ、ほかの記録を止めずに domain.ErrNotFound を
	// 返す。ctx が先に終わったら、記録が終わるのを待たずに戻る（記録はそのあとで終わる）。
	StopTrace(ctx context.Context, id domain.TraceID) error
	// SubmissionFailed は、トレース id の記録を始めた送信が失敗したことを、記録を終えるときにトレースに残す。id を記録して
	// いなければ何もしない。
	SubmissionFailed(id domain.TraceID, f domain.SubmitFailure)
	// RecordStart は、コンポーネントを起動する操作 run を、最初のコンポーネントを動かす前から、run が終わるまで記録する。
	// component は run が起動するただ1つのコンポーネントで、空なら、クラスタのすべてのコンポーネントを起動する。run の
	// エラーをそのまま返す。記録の途中なら、run を呼ばずに domain.ErrAlreadyExists を返す。
	RecordStart(ctx context.Context, component domain.ComponentName, run func(context.Context) error) error
	// Current は記録の途中のトレースの ID を返す。
	Current() (domain.TraceID, bool)
	// CurrentRecording は、記録の途中のトレースの ID と、何を記録しているかを返す。
	CurrentRecording() (usecase.CurrentRecording, bool)
	// LastEnded は、最後に終わった記録を返す。バックエンドを起動してから終わった記録がなければ false を返す。
	LastEnded() (usecase.EndedRecording, bool)
}

var errNoRecording = fmt.Errorf("recording is not configured: %w", domain.ErrNotReady)

// recordedStart は、コンポーネントを起動する操作 run を、最初から記録する操作にして返す（component は
// Recording.RecordStart と同じ）。r が nil なら errNoRecording、記録の途中なら domain.ErrAlreadyExists を返す
// （裏で始めてから失敗を配信するより、すぐに知らせるため）。
func recordedStart(r Recording, component domain.ComponentName, run func(context.Context) error) (func(context.Context) error, error) {
	if r == nil {
		return nil, errNoRecording
	}
	if id, ok := r.Current(); ok {
		return nil, fmt.Errorf("trace %s is being recorded: %w", id, domain.ErrAlreadyExists)
	}
	return func(ctx context.Context) error { return r.RecordStart(ctx, component, run) }, nil
}

// StartRecording は uiv1connect.TraceServiceHandler を満たす。
// goal_id を添えると、記録を始める前にゴールがあるかを確かめ、始めたトレースをそのゴールに足す。evict_captures を添えると、
// 記録を始める直前に、空きが足りないコンポーネントで古いスナップショットを消す（docs/decisions/0033-capture-space.md）。
// ゴールに足せなければ、始めた記録を終えてからエラーを返す。失敗したときも、消したスナップショットはエラーのメタデータで知らせる。
func (t traceService) StartRecording(ctx context.Context, req *connect.Request[uiv1.StartRecordingRequest]) (*connect.Response[uiv1.StartRecordingResponse], error) {
	if t.recording == nil {
		return nil, toConnectError(errNoRecording)
	}
	goal := domain.GoalID(req.Msg.GetGoalId())
	if err := checkGoal(ctx, t.goals, goal); err != nil {
		return nil, toConnectError(err)
	}
	evicted, err := evictBeforeRecording(ctx, t.recording, t.space, req.Msg.GetEvictCaptures(), goal)
	if err != nil {
		return nil, toConnectError(err)
	}
	id, err := t.recording.Start(ctx, domain.SubmittedObject{})
	if err != nil {
		return nil, withEvicted(toConnectError(err), evicted)
	}
	if err := addTrace(ctx, t.goals, goal, id); err != nil {
		state, err := abandonRecording(ctx, t.recording, id, err)
		return nil, withEvicted(failedOperation(err, id, state), evicted)
	}
	return connect.NewResponse(&uiv1.StartRecordingResponse{TraceId: string(id), EvictedCaptures: evicted}), nil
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
	res := &uiv1.GetRecordingResponse{}
	// LastEnded より先に読む。今終わった記録を、どちらでも見落とさないため。
	if cur, ok := t.recording.CurrentRecording(); ok {
		obj, err := traceproto.SubmittedObjectToProto(cur.Object)
		if err != nil {
			return nil, toConnectError(err)
		}
		res.Recording, res.TraceId, res.Object, res.Startup = true, string(cur.ID), obj, traceproto.ComponentsToProto(cur.Startup)
		res.Exited = traceproto.ComponentsToProto(cur.Exited)
	}
	if last, ok := t.recording.LastEnded(); ok {
		res.LastEnded = toRecordingEnd(last)
	}
	return connect.NewResponse(res), nil
}

// recordingEndReasons は、記録が終わった理由の API での値。
var recordingEndReasons = map[usecase.StopReason]uiv1.RecordingEndReason{
	usecase.StopRequested:    uiv1.RecordingEndReason_RECORDING_END_REASON_REQUESTED,
	usecase.StopByStarter:    uiv1.RecordingEndReason_RECORDING_END_REASON_BY_STARTER,
	usecase.StopStartDone:    uiv1.RecordingEndReason_RECORDING_END_REASON_START_DONE,
	usecase.StopQuiet:        uiv1.RecordingEndReason_RECORDING_END_REASON_QUIET,
	usecase.StopMaxDuration:  uiv1.RecordingEndReason_RECORDING_END_REASON_MAX_DURATION,
	usecase.StopTargetsEnded: uiv1.RecordingEndReason_RECORDING_END_REASON_TARGETS_ENDED,
}

func toRecordingEnd(e usecase.EndedRecording) *uiv1.RecordingEnd {
	out := &uiv1.RecordingEnd{TraceId: string(e.ID), Reason: recordingEndReasons[e.Reason], EndedAt: timestamppb.New(e.At)}
	if e.Err != nil {
		out.Error = e.Err.Error()
	}
	return out
}

// startRecordingFor は、UI から送信する前に、記録の途中でなければ、送信するオブジェクトを起点に記録を始める。
// 記録の途中なら、その記録に任せる（kubectl のために先に始めた記録や、続けて送信したとき）。この送信のために始めた記録の
// ID を返す。始めなければ空。
func startRecordingFor(ctx context.Context, r Recording, obj domain.Object, op domain.Operation) (domain.TraceID, error) {
	if r == nil {
		return "", nil
	}
	if _, ok := r.Current(); ok {
		return "", nil
	}
	id, err := r.Start(ctx, domain.SubmittedObject{GVK: obj.GVK, Namespace: obj.Namespace, Name: obj.Name, Operation: op})
	if errors.Is(err, domain.ErrAlreadyExists) {
		// Current を見てから Start するまでに、本人がほかの記録を始めた。
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("start recording: %w", err)
	}
	return id, nil
}

var errNoGoalTraces = fmt.Errorf("goals are not configured, so a trace cannot be added to a goal: %w", domain.ErrNotReady)

// checkGoal は、goal を添えたときに、トレースを足すゴールがあるかを確かめる。goal が空なら何もしない。goals がなければ
// domain.ErrNotReady を、知らないゴールには domain.ErrNotFound を返す。
func checkGoal(ctx context.Context, goals GoalTraces, goal domain.GoalID) error {
	if goal == "" {
		return nil
	}
	if goals == nil {
		return errNoGoalTraces
	}
	_, err := goals.Get(ctx, goal)
	return err
}

// addTrace は、goal が空でなければ、トレース trace をそのゴールに足す。checkGoal を通したあとに呼ぶ。
func addTrace(ctx context.Context, goals GoalTraces, goal domain.GoalID, trace domain.TraceID) error {
	if goal == "" {
		return nil
	}
	if err := goals.AddTrace(ctx, goal, trace); err != nil {
		return fmt.Errorf("add trace %s to goal %s: %w", trace, goal, err)
	}
	return nil
}

// addCurrentTrace は、goal が空でなく、記録の途中なら、記録の途中のトレースをそのゴールに足す。記録していなければ
// （記録なしで送ったときなど）何もしない。checkGoal を通したあとに呼ぶ。
func addCurrentTrace(ctx context.Context, r Recording, goals GoalTraces, goal domain.GoalID) error {
	if goal == "" || r == nil {
		return nil
	}
	id, ok := r.Current()
	if !ok {
		return nil
	}
	return addTrace(ctx, goals, goal, id)
}

// recordingStartError は、送信の前に記録を始められなかったエラー err を、failed_precondition の Connect のエラーにし、
// 理由（uiv1.RecordingStartFailure）をエラーの詳細に付ける（docs/decisions/0020-submit-when-recording-fails.md）。
// 呼び出しの取り消しと期限切れは、記録の失敗ではないので、ほかのエラーと同じに返す。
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

// recordingStartFailure は、記録を始められなかったエラー err から、どのコンポーネントで、どの種類の理由で
// 失敗したかを取り出す。コンポーネントは domain.ComponentError から、理由は domain のエラーから見分ける。
func recordingStartFailure(err error) *uiv1.RecordingStartFailure {
	f := &uiv1.RecordingStartFailure{Reason: recordingFailureReason(err), Message: err.Error()}
	var ce domain.ComponentError
	if errors.As(err, &ce) {
		f.Component = string(ce.Component)
	}
	return f
}

// recordingFailureReason は、記録を始められなかったエラー err の理由の種類を返す。
func recordingFailureReason(err error) uiv1.RecordingFailureReason {
	switch {
	case errors.Is(err, domain.ErrTracefsMissing):
		return uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_TRACEFS_MISSING
	case errors.Is(err, domain.ErrTracingPermission):
		return uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_PERMISSION_DENIED
	case errors.Is(err, domain.ErrAgentUnreachable):
		return uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_AGENT_UNREACHABLE
	case errors.Is(err, domain.ErrComponentNotRunning):
		return uiv1.RecordingFailureReason_RECORDING_FAILURE_REASON_COMPONENTS_EXITED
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
