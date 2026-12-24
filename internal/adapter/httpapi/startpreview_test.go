package httpapi_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// stubPreviews は、渡された指定を asked に残し、preview を返す。
type stubPreviews struct {
	asked   *domain.SourcePins
	preview usecase.StartPreview
}

func (s stubPreviews) Preview(_ context.Context, pins domain.SourcePins) (usecase.StartPreview, error) {
	*s.asked = pins
	return s.preview, nil
}

func TestPreviewStart(t *testing.T) {
	old, planned := domain.SourceSpec{Location: "k8s", Ref: "v1.36.0"}, domain.SourceSpec{Location: "k8s", Ref: "v1.35.0"}
	stub := stubPreviews{asked: new(domain.SourcePins), preview: usecase.StartPreview{
		Components: []usecase.ComponentPreview{
			{Component: "etcd", Build: domain.BuildUndecided, Reason: domain.BuildReasonFollows},
			{Component: "kube-apiserver", Planned: domain.PlannedReference{Spec: planned, Known: true}, Previous: &old,
				Build: domain.BuildNeeded, Reason: domain.BuildReasonChanged, Running: true,
				Go:       &domain.GoChoice{Version: "1.8.7", Declared: "1.7.5", Reason: "no arm64 release"},
				Settings: domain.Settings{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"A": true}}},
		},
		Data: []usecase.DataPreview{{Component: "etcd", Incomplete: true, Sources: []usecase.DataSourcePreview{{
			Source: "kubernetes", Newest: domain.DataWriter{Ref: "v1.36.0", Commit: "abc"},
			Planned: domain.PlannedReference{Spec: planned, Known: true}, Order: domain.DataOlder,
		}}}},
	}}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Cluster.StartPreviews = stub }).clusterClient()
	resp, err := client.PreviewStart(t.Context(), connect.NewRequest(&uiv1.PreviewStartRequest{
		Plan: &uiv1.StartPlan{Pins: map[string]*commonv1.SourceSpec{"kubernetes": {Ref: "v1.35.0"}}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := stub.asked.Sources["kubernetes"].Ref; got != "v1.35.0" {
		t.Errorf("asked for %q, want v1.35.0", got)
	}
	spec := func(ref string) *commonv1.SourceSpec { return &commonv1.SourceSpec{Location: "k8s", Ref: ref} }
	want := &uiv1.PreviewStartResponse{
		Components: []*uiv1.ComponentPreview{
			{Component: "etcd", Build: "undecided", Reason: "follows"},
			{Component: "kube-apiserver", Planned: spec("v1.35.0"), Previous: spec("v1.36.0"), Build: "build", Reason: "changed", Running: true,
				Go:       &uiv1.GoChoice{Version: "1.8.7", Declared: "1.7.5", Reason: "no arm64 release"},
				Settings: &commonv1.Settings{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"A": true}}},
		},
		Data: []*uiv1.DataPreview{{Component: "etcd", Incomplete: true, Sources: []*uiv1.DataSourcePreview{{
			Source: "kubernetes", NewestRef: "v1.36.0", NewestCommit: "abc", Planned: spec("v1.35.0"), Order: "older",
		}}}},
	}
	if !proto.Equal(resp.Msg, want) {
		t.Errorf("PreviewStart = %v, want %v", resp.Msg, want)
	}
}

func TestPreviewStartNotConfigured(t *testing.T) {
	_, err := newFixture(t).clusterClient().PreviewStart(t.Context(), connect.NewRequest(&uiv1.PreviewStartRequest{}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("err = %v, want failed_precondition", err)
	}
}
