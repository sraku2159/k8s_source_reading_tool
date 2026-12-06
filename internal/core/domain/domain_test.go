package domain_test

import (
	"errors"
	"slices"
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

func TestStartOrder(t *testing.T) {
	defs := []domain.ComponentDefinition{
		{Name: "kube-scheduler", DependsOn: []domain.ComponentName{"kube-apiserver"}},
		{Name: "kube-apiserver", DependsOn: []domain.ComponentName{"etcd"}},
		{Name: "kube-controller-manager", DependsOn: []domain.ComponentName{"kube-apiserver"}},
		{Name: "etcd"},
	}
	got, err := domain.StartOrder(defs)
	if err != nil {
		t.Fatalf("StartOrder: %v", err)
	}
	// 依存する先が前に来て、依存のない同士は定義の順に並ぶ。
	want := []domain.ComponentName{"etcd", "kube-apiserver", "kube-scheduler", "kube-controller-manager"}
	if !slices.Equal(got, want) {
		t.Errorf("StartOrder = %v, want %v", got, want)
	}

	cycle := []domain.ComponentDefinition{
		{Name: "a", DependsOn: []domain.ComponentName{"b"}},
		{Name: "b", DependsOn: []domain.ComponentName{"a"}},
	}
	if _, err := domain.StartOrder(cycle); err == nil {
		t.Error("StartOrder accepted a dependency cycle")
	}
}

func TestToolInstallCommand(t *testing.T) {
	got := domain.Tool{Name: "aqua:etcd-io/etcd", Version: "v3.6.5"}.InstallCommand()
	want := []string{"mise", "install", "aqua:etcd-io/etcd@v3.6.5"}
	if !slices.Equal(got.Args, want) {
		t.Errorf("InstallCommand().Args = %q, want %q", got.Args, want)
	}
}

func TestParseGoVersion(t *testing.T) {
	goMod := "module k8s.io/kubernetes\n\ngo 1.26.0\n"
	cases := []struct {
		name        string
		goVersion   string
		goMod       string
		want        string
		shouldError bool
	}{
		{name: ".go-version wins", goVersion: "1.26.2\n", goMod: goMod, want: "1.26.2"},
		{name: "go.mod go line", goMod: goMod, want: "1.26.0"},
		{name: "go.mod toolchain line", goMod: goMod + "\ntoolchain go1.26.3\n", want: "1.26.3"},
		{name: "release candidate", goVersion: "1.27rc1", want: "1.27rc1"},
		{name: "nothing", goMod: "module x\n", shouldError: true},
		{name: "option injection", goVersion: "--help", shouldError: true},
		{name: "spaces", goVersion: "1.26 && rm", shouldError: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := domain.ParseGoVersion([]byte(c.goVersion), []byte(c.goMod))
			if c.shouldError {
				if err == nil {
					t.Errorf("ParseGoVersion = %q, want an error", got)
				}
				return
			}
			if err != nil || got != c.want {
				t.Errorf("ParseGoVersion = %q, %v, want %q", got, err, c.want)
			}
		})
	}
}
