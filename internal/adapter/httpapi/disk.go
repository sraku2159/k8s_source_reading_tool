package httpapi

import (
	"context"
	"fmt"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// Disk は、ディスクの使用量の一覧、ビルドの前の空きの見込み、バージョンを消す操作（usecase.DiskReports が満たす、#843）。
type Disk interface {
	Report(ctx context.Context) (usecase.DiskReport, error)
	BuildSpace(ctx context.Context) (usecase.BuildSpace, error)
	Remove(ctx context.Context, removals []usecase.DiskRemoval) error
}

var _ Disk = (*usecase.DiskReports)(nil)

// diskService は DiskService の実装。
type diskService struct{ disk Disk }

var _ uiv1connect.DiskServiceHandler = diskService{}

var errNoDisk = fmt.Errorf("the disk usage is not configured: %w", domain.ErrNotReady)

// GetDiskUsage は uiv1connect.DiskServiceHandler を満たす。
func (s diskService) GetDiskUsage(ctx context.Context, _ *connect.Request[uiv1.GetDiskUsageRequest]) (*connect.Response[uiv1.GetDiskUsageResponse], error) {
	if s.disk == nil {
		return nil, toConnectError(errNoDisk)
	}
	r, err := s.disk.Report(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	res := &uiv1.GetDiskUsageResponse{
		Space:      diskSpaceToProto(r.Space),
		Versions:   commonproto.Map(r.Versions, diskVersionToProto),
		Others:     commonproto.Map(r.Others, diskEntryToProto),
		UsedBytes:  r.Used(),
		MeasuredAt: commonproto.TimeToProto(r.MeasuredAt),
		Unreadable: commonproto.Map(r.Unreadable, unreadableToProto),

		ComponentsKnown: r.ComponentsKnown,
	}
	if r.SnapshotsErr != nil {
		res.SnapshotsError = r.SnapshotsErr.Error()
	}
	return connect.NewResponse(res), nil
}

// GetBuildSpace は uiv1connect.DiskServiceHandler を満たす。
func (s diskService) GetBuildSpace(ctx context.Context, _ *connect.Request[uiv1.GetBuildSpaceRequest]) (*connect.Response[uiv1.GetBuildSpaceResponse], error) {
	if s.disk == nil {
		return nil, toConnectError(errNoDisk)
	}
	b, err := s.disk.BuildSpace(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetBuildSpaceResponse{
		Space: diskSpaceToProto(b.Space),
		Estimates: commonproto.Map(b.Estimates, func(e usecase.DiskEstimate) *uiv1.DiskEstimate {
			return &uiv1.DiskEstimate{Source: string(e.Source), Bytes: e.Bytes, Measured: e.Measured}
		}),
		NeededBytes: b.Needed(),
		Short:       b.Short(),
	}), nil
}

// RemoveDiskVersions は uiv1connect.DiskServiceHandler を満たす。
func (s diskService) RemoveDiskVersions(ctx context.Context, req *connect.Request[uiv1.RemoveDiskVersionsRequest]) (*connect.Response[uiv1.RemoveDiskVersionsResponse], error) {
	if s.disk == nil {
		return nil, toConnectError(errNoDisk)
	}
	removals := commonproto.Map(req.Msg.GetRemovals(), func(r *uiv1.DiskRemoval) usecase.DiskRemoval {
		return usecase.DiskRemoval{Kind: domain.DiskKind(r.GetKind()), Source: domain.SourceName(r.GetSource()), Commit: r.GetCommit()}
	})
	if err := s.disk.Remove(ctx, removals); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.RemoveDiskVersionsResponse{}), nil
}

func diskSpaceToProto(s domain.DiskSpace) *uiv1.DiskSpace {
	return &uiv1.DiskSpace{TotalBytes: s.Total, FreeBytes: s.Free}
}

func diskVersionToProto(v usecase.DiskVersion) *uiv1.DiskVersion {
	return &uiv1.DiskVersion{
		Source:      string(v.Source),
		Commit:      v.Commit,
		Tags:        v.Tags,
		SourceBytes: v.SourceBytes,
		CacheBytes:  v.CacheBytes,
		UsedAt:      commonproto.TimeToProto(v.UsedAt),
		Components:  commonproto.Map(v.Components, func(c domain.ComponentName) string { return string(c) }),
		Goals: commonproto.Map(v.Goals, func(g usecase.DiskGoal) *uiv1.DiskGoal {
			return &uiv1.DiskGoal{Id: string(g.ID), Title: g.Title}
		}),
		Keep: string(v.Keep),
	}
}

func diskEntryToProto(e domain.DiskEntry) *uiv1.DiskEntry {
	return &uiv1.DiskEntry{Kind: string(e.Kind), Name: e.Name, Bytes: e.Bytes}
}
