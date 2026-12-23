package httpapi_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/docsite"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// stubUsage は、受け取った問い合わせを覚え、決めた答えを返す UsageDocs。
type stubUsage struct {
	asked []string
	pages usecase.UsagePages
	page  usecase.UsagePage
	err   error
}

func (s *stubUsage) Kind(_ context.Context, gvk domain.GroupVersionKind) (usecase.UsagePages, error) {
	s.asked = append(s.asked, "kind "+gvk.APIVersion()+" "+gvk.Kind)
	return s.pages, s.err
}

func (s *stubUsage) FeatureGate(_ context.Context, name string) (usecase.UsagePages, error) {
	s.asked = append(s.asked, "gate "+name)
	return s.pages, s.err
}

func (s *stubUsage) Flag(_ context.Context, component domain.ComponentName, name string) (usecase.UsagePages, error) {
	s.asked = append(s.asked, "flag "+string(component)+" "+name)
	return s.pages, s.err
}

func (s *stubUsage) Page(_ context.Context, version domain.KubeVersion, path string) (usecase.UsagePage, error) {
	s.asked = append(s.asked, "page "+version.String()+" "+path)
	return s.page, s.err
}

var usageSource = usecase.UsageSource{Version: domain.KubeVersion{Major: 1, Minor: 36}, Branch: "release-1.36", Commit: "4808519c"}

func TestFindNameDocs(t *testing.T) {
	stub := &stubUsage{pages: usecase.UsagePages{Source: usageSource, Name: "Pod", Pages: []docsite.Match{{
		Path: "content/en/docs/concepts/workloads/pods/_index.md", Title: "Pods", Snippet: "A Pod runs containers.", Count: 3, Primary: true,
	}}}}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.UsageDocs = stub }).sourceClient()
	ctx := t.Context()
	want := &uiv1.FindNameDocsResponse{
		Source: &uiv1.DocsSource{Version: "1.36", Branch: "release-1.36", Commit: "4808519c"},
		Name:   "Pod",
		Pages: []*uiv1.DocPageMatch{{
			Path: "content/en/docs/concepts/workloads/pods/_index.md", Title: "Pods", Snippet: "A Pod runs containers.", Count: 3, Primary: true,
		}},
	}
	reqs := []*uiv1.FindNameDocsRequest{
		{Subject: &uiv1.FindNameDocsRequest_Kind{Kind: &uiv1.ObjectKind{Version: "v1", Kind: "Pod"}}},
		{Subject: &uiv1.FindNameDocsRequest_FeatureGate{FeatureGate: &uiv1.NamedSetting{Component: "kubelet", Name: "SidecarContainers"}}},
		{Subject: &uiv1.FindNameDocsRequest_Flag{Flag: &uiv1.NamedSetting{Component: "kubelet", Name: "max-pods"}}},
	}
	for _, req := range reqs {
		got, err := client.FindNameDocs(ctx, connect.NewRequest(req))
		if err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(got.Msg, want) {
			t.Errorf("FindNameDocs(%v) = %v, want %v", req, got.Msg, want)
		}
	}
	if w := []string{"kind v1 Pod", "gate SidecarContainers", "flag kubelet max-pods"}; len(stub.asked) != 3 ||
		stub.asked[0] != w[0] || stub.asked[1] != w[1] || stub.asked[2] != w[2] {
		t.Errorf("asked %v, want %v", stub.asked, w)
	}
	bad := []*uiv1.FindNameDocsRequest{
		{},
		{Subject: &uiv1.FindNameDocsRequest_Kind{Kind: &uiv1.ObjectKind{Version: "v1"}}},
		{Subject: &uiv1.FindNameDocsRequest_FeatureGate{FeatureGate: &uiv1.NamedSetting{Component: "kubelet"}}},
		{Subject: &uiv1.FindNameDocsRequest_Flag{Flag: &uiv1.NamedSetting{Name: "max-pods"}}},
	}
	for _, req := range bad {
		if _, err := client.FindNameDocs(ctx, connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("FindNameDocs(%v): %v, want invalid_argument", req, err)
		}
	}
	stub.err = domain.ErrNotFound
	if _, err := client.FindNameDocs(ctx, connect.NewRequest(reqs[0])); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("FindNameDocs before the build: %v, want not_found", err)
	}
}

func TestGetDocPage(t *testing.T) {
	const path = "content/en/docs/concepts/workloads/pods/_index.md"
	stub := &stubUsage{page: usecase.UsagePage{Source: usageSource, Path: path, Title: "Pods", Markdown: "A Pod.\n", Link: "https://github.com/kubernetes/website/blob/4808519c/" + path}}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.UsageDocs = stub }).sourceClient()
	ctx := t.Context()
	got, err := client.GetDocPage(ctx, connect.NewRequest(&uiv1.GetDocPageRequest{Version: "1.36", Path: path}))
	if err != nil {
		t.Fatal(err)
	}
	want := &uiv1.GetDocPageResponse{Source: &uiv1.DocsSource{Version: "1.36", Branch: "release-1.36", Commit: "4808519c"},
		Path: path, Title: "Pods", Markdown: "A Pod.\n", Link: stub.page.Link}
	if !proto.Equal(got.Msg, want) || len(stub.asked) != 1 || stub.asked[0] != "page 1.36 "+path {
		t.Errorf("GetDocPage = %v (asked %v), want %v", got.Msg, stub.asked, want)
	}
	for _, req := range []*uiv1.GetDocPageRequest{
		{Version: "v1.36", Path: path},
		{Version: "1.36", Path: "content/en/docs/../../README.md"},
		{Version: "1.36", Path: "content/en/examples/pods/simple-pod.yaml"},
	} {
		if _, err := client.GetDocPage(ctx, connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("GetDocPage(%v): %v, want invalid_argument", req, err)
		}
	}
	stub.err = domain.ErrNotFound
	if _, err := client.GetDocPage(ctx, connect.NewRequest(&uiv1.GetDocPageRequest{Version: "1.36", Path: path})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("GetDocPage of a missing page: %v, want not_found", err)
	}
}

// 使い方を返す仕組みを渡していなければ failed_precondition。
func TestUsageDocsNotConfigured(t *testing.T) {
	client := newFixtureWith(t, nil).sourceClient()
	_, err := client.FindNameDocs(t.Context(), connect.NewRequest(&uiv1.FindNameDocsRequest{
		Subject: &uiv1.FindNameDocsRequest_Kind{Kind: &uiv1.ObjectKind{Version: "v1", Kind: "Pod"}},
	}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("FindNameDocs without usage docs: %v, want failed_precondition", err)
	}
}
