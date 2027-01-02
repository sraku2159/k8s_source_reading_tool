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

// TraceDeletion は、使う人が選んだトレースを消す前の確認と、消す操作。*usecase.TraceRetention が満たす。
type TraceDeletion interface {
	PreviewDelete(ctx context.Context, ids []domain.TraceID) (usecase.TraceDeletionPreview, error)
	// Delete は、消したスナップショットの ID を返す（失敗したときも、それまでに消したもの）。
	Delete(ctx context.Context, id domain.TraceID) ([]domain.CaptureID, error)
}

var errNoTraceDeletion = fmt.Errorf("deleting traces is not configured: %w", domain.ErrNotReady)

// PreviewTraceDeletion は uiv1connect.TraceServiceHandler を満たす。
func (t traceService) PreviewTraceDeletion(ctx context.Context, req *connect.Request[uiv1.PreviewTraceDeletionRequest]) (*connect.Response[uiv1.PreviewTraceDeletionResponse], error) {
	if len(req.Msg.GetIds()) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("ids is required"))
	}
	if t.deletion == nil {
		return nil, toConnectError(errNoTraceDeletion)
	}
	p, err := t.deletion.PreviewDelete(ctx, commonproto.Map(req.Msg.GetIds(), func(id string) domain.TraceID { return domain.TraceID(id) }))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(deletionPreviewToProto(p)), nil
}

// DeleteTrace は uiv1connect.TraceServiceHandler を満たす。一緒に消したスナップショットを開いていれば閉じる（DeleteCapture と同じ）。
// 閉じないと、ファイルを消しても、時間切れで閉じるまでディスクが空かない。
func (t traceService) DeleteTrace(ctx context.Context, req *connect.Request[uiv1.DeleteTraceRequest]) (*connect.Response[uiv1.DeleteTraceResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if t.deletion == nil {
		return nil, toConnectError(errNoTraceDeletion)
	}
	captures, err := t.deletion.Delete(ctx, domain.TraceID(req.Msg.GetId()))
	t.closeCaptures(captures)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.DeleteTraceResponse{Captures: int32(len(captures))}), nil
}

// deletionPreviewToProto は、消す前の確認を画面の API の形にする（入力だけで決まる関数）。
func deletionPreviewToProto(p usecase.TraceDeletionPreview) *uiv1.PreviewTraceDeletionResponse {
	out := &uiv1.PreviewTraceDeletionResponse{
		Deletable: commonproto.Map(p.Delete, func(id domain.TraceID) string { return string(id) }),
		Kept: commonproto.Map(p.Keep, func(k usecase.KeptTrace) *uiv1.KeptTrace {
			return &uiv1.KeptTrace{
				Id: string(k.Trace), Reason: keepReasons[k.Reason],
				GoalTitles: commonproto.Map(k.Goals, func(g domain.Goal) string { return g.Title }),
			}
		}),
		Captures:         int32(len(p.Captures)),
		CaptureDiskUsage: p.CaptureBytes,
		Sooner: commonproto.Map(p.Sooner, func(e usecase.TraceExpiry) *uiv1.TraceExpiry {
			return &uiv1.TraceExpiry{Id: string(e.Trace), ExpiresAt: commonproto.TimeToProto(e.ExpiresAt)}
		}),
		Unreadable: commonproto.Map(p.UnreadableGoals, unreadableToProto),
	}
	if p.CapturesErr != nil {
		out.CapturesError = p.CapturesErr.Error()
	}
	return out
}

var keepReasons = map[usecase.TraceKeepReason]uiv1.TraceKeepReason{
	usecase.KeepLinked:      uiv1.TraceKeepReason_TRACE_KEEP_REASON_LINKED,
	usecase.KeepUnfinished:  uiv1.TraceKeepReason_TRACE_KEEP_REASON_UNFINISHED,
	usecase.KeepUnknownLink: uiv1.TraceKeepReason_TRACE_KEEP_REASON_UNKNOWN_LINK,
}
