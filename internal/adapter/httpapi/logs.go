package httpapi

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

const (
	// DefaultLogHeartbeat は、ログのストリームで空の応答を送る間隔のデフォルト。
	DefaultLogHeartbeat = 15 * time.Second
	// maxLogBatch は、1つの応答にまとめるログの行の数の上限。行ごとに送ると、ビルドのログのように一度に
	// 多く出るときに応答の数が増えすぎるため、そのとき届いている分をまとめて送る。
	maxLogBatch = 256
)

// WatchLogs は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) WatchLogs(ctx context.Context, req *connect.Request[uiv1.WatchLogsRequest], stream *connect.ServerStream[uiv1.WatchLogsResponse]) error {
	kind, err := logKindFromProto(req.Msg.GetKind())
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	lines, err := s.cluster.Logs.Logs(ctx, domain.ComponentName(req.Msg.GetComponent()), kind)
	if err != nil {
		return toConnectError(err)
	}
	if err := stream.Send(&uiv1.WatchLogsResponse{}); err != nil {
		return err
	}
	tick := time.NewTicker(s.cluster.LogHeartbeat)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if err := stream.Send(&uiv1.WatchLogsResponse{}); err != nil {
				return err
			}
		case first, ok := <-lines:
			if !ok {
				return nil
			}
			batch, open := takeAvailable(first, lines, maxLogBatch)
			if err := stream.Send(&uiv1.WatchLogsResponse{Lines: commonproto.Map(batch, logLineToProto)}); err != nil {
				return err
			}
			if !open {
				return nil
			}
			tick.Reset(s.cluster.LogHeartbeat)
		}
	}
}

// takeAvailable は、first に続けて、待たずに読める行を max 行まで読む。open は lines がまだ閉じていないか。
func takeAvailable(first domain.LogLine, lines <-chan domain.LogLine, max int) (batch []domain.LogLine, open bool) {
	batch = append(batch, first)
	for len(batch) < max {
		select {
		case l, ok := <-lines:
			if !ok {
				return batch, false
			}
			batch = append(batch, l)
		default:
			return batch, true
		}
	}
	return batch, true
}

func logKindFromProto(kind string) (domain.LogKind, error) {
	switch k := domain.LogKind(kind); k {
	case domain.LogBuild, domain.LogRun:
		return k, nil
	}
	return "", fmt.Errorf("log kind %q: want %q or %q", kind, domain.LogBuild, domain.LogRun)
}
