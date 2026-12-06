package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestValidateCatalog(t *testing.T) {
	cases := []struct {
		name string
		defs []domain.ComponentDefinition
		ok   bool
	}{
		{"valid", []domain.ComponentDefinition{
			{Name: "etcd"},
			{Name: "kube-apiserver", DependsOn: []domain.ComponentName{"etcd"}, Connections: []domain.Connection{{To: "etcd"}}},
		}, true},
		{"empty name", []domain.ComponentDefinition{{Name: ""}}, false},
		{"duplicated", []domain.ComponentDefinition{{Name: "a"}, {Name: "a"}}, false},
		{"undefined dependency", []domain.ComponentDefinition{{Name: "a", DependsOn: []domain.ComponentName{"b"}}}, false},
		{"undefined connection", []domain.ComponentDefinition{{Name: "a", Connections: []domain.Connection{{To: "b"}}}}, false},
		{"cycle", []domain.ComponentDefinition{
			{Name: "a", DependsOn: []domain.ComponentName{"b"}},
			{Name: "b", DependsOn: []domain.ComponentName{"a"}},
		}, false},
		{"connections may form a cycle", []domain.ComponentDefinition{
			{Name: "a", Connections: []domain.Connection{{To: "b"}}},
			{Name: "b", Connections: []domain.Connection{{To: "a"}}},
		}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := domain.ValidateCatalog(c.defs)
			if (err == nil) != c.ok {
				t.Errorf("ValidateCatalog = %v, want ok=%v", err, c.ok)
			}
		})
	}
}

func TestCleanRepoPath(t *testing.T) {
	valid := map[string]string{
		"pkg/a.go":          "pkg/a.go",
		"./pkg/a.go":        "pkg/a.go",
		"pkg/../cmd/a.go":   "cmd/a.go",
		"staging//src/x.go": "staging/src/x.go",
	}
	for in, want := range valid {
		got, err := domain.CleanRepoPath(in)
		if err != nil || got != want {
			t.Errorf("CleanRepoPath(%q) = (%q, %v), want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", ".", "..", "/etc/passwd", "../a", "a/../../b", `a\..\b`, "a\x00b"} {
		if _, err := domain.CleanRepoPath(in); !errors.Is(err, domain.ErrInvalidPath) {
			t.Errorf("CleanRepoPath(%q) error = %v, want ErrInvalidPath", in, err)
		}
	}
}

func TestTraceValidate(t *testing.T) {
	steps := []domain.Step{{ID: "a"}, {ID: "b"}}
	key := domain.CorrelationKey{Kind: domain.KeyAuditID, Value: "x"}
	cases := []struct {
		name   string
		result *domain.TraceResult
		ok     bool
	}{
		{"in progress", nil, true},
		{"valid", &domain.TraceResult{
			Links:        []domain.Link{{From: "a", To: "b", Basis: []domain.CorrelationKey{key}}},
			Merges:       []domain.MergeGroup{{Steps: []domain.StepID{"a", "b"}, Key: key}},
			Uncorrelated: []domain.StepID{"b"},
		}, true},
		{"link without basis", &domain.TraceResult{Links: []domain.Link{{From: "a", To: "b"}}}, false},
		{"link to unknown step", &domain.TraceResult{Links: []domain.Link{{From: "a", To: "z", Basis: []domain.CorrelationKey{key}}}}, false},
		{"merge of one step", &domain.TraceResult{Merges: []domain.MergeGroup{{Steps: []domain.StepID{"a"}, Key: key}}}, false},
		{"merge of unknown step", &domain.TraceResult{Merges: []domain.MergeGroup{{Steps: []domain.StepID{"a", "z"}, Key: key}}}, false},
		{"unknown uncorrelated step", &domain.TraceResult{Uncorrelated: []domain.StepID{"z"}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := domain.Trace{Steps: steps, Result: c.result}.Validate()
			if (err == nil) != c.ok {
				t.Errorf("Validate = %v, want ok=%v", err, c.ok)
			}
		})
	}
}

func TestTraceFilterAndSummary(t *testing.T) {
	start := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	tr := domain.Trace{
		ID: "t1",
		Header: domain.TraceHeader{
			Object:    domain.SubmittedObject{GVK: domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}},
			Source:    domain.ResolvedSource{Commit: "abc"},
			StartedAt: start,
		},
		Steps:  []domain.Step{{ID: "a"}},
		Result: &domain.TraceResult{FinishedAt: start.Add(time.Second)},
	}
	s := tr.Summarize()
	want := domain.TraceSummary{ID: "t1", Object: tr.Header.Object, Commit: "abc", StartedAt: start, FinishedAt: start.Add(time.Second), StepCount: 1, Finished: true}
	if s != want {
		t.Errorf("Summarize = %+v, want %+v", s, want)
	}
	cases := []struct {
		f    domain.TraceFilter
		want bool
	}{
		{domain.TraceFilter{}, true},
		{domain.TraceFilter{Kind: "Deployment"}, true},
		{domain.TraceFilter{Kind: "Pod"}, false},
		{domain.TraceFilter{Commit: "abc"}, true},
		{domain.TraceFilter{Commit: "def"}, false},
		{domain.TraceFilter{Since: start}, true},
		{domain.TraceFilter{Since: start.Add(time.Nanosecond)}, false},
	}
	for _, c := range cases {
		if got := c.f.Matches(s); got != c.want {
			t.Errorf("%+v.Matches = %v, want %v", c.f, got, c.want)
		}
	}
}

func TestAPIVersion(t *testing.T) {
	if got := (domain.GroupVersionKind{Version: "v1", Kind: "Pod"}).APIVersion(); got != "v1" {
		t.Errorf("core APIVersion = %q", got)
	}
	if got := (domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}).APIVersion(); got != "apps/v1" {
		t.Errorf("apps APIVersion = %q", got)
	}
}

func TestFeatureStageValid(t *testing.T) {
	for _, s := range []domain.FeatureStage{domain.StageAlpha, domain.StageBeta, domain.StageGA, domain.StageDeprecated} {
		if !s.Valid() {
			t.Errorf("%q is not valid", s)
		}
	}
	if domain.FeatureStage("stable").Valid() {
		t.Error(`"stable" is valid`)
	}
}
