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
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

type stubFeatures []usecase.ComponentFeatures

func (s stubFeatures) List(context.Context) ([]usecase.ComponentFeatures, error) { return s, nil }

// stubDefinitions は、読み直すと reloaded を返す Definitions。
type stubDefinitions struct{ report, reloaded domain.DefinitionReport }

func (s stubDefinitions) Report() (domain.DefinitionReport, error) { return s.report, nil }
func (s stubDefinitions) Reload() (domain.DefinitionReport, error) { return s.reloaded, nil }

func (f *fixture) featureClient() uiv1connect.FeatureServiceClient {
	return uiv1connect.NewFeatureServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

func TestListFeatures(t *testing.T) {
	var facts domain.Facts
	facts.Set("file:build", "echo secret")
	missing := domain.Condition{Fact: "file:build", Op: domain.OpContains, Value: "DBG"}.Check(facts)
	source := domain.PreparedSource{Name: "kubernetes", Build: domain.BuildSource{Resolved: domain.ResolvedSource{Commit: "abc"}}}
	list := stubFeatures{
		{Component: "etcd", Features: []domain.FeatureStatus{{Feature: domain.FeatureSubmit, State: domain.FeatureNotApplicable}}},
		{Component: "kube-proxy", Source: source, Features: []domain.FeatureStatus{{
			Feature: domain.FeatureBuild, State: domain.FeatureUnusable, Candidate: "dbg",
			Use:     domain.FeatureUse{Description: "make", NonDefault: []string{"--x"}},
			Missing: []domain.ConditionResult{missing},
		}}},
	}
	res, err := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Features.List = list }).featureClient().ListFeatures(t.Context(), connect.NewRequest(&uiv1.ListFeaturesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Msg.GetComponents()
	if len(got) != 2 || got[0].GetSource() != nil || got[1].GetSource().GetName() != "kubernetes" {
		t.Fatalf("components = %v, want etcd without a source and kube-proxy with one", got)
	}
	// ファイルの中身は、画面に送らない。
	want := &uiv1.FeatureStatus{
		Feature: "build", State: "unusable", Candidate: "dbg", Description: "make", NonDefault: []string{"--x"},
		Missing: []*uiv1.MissingFact{{Fact: "file:build", Op: "contains", Value: "DBG", State: "present"}},
	}
	if f := got[1].GetFeatures(); len(f) != 1 || !proto.Equal(f[0], want) {
		t.Errorf("features of kube-proxy = %v, want %v", f, want)
	}
}

func TestDefinitions(t *testing.T) {
	stub := stubDefinitions{
		report: domain.DefinitionReport{Dir: "/defs", Kinds: []domain.DefinitionKindReport{{Kind: "delve"}}},
		reloaded: domain.DefinitionReport{
			Dir: "/defs",
			Kinds: []domain.DefinitionKindReport{{
				Kind: "delve", Files: []domain.DefinitionFile{{Path: "delve/a.yaml", SHA256: "ff"}}, Replaced: []string{"delve"},
				Errors: []domain.DefinitionError{{Kind: "delve", File: "delve/a.yaml", Field: "versions[0]", Reason: "bad"}},
			}},
			Unused: []domain.DefinitionError{{File: "x", Reason: "unknown kind"}},
		},
	}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Features.Definitions = stub }).featureClient()
	got, err := client.GetDefinitions(t.Context(), connect.NewRequest(&uiv1.GetDefinitionsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if want := (&uiv1.DefinitionReport{Dir: "/defs", Kinds: []*uiv1.DefinitionKindReport{{Kind: "delve"}}}); !proto.Equal(got.Msg.GetReport(), want) {
		t.Errorf("GetDefinitions = %v, want %v", got.Msg.GetReport(), want)
	}
	reloaded, err := client.ReloadDefinitions(t.Context(), connect.NewRequest(&uiv1.ReloadDefinitionsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	want := &uiv1.DefinitionReport{
		Dir: "/defs",
		Kinds: []*uiv1.DefinitionKindReport{{
			Kind: "delve", Files: []*uiv1.DefinitionFile{{Path: "delve/a.yaml", Sha256: "ff"}}, Replaced: []string{"delve"},
			Errors: []*uiv1.DefinitionError{{Kind: "delve", File: "delve/a.yaml", Field: "versions[0]", Reason: "bad"}},
		}},
		Unused: []*uiv1.DefinitionError{{File: "x", Reason: "unknown kind"}},
	}
	if !proto.Equal(reloaded.Msg.GetReport(), want) {
		t.Errorf("ReloadDefinitions = %v, want %v", reloaded.Msg.GetReport(), want)
	}
}

func TestFeatureServiceWithoutConfiguration(t *testing.T) {
	client := newFixture(t).featureClient()
	_, list := client.ListFeatures(t.Context(), connect.NewRequest(&uiv1.ListFeaturesRequest{}))
	_, get := client.GetDefinitions(t.Context(), connect.NewRequest(&uiv1.GetDefinitionsRequest{}))
	_, reload := client.ReloadDefinitions(t.Context(), connect.NewRequest(&uiv1.ReloadDefinitionsRequest{}))
	for name, err := range map[string]error{"ListFeatures": list, "GetDefinitions": get, "ReloadDefinitions": reload} {
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("%s = %v, want failed_precondition", name, err)
		}
	}
}

// stubSkews は、最後の起動を調べると started、これからの起動を調べると、渡された指定を planned に残して返す。
type stubSkews struct {
	started []domain.SkewResult
	planned *domain.SourcePins
}

func (s stubSkews) Started(context.Context) ([]domain.SkewResult, error) { return s.started, nil }
func (s stubSkews) Planned(_ context.Context, pins domain.SourcePins) ([]domain.SkewResult, error) {
	*s.planned = pins
	return nil, nil
}

func TestCheckVersionSkew(t *testing.T) {
	skews := stubSkews{planned: new(domain.SourcePins), started: []domain.SkewResult{{
		Component: "kube-proxy", Reference: "kube-apiserver",
		ComponentVersion: domain.ComponentVersion{Version: domain.KubeVersion{Major: 1, Minor: 32}},
		ReferenceVersion: domain.ComponentVersion{Unknown: "読めません", UnknownDetail: "unreadable"},
		State:            domain.SkewTooOld, Limit: domain.SkewLimit{MaxNewer: 1, MaxOlder: 3},
	}}}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Features.VersionSkews = skews }).featureClient()
	res, err := client.CheckVersionSkew(t.Context(), connect.NewRequest(&uiv1.CheckVersionSkewRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	want := &uiv1.VersionSkew{
		Component: "kube-proxy", Reference: "kube-apiserver", State: "too-old", MaxNewer: 1, MaxOlder: 3,
		ComponentVersion: &uiv1.ComponentVersion{Version: "1.32"}, ReferenceVersion: &uiv1.ComponentVersion{UnknownReason: "読めません", UnknownDetail: "unreadable"},
	}
	if got := res.Msg.GetResults(); len(got) != 1 || !proto.Equal(got[0], want) {
		t.Errorf("results = %v, want %v", got, want)
	}
	if res, err = client.CheckVersionSkew(t.Context(), connect.NewRequest(&uiv1.CheckVersionSkewRequest{Plan: &uiv1.StartPlan{
		Pins:          map[string]*commonv1.SourceSpec{"kubernetes": {Ref: "v1.36.0"}},
		ComponentPins: map[string]*commonv1.SourceSpec{"kube-proxy": {Ref: "v1.32.0"}},
	}})); err != nil || len(res.Msg.GetResults()) != 0 {
		t.Fatalf("plan = %v, %v, want no result", res, err)
	}
	if skews.planned.Sources["kubernetes"].Ref != "v1.36.0" || skews.planned.Components["kube-proxy"].Ref != "v1.32.0" {
		t.Errorf("planned pins = %+v", *skews.planned)
	}
	_, err = newFixture(t).featureClient().CheckVersionSkew(t.Context(), connect.NewRequest(&uiv1.CheckVersionSkewRequest{}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("without a checker: %v, want failed_precondition", err)
	}
}
