package httpapi_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// stubRefs は、受け取った問い合わせを覚え、決めた答えを返す NameReferences。
type stubRefs struct {
	asked []string
	refs  usecase.References
	err   error
}

func (s *stubRefs) Kind(_ context.Context, gvk domain.GroupVersionKind) (usecase.References, error) {
	s.asked = append(s.asked, "kind "+gvk.APIVersion()+" "+gvk.Kind)
	return s.refs, s.err
}

func (s *stubRefs) FeatureGate(_ context.Context, component domain.ComponentName, name string) (usecase.References, error) {
	s.asked = append(s.asked, "gate "+string(component)+" "+name)
	return s.refs, s.err
}

func (s *stubRefs) Flag(_ context.Context, component domain.ComponentName, name string) (usecase.References, error) {
	s.asked = append(s.asked, "flag "+string(component)+" "+name)
	return s.refs, s.err
}

func TestNameReferences(t *testing.T) {
	stub := &stubRefs{refs: usecase.References{Component: "kube-apiserver", Searched: true, Items: []usecase.NameReference{{
		Link:     usecase.SourceLink{Position: domain.Position{File: "pkg/controller/podgc/gc_controller.go", Line: 3, Column: 1}, Permalink: "https://example.invalid/l3"},
		Function: "(*PodGCController).gc",
	}}}}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.References = stub }).sourceClient()
	ctx := t.Context()
	want := &uiv1.FindNameReferencesResponse{Component: "kube-apiserver", Searched: true, References: []*uiv1.NameReference{{
		Link: &uiv1.SourceLink{
			Position:  &uiv1.SourcePosition{Path: "pkg/controller/podgc/gc_controller.go", Line: 3, Column: 1},
			Permalink: "https://example.invalid/l3",
		},
		Function: "(*PodGCController).gc",
	}}}
	reqs := []*uiv1.FindNameReferencesRequest{
		{Subject: &uiv1.FindNameReferencesRequest_Kind{Kind: &uiv1.ObjectKind{Group: "apps", Version: "v1", Kind: "Deployment"}}},
		{Subject: &uiv1.FindNameReferencesRequest_FeatureGate{FeatureGate: &uiv1.NamedSetting{Component: "kubelet", Name: "PodLevelResources"}}},
		{Subject: &uiv1.FindNameReferencesRequest_Flag{Flag: &uiv1.NamedSetting{Component: "kubelet", Name: "max-pods"}}},
	}
	for _, req := range reqs {
		got, err := client.FindNameReferences(ctx, connect.NewRequest(req))
		if err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(got.Msg, want) {
			t.Errorf("FindNameReferences(%v) = %v, want %v", req, got.Msg, want)
		}
	}
	if w := []string{"kind apps/v1 Deployment", "gate kubelet PodLevelResources", "flag kubelet max-pods"}; len(stub.asked) != 3 ||
		stub.asked[0] != w[0] || stub.asked[1] != w[1] || stub.asked[2] != w[2] {
		t.Errorf("asked %v, want %v", stub.asked, w)
	}

	// 欠けた要求は invalid_argument、まだビルドしていなければ not_found。
	bad := []*uiv1.FindNameReferencesRequest{
		{},
		{Subject: &uiv1.FindNameReferencesRequest_Kind{Kind: &uiv1.ObjectKind{Version: "v1"}}},
		{Subject: &uiv1.FindNameReferencesRequest_FeatureGate{FeatureGate: &uiv1.NamedSetting{Name: "X"}}},
		{Subject: &uiv1.FindNameReferencesRequest_Flag{Flag: &uiv1.NamedSetting{Component: "kubelet"}}},
	}
	for _, req := range bad {
		if _, err := client.FindNameReferences(ctx, connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("FindNameReferences(%v): %v, want invalid_argument", req, err)
		}
	}
	stub.err = domain.ErrNotFound
	if _, err := client.FindNameReferences(ctx, connect.NewRequest(reqs[2])); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("FindNameReferences before the build: %v, want not_found", err)
	}
}

// 名前を使っている箇所を探す仕組みを渡していなければ failed_precondition。
func TestNameReferencesNotConfigured(t *testing.T) {
	client := newFixtureWith(t, nil).sourceClient()
	_, err := client.FindNameReferences(t.Context(), connect.NewRequest(&uiv1.FindNameReferencesRequest{
		Subject: &uiv1.FindNameReferencesRequest_Kind{Kind: &uiv1.ObjectKind{Version: "v1", Kind: "Pod"}},
	}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("FindNameReferences without name references: %v, want failed_precondition", err)
	}
}
