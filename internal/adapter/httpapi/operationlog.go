package httpapi

import (
	"context"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// GetOperationLog は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) GetOperationLog(context.Context, *connect.Request[uiv1.GetOperationLogRequest]) (*connect.Response[uiv1.GetOperationLogResponse], error) {
	resp := operationViewToProto(s.cluster.OperationLog.View())
	if s.cluster.Histories != nil {
		resp.Histories = commonproto.Map(s.cluster.Histories.View(), historyDownloadToProto)
	}
	return connect.NewResponse(resp), nil
}

func historyDownloadToProto(d domain.HistoryDownload) *uiv1.HistoryDownload {
	h := &uiv1.HistoryDownload{Location: d.Location, State: string(d.State), Error: validText(d.Error)}
	if d.Output != nil {
		h.Output = commandOutputToProto(*d.Output)
	}
	if !d.RetryAt.IsZero() {
		h.RetryAt = commonproto.TimeToProto(d.RetryAt)
	}
	return h
}

func operationViewToProto(v usecase.OperationView) *uiv1.GetOperationLogResponse {
	resp := &uiv1.GetOperationLogResponse{
		Operation: v.Operation,
		Running:   v.Running,
		Lines:     commonproto.Map(v.Lines, operationLineToProto),
		Dropped:   int32(v.Dropped),
	}
	if st := v.Step; st != nil {
		resp.Step = &uiv1.OperationStep{Progress: progressToProto(st.Progress), Elapsed: durationpb.New(st.Elapsed)}
		if st.Output != nil {
			resp.Step.Output, resp.Step.Idle = commandOutputToProto(*st.Output), durationpb.New(st.Idle)
		}
	}
	return resp
}

func operationLineToProto(l usecase.OperationLine) *uiv1.OperationLogLine {
	line := &uiv1.OperationLogLine{Time: commonproto.TimeToProto(l.Time)}
	if l.Progress != nil {
		line.Entry = &uiv1.OperationLogLine_Progress{Progress: progressToProto(*l.Progress)}
	} else {
		line.Entry = &uiv1.OperationLogLine_Text{Text: validText(l.Text)}
	}
	return line
}

func progressToProto(e usecase.ProgressEvent) *uiv1.ClusterProgress {
	return &uiv1.ClusterProgress{Step: string(e.Step), Target: e.Target, Status: string(e.Status), Error: validText(e.Error), ErrorKind: string(e.ErrorKind)}
}

func commandOutputToProto(o domain.CommandOutput) *uiv1.CommandOutput {
	out := &uiv1.CommandOutput{Text: validText(o.Text), Phase: string(o.Phase)}
	if o.Percent != nil {
		p := int32(*o.Percent)
		out.Percent = &p
	}
	return out
}

// validText は、UTF-8 として正しくないバイトを U+FFFD に置き換える。コマンドの出力には、リモートのリポジトリが別の文字コードで送った文が
// 入ることがあり、protobuf の string は UTF-8 でなければ送れないため。
func validText(s string) string { return strings.ToValidUTF8(s, "\uFFFD") }
