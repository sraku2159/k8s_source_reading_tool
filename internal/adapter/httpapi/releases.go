package httpapi

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// Releases は、ソースごとの正式リリースの一覧を返す（usecase.ReleaseList が満たす、#987）。
type Releases interface {
	List(ctx context.Context, refresh bool) ([]usecase.SourceReleases, error)
	// Interval は、確かめ直すまでの時間。
	Interval() time.Duration
}

var _ Releases = (*usecase.ReleaseList)(nil)

// releaseService は ReleaseService の実装。
type releaseService struct{ releases Releases }

var _ uiv1connect.ReleaseServiceHandler = releaseService{}

var errNoReleases = fmt.Errorf("the release list is not configured: %w", domain.ErrNotReady)

// ListReleases は uiv1connect.ReleaseServiceHandler を満たす。
func (s releaseService) ListReleases(ctx context.Context, req *connect.Request[uiv1.ListReleasesRequest]) (*connect.Response[uiv1.ListReleasesResponse], error) {
	if s.releases == nil {
		return nil, toConnectError(errNoReleases)
	}
	list, err := s.releases.List(ctx, req.Msg.GetRefresh())
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListReleasesResponse{
		Sources:       commonproto.Map(list, sourceReleasesToProto),
		CheckInterval: durationpb.New(s.releases.Interval()),
	}), nil
}

func sourceReleasesToProto(s usecase.SourceReleases) *uiv1.SourceReleases {
	out := &uiv1.SourceReleases{
		Source:     string(s.Source),
		Components: commonproto.Map(s.Components, func(n domain.ComponentName) string { return string(n) }),
		Releases: commonproto.Map(s.Releases, func(r domain.Release) *uiv1.Release {
			return &uiv1.Release{Tag: r.Tag.Name, Line: r.Version.Line(), Unchecked: !s.Checked.Covers(r.Version)}
		}),
		Problem:    s.Problem,
		DefaultRef: s.Default,
	}
	if s.Checked != (domain.CheckedVersions{}) {
		out.CheckedOldest, out.CheckedNewest = s.Checked.Oldest.String(), s.Checked.Newest.String()
	}
	if !s.CheckedAt.IsZero() {
		out.CheckedAt = timestamppb.New(s.CheckedAt)
	}
	return out
}
