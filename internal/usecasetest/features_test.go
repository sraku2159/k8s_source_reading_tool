package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	componentfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	factfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

type selectedSources struct{ selected, built []usecase.ComponentSource }

func (s selectedSources) SelectedSources() []usecase.ComponentSource { return s.selected }
func (s selectedSources) Sources() []usecase.ComponentSource         { return s.built }

// 定義の候補と、集めた事実だけで、コンポーネントごとの一覧が決まる。
func TestFeatureView(t *testing.T) {
	apiserver := domain.ComponentDefinition{Name: usecase.KindComponent, Source: "kubernetes", Args: []string{"--secure-port=6443", "--v=2", "--v=3", "positional"},
		ReadyURL: "https://127.0.0.1:6443/readyz", ReadyFallbackURLs: []string{"https://127.0.0.1:6443/healthz"}}
	proxy := domain.ComponentDefinition{Name: "kube-proxy", Source: "kubernetes", Args: []string{"--v=2"}}
	idle := domain.ComponentDefinition{Name: "etcd", Source: "etcd", ReadyURL: "http://127.0.0.1:2379/health"}
	catalog, err := componentfake.New(apiserver, proxy, idle)
	if err != nil {
		t.Fatal(err)
	}
	facts := factfake.New(domain.FactFlag, domain.FactGo, domain.FactProbes, domain.FactKube, domain.FactDWARFField)
	const parentGoid = domain.FactKey("dwarf-field:runtime.g#parentGoid")
	probesOf := map[domain.ComponentName][]domain.Probe{
		apiserver.Name: {{ID: "a", Extract: []domain.Extraction{{Name: "parent", Expr: "runtime.curg.parentGoid"}}}},
	}
	facts.Set(apiserver.Name, domain.FactGoVersion, "go1.26.2")
	facts.Set(apiserver.Name, "flag:--secure-port", "")
	facts.Set(apiserver.Name, "flag:--v", "")
	facts.Set(apiserver.Name, domain.FactKubeVersion, "1.36")
	facts.Set(apiserver.Name, domain.FactProbesPlaced, "a b")
	facts.Set(apiserver.Name, domain.FactProbesUnplaced, "c")
	facts.Set(proxy.Name, domain.FactGoVersion, "go1.26.2")
	api := factfake.New(domain.FactAPI, domain.FactOpenAPI)
	api.Fail(errors.New("connection refused"))
	collector, err := usecase.NewFactCollector(facts, api)
	if err != nil {
		t.Fatal(err)
	}
	source := domain.PreparedSource{Name: "kubernetes", Build: domain.BuildSource{Resolved: domain.ResolvedSource{Commit: "c1"}}}
	sources := []usecase.ComponentSource{{Component: apiserver.Name, Source: source}, {Component: proxy.Name, Source: source}}
	view, err := usecase.NewFeatureView(usecase.FeatureViewConfig{
		Sources: selectedSources{selected: sources, built: sources},
		Catalog: catalog, Facts: collector,
		Candidates: func(def domain.ComponentDefinition) []domain.FeatureCandidates {
			// 並びは一覧の順と違ってよい。ビルドなどの候補は、ここでは渡さない。
			return []domain.FeatureCandidates{usecase.SubmitCandidates(def.Name), usecase.UsageCandidates(domain.DocsFormat{Branches: []string{"release-{version}", "main"}}),
				usecase.ProbeCandidates(probesOf[def.Name]), usecase.ReadyCandidates(def), usecase.StartCandidates(def)}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := view.List(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	const (
		usable, unusable, unknown, none = domain.FeatureUsable, domain.FeatureUnusable, domain.FeatureUndetermined, domain.FeatureNotApplicable
	)
	want := map[domain.ComponentName][]domain.FeatureState{
		// build、start、ready、probes、delve、definitions、usage、submit の順。
		apiserver.Name: {unknown, usable, usable, usable, unknown, unknown, usable, unknown},
		// --v が --help にない。置けた箇所も、Kubernetes のバージョンもない。
		proxy.Name: {unknown, unknown, none, unusable, unknown, unknown, unusable, none},
		// まだ起動していない。
		idle.Name: {unknown, unknown, unknown, unknown, unknown, unknown, unknown, none},
	}
	if len(got) != len(want) {
		t.Fatalf("List returned %d components, want %d", len(got), len(want))
	}
	for _, c := range got {
		var features []domain.Feature
		for i, f := range c.Features {
			features = append(features, f.Feature)
			if f.State != want[c.Component][i] {
				t.Errorf("%s %s = %s %v, want %s", c.Component, f.Feature, f.State, f.Missing, want[c.Component][i])
			}
		}
		if !slices.Equal(features, domain.Features()) {
			t.Errorf("%s has features %q, want all of them in order", c.Component, features)
		}
	}
	probes := got[0].Features[3]
	if len(probes.Missing) != 2 || probes.Missing[0].Actual != "c" || probes.Missing[1].Condition.Fact != parentGoid || probes.Missing[1].State != domain.FactAbsent {
		t.Errorf("probes miss %v, want the unplaced probe c and %s, which the binary does not have", probes.Missing, parentGoid)
	}
	if submit := got[0].Features[7]; len(submit.Missing) != 2 || submit.Missing[0].Reason() == "" || submit.Missing[0].State != domain.FactUnknown {
		t.Errorf("submit misses %v, want the unknown api:v1 and openapi:v3 with the reason", submit.Missing)
	}
	if got[0].Source.Build.Resolved.Commit != "c1" || got[2].Source.Name != "" {
		t.Errorf("sources = %+v and %+v, want the selected one and none", got[0].Source, got[2].Source)
	}

	canceled, cancel := context.WithCancel(testContext(t))
	cancel()
	if _, err := view.List(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("List with a canceled context = %v, want context.Canceled", err)
	}
	if _, err := usecase.NewFeatureView(usecase.FeatureViewConfig{}); err == nil {
		t.Error("NewFeatureView accepted an empty config")
	}
}

// 送信は、discovery と、テンプレートと項目の説明を作る OpenAPI の文書があるときだけ「使える」にする。文書は v3 を先に使う。
func TestSubmitCandidates(t *testing.T) {
	c := usecase.SubmitCandidates(usecase.KindComponent)
	for name, tc := range map[string]struct {
		present, absent []domain.FactKey
		candidate       string
		state           domain.FeatureState
	}{
		"v1.36":            {[]domain.FactKey{"api:v1", "openapi:v3", "openapi:v2"}, nil, "openapi-v3", domain.FeatureUsable},
		"v1.20":            {[]domain.FactKey{"api:v1", "openapi:v2"}, []domain.FactKey{"openapi:v3"}, "openapi-v2", domain.FeatureUsable},
		"v1.9":             {[]domain.FactKey{"api:v1", "openapi:swagger.json"}, []domain.FactKey{"openapi:v3", "openapi:v2"}, "swagger-json", domain.FeatureUsable},
		"no document":      {[]domain.FactKey{"api:v1"}, []domain.FactKey{"openapi:v3", "openapi:v2", "openapi:swagger.json"}, "openapi-v3", domain.FeatureUnusable},
		"no discovery":     {[]domain.FactKey{"openapi:v2"}, []domain.FactKey{"api:v1", "openapi:v3", "openapi:swagger.json"}, "openapi-v2", domain.FeatureUnusable},
		"nothing was read": {nil, nil, "openapi-v3", domain.FeatureUndetermined},
	} {
		t.Run(name, func(t *testing.T) {
			var facts domain.Facts
			for _, k := range tc.present {
				facts.Set(k, "")
			}
			for _, k := range tc.absent {
				facts.SetAbsent(k)
			}
			if got := c.Decide(facts); got.State != tc.state || got.Candidate != tc.candidate {
				t.Errorf("Decide = %s with %q (missing %v), want %s with %q", got.State, got.Candidate, got.Missing, tc.state, tc.candidate)
			}
		})
	}
}

// 選んだ参照先をビルドできず、前のクラスタが動いているとき、前のクラスタの API の答えを、選んだ参照先のものにしない。
func TestFeatureViewIgnoresTheClusterOfAnotherSource(t *testing.T) {
	apiserver := domain.ComponentDefinition{Name: usecase.KindComponent, Source: "kubernetes"}
	catalog, err := componentfake.New(apiserver)
	if err != nil {
		t.Fatal(err)
	}
	api := factfake.New(domain.FactAPI, domain.FactOpenAPI)
	api.Set(apiserver.Name, "api:v1", "pods")
	api.Set(apiserver.Name, "openapi:v3", "")
	collector, err := usecase.NewFactCollector(api)
	if err != nil {
		t.Fatal(err)
	}
	at := func(commit string) []usecase.ComponentSource {
		return []usecase.ComponentSource{{Component: apiserver.Name, Source: domain.PreparedSource{Build: domain.BuildSource{Resolved: domain.ResolvedSource{Commit: commit}}}}}
	}
	for built, want := range map[string]domain.FeatureState{"new": domain.FeatureUsable, "old": domain.FeatureUndetermined} {
		view, err := usecase.NewFeatureView(usecase.FeatureViewConfig{Sources: selectedSources{selected: at("new"), built: at(built)}, Catalog: catalog, Facts: collector,
			Candidates: func(def domain.ComponentDefinition) []domain.FeatureCandidates {
				return []domain.FeatureCandidates{usecase.SubmitCandidates(def.Name)}
			}})
		if err != nil {
			t.Fatal(err)
		}
		list, err := view.List(testContext(t))
		if err != nil {
			t.Fatal(err)
		}
		if got := list[0].Features[7]; got.State != want {
			t.Errorf("submit with the cluster built from %q = %s %v, want %s", built, got.State, got.Missing, want)
		}
	}
}

// TestReadyCandidates は、--secure-port のないバージョンでも、別のポートの予備の URL があれば準備を確かめられるとすることと、
// 起動オプションを調べられなければ、どちらとも決めないことを確かめる。
func TestReadyCandidates(t *testing.T) {
	const ready, plain = "https://127.0.0.1:10257/healthz", "http://127.0.0.1:10252/healthz"
	def := domain.ComponentDefinition{Name: "kube-controller-manager", Args: []string{"--secure-port=10257"}, ReadyURL: ready}
	facts := func(set func(*domain.Facts)) domain.Facts {
		var f domain.Facts
		f.Set(domain.FactGoVersion, "go1.8.7")
		set(&f)
		return f
	}
	has := facts(func(f *domain.Facts) { f.Set("flag:--secure-port", "") })
	lacks := facts(func(f *domain.Facts) { f.SetAbsent("flag:--secure-port") })
	unknown := facts(func(f *domain.Facts) { f.SetUnknown("flag:--secure-port", "the binary does not run") })
	for name, c := range map[string]struct {
		fallbacks []string
		facts     domain.Facts
		want      string
	}{
		"new version":                    {[]string{plain}, has, "http-get"},
		"old version":                    {[]string{plain}, lacks, "http-get-other-port"},
		"old version, only another path": {[]string{"https://127.0.0.1:10257/livez"}, lacks, ""},
		"unreadable help":                {[]string{plain}, unknown, ""},
	} {
		t.Run(name, func(t *testing.T) {
			d := def
			d.ReadyFallbackURLs = c.fallbacks
			got := ""
			if s := domain.SelectCandidate(usecase.ReadyCandidates(d).Candidates, c.facts); s.Chosen != nil {
				got = s.Chosen.ID
			}
			if got != c.want {
				t.Errorf("chose %q, want %q", got, c.want)
			}
		})
	}
}
