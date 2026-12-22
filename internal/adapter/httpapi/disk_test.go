package httpapi_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

type stubDisk struct {
	report usecase.DiskReport
	space  usecase.BuildSpace
}

func (s stubDisk) Report(context.Context) (usecase.DiskReport, error)     { return s.report, nil }
func (s stubDisk) BuildSpace(context.Context) (usecase.BuildSpace, error) { return s.space, nil }

func (f *fixture) diskClient() uiv1connect.DiskServiceClient {
	return uiv1connect.NewDiskServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

func TestDiskService(t *testing.T) {
	at := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	disk := stubDisk{
		report: usecase.DiskReport{
			Space: domain.DiskSpace{Total: 100, Free: 9},
			Versions: []usecase.DiskVersion{{
				Source: "etcd", Commit: "abc", Tags: []string{"v3.6.8"}, SourceBytes: 1, CacheBytes: 2, UsedAt: at,
				Components: []domain.ComponentName{"etcd"}, Goals: []usecase.DiskGoal{{ID: "goal-1", Title: "書き込み"}},
			}},
			Others:     []domain.DiskEntry{{Kind: domain.DiskGo, Name: "1.24.6", Bytes: 4}},
			MeasuredAt: at, ComponentsKnown: true, SnapshotsErr: domain.ErrAgentUnreachable,
		},
		space: usecase.BuildSpace{
			Space:     domain.DiskSpace{Total: 100, Free: 9},
			Estimates: []usecase.DiskEstimate{{Source: "etcd", Bytes: 3, Measured: true}, {Source: "kubernetes", Bytes: 7}},
		},
	}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Disk = disk }).diskClient()

	usage, err := client.GetDiskUsage(t.Context(), connect.NewRequest(&uiv1.GetDiskUsageRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	space := &uiv1.DiskSpace{TotalBytes: 100, FreeBytes: 9}
	wantUsage := &uiv1.GetDiskUsageResponse{
		Space: space,
		Versions: []*uiv1.DiskVersion{{
			Source: "etcd", Commit: "abc", Tags: []string{"v3.6.8"}, SourceBytes: 1, CacheBytes: 2, UsedAt: timestamppb.New(at),
			Components: []string{"etcd"}, Goals: []*uiv1.DiskGoal{{Id: "goal-1", Title: "書き込み"}},
		}},
		Others:     []*uiv1.DiskEntry{{Kind: "go", Name: "1.24.6", Bytes: 4}},
		UsedBytes:  7,
		MeasuredAt: timestamppb.New(at), ComponentsKnown: true, SnapshotsError: domain.ErrAgentUnreachable.Error(),
	}
	if !proto.Equal(usage.Msg, wantUsage) {
		t.Errorf("GetDiskUsage() = %v, want %v", usage.Msg, wantUsage)
	}

	build, err := client.GetBuildSpace(t.Context(), connect.NewRequest(&uiv1.GetBuildSpaceRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	wantBuild := &uiv1.GetBuildSpaceResponse{
		Space:       space,
		Estimates:   []*uiv1.DiskEstimate{{Source: "etcd", Bytes: 3, Measured: true}, {Source: "kubernetes", Bytes: 7}},
		NeededBytes: 10,
		Short:       true,
	}
	if !proto.Equal(build.Msg, wantBuild) {
		t.Errorf("GetBuildSpace() = %v, want %v", build.Msg, wantBuild)
	}
}

func TestDiskServiceNotConfigured(t *testing.T) {
	client := newFixtureWith(t, nil).diskClient()
	_, usage := client.GetDiskUsage(t.Context(), connect.NewRequest(&uiv1.GetDiskUsageRequest{}))
	_, build := client.GetBuildSpace(t.Context(), connect.NewRequest(&uiv1.GetBuildSpaceRequest{}))
	for _, err := range []error{usage, build} {
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("error = %v, want failed_precondition", err)
		}
	}
}
