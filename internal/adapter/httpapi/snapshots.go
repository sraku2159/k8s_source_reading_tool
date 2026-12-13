package httpapi

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// Snapshots は、スナップショットを取り（usecase.Snapshotting）、目録を一覧し、消す（port.SnapshotStore）。
type Snapshots interface {
	Take(ctx context.Context) (usecase.TakenSnapshot, error)
	List(ctx context.Context) ([]domain.Snapshot, error)
	Delete(ctx context.Context, id domain.SnapshotID) error
}

// snapshotService は SnapshotService の実装。
type snapshotService struct {
	snapshots Snapshots
}

var _ uiv1connect.SnapshotServiceHandler = snapshotService{}

var errNoSnapshots = fmt.Errorf("snapshots are not configured: %w", domain.ErrNotReady)

// TakeSnapshot は uiv1connect.SnapshotServiceHandler を満たす。スナップショットを取れたが印を足せなかったときは、
// 誤りを返す（スナップショットは目録に残り、ListSnapshots で見える）。
func (s snapshotService) TakeSnapshot(ctx context.Context, _ *connect.Request[uiv1.TakeSnapshotRequest]) (*connect.Response[uiv1.TakeSnapshotResponse], error) {
	if s.snapshots == nil {
		return nil, toConnectError(errNoSnapshots)
	}
	taken, err := s.snapshots.Take(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.TakeSnapshotResponse{Snapshot: snapshotToProto(taken.Snapshot), TraceId: string(taken.Trace)}), nil
}

// ListSnapshots は uiv1connect.SnapshotServiceHandler を満たす。
func (s snapshotService) ListSnapshots(ctx context.Context, _ *connect.Request[uiv1.ListSnapshotsRequest]) (*connect.Response[uiv1.ListSnapshotsResponse], error) {
	if s.snapshots == nil {
		return connect.NewResponse(&uiv1.ListSnapshotsResponse{}), nil
	}
	list, err := s.snapshots.List(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListSnapshotsResponse{Snapshots: commonproto.Map(list, snapshotToProto)}), nil
}

// DeleteSnapshot は uiv1connect.SnapshotServiceHandler を満たす。
func (s snapshotService) DeleteSnapshot(ctx context.Context, req *connect.Request[uiv1.DeleteSnapshotRequest]) (*connect.Response[uiv1.DeleteSnapshotResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if s.snapshots == nil {
		return nil, toConnectError(errNoSnapshots)
	}
	if err := s.snapshots.Delete(ctx, domain.SnapshotID(req.Msg.GetId())); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.DeleteSnapshotResponse{}), nil
}

func snapshotToProto(s domain.Snapshot) *uiv1.Snapshot {
	return &uiv1.Snapshot{
		Id:      string(s.ID),
		TakenAt: commonproto.TimeToProto(s.TakenAt),
		Paused:  durationpb.New(s.Paused),
		Dumps:   commonproto.Map(s.Dumps, dumpToProto),
	}
}

func dumpToProto(d domain.ComponentDump) *uiv1.SnapshotDump {
	return &uiv1.SnapshotDump{Component: string(d.Component), Pid: int64(d.PID), Size: d.Size, DiskUsage: d.DiskUsage}
}
