package httpapi_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// stubReleases は、list を返し、いま確かめるよう求められたかを refreshed に残す。
type stubReleases struct {
	list      []usecase.SourceReleases
	refreshed *bool
}

func (s stubReleases) List(_ context.Context, refresh bool) ([]usecase.SourceReleases, error) {
	*s.refreshed = refresh
	return s.list, nil
}

func (stubReleases) Interval() time.Duration { return time.Hour }

func (f *fixture) releaseClient() uiv1connect.ReleaseServiceClient {
	return uiv1connect.NewReleaseServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

func TestListReleases(t *testing.T) {
	at := time.Date(2026, 12, 24, 4, 0, 0, 0, time.UTC)
	stub := stubReleases{refreshed: new(bool), list: []usecase.SourceReleases{
		{
			Source: "kubernetes", Components: []domain.ComponentName{"kube-apiserver"}, CheckedAt: at,
			Default: "v1.38.0", Checked: domain.CheckedVersions{Oldest: domain.KubeVersion{Major: 1, Minor: 6}, Newest: domain.KubeVersion{Major: 1, Minor: 37}},
			Releases: domain.Releases([]domain.SourceTag{{Name: "v1.38.0"}, {Name: "v1.36.0"}}),
		},
		{Source: "etcd", Problem: "no route"},
	}}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Releases = stub }).releaseClient()
	want := &uiv1.ListReleasesResponse{CheckInterval: durationpb.New(time.Hour), Sources: []*uiv1.SourceReleases{
		{
			Source: "kubernetes", Components: []string{"kube-apiserver"}, CheckedAt: timestamppb.New(at),
			DefaultRef: "v1.38.0", CheckedOldest: "1.6", CheckedNewest: "1.37",
			Releases: []*uiv1.Release{{Tag: "v1.38.0", Line: "1.38", Unchecked: true}, {Tag: "v1.36.0", Line: "1.36"}},
		},
		{Source: "etcd", Problem: "no route"},
	}}
	for _, refresh := range []bool{false, true} {
		res, err := client.ListReleases(t.Context(), connect.NewRequest(&uiv1.ListReleasesRequest{Refresh: refresh}))
		if err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(res.Msg, want) || *stub.refreshed != refresh {
			t.Errorf("ListReleases(refresh: %v) = %v with refresh %v, want %v", refresh, res.Msg, *stub.refreshed, want)
		}
	}
}

func TestReleaseServiceWithoutConfiguration(t *testing.T) {
	_, err := newFixture(t).releaseClient().ListReleases(t.Context(), connect.NewRequest(&uiv1.ListReleasesRequest{}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("ListReleases = %v, want failed_precondition", err)
	}
}
