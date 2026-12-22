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
	res, err := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Features = list }).featureClient().ListFeatures(t.Context(), connect.NewRequest(&uiv1.ListFeaturesRequest{}))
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
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Definitions = stub }).featureClient()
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
