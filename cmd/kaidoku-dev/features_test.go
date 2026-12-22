package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

type chosenSources []usecase.ComponentSource

func (s chosenSources) SelectedSources() []usecase.ComponentSource { return s }
func (s chosenSources) Sources() []usecase.ComponentSource         { return nil }

// 組み込みのコンポーネントのどれにも、すべての機能の候補があり、候補の形が正しい。
func TestFeatureCandidatesOfBuiltinComponents(t *testing.T) {
	env := Env{WorkDir: t.TempDir()}
	catalog, err := componentCatalogs.Select(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	defs, err := catalog.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, def := range defs {
		byFeature := map[domain.Feature]domain.FeatureCandidates{}
		for _, c := range featureCandidates(def) {
			byFeature[c.Feature] = c
			if err := domain.ValidateCandidates(c.Candidates); err != nil {
				t.Errorf("%s %s: %v", def.Name, c.Feature, err)
			}
		}
		for _, f := range domain.Features() {
			if c := byFeature[f]; !c.NotApplicable && len(c.Candidates) == 0 {
				t.Errorf("%s has no candidates for %s", def.Name, f)
			}
		}
	}
}

// 取り出したソースだけがある（ビルドできなかった）ときも、ソースで決まる機能の可否と理由が出る。
func TestFeatureViewOfAnUnbuiltSource(t *testing.T) {
	const newer, older = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	workDir := t.TempDir()
	write := func(commit, name, body string) {
		t.Helper()
		p := filepath.Join(workDir, "source", "kubernetes", commit, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(newer, "hack/lib/golang.sh", `if [[ "${DBG:-}" == 1 ]]; then`)
	write(newer, "go.work", "go 1.26\n")
	write(newer, "vendor/modules.txt", "")
	write(newer, "CHANGELOG/CHANGELOG-1.36.md", "")
	write(older, "hack/lib/golang.sh", "readonly KUBE_GO_PACKAGE=k8s.io/kubernetes\n")

	env := Env{WorkDir: workDir}
	catalog, err := componentCatalogs.Select(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	source := func(component domain.ComponentName, commit string) usecase.ComponentSource {
		return usecase.ComponentSource{Component: component, Source: domain.PreparedSource{Name: "kubernetes", Build: domain.BuildSource{Resolved: domain.ResolvedSource{Commit: commit}}}}
	}
	view, err := newFeatureView(env, chosenSources{source("kube-scheduler", newer), source("kube-proxy", older)}, catalog)
	if err != nil {
		t.Fatal(err)
	}
	list, err := view.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[domain.ComponentName]map[domain.Feature]domain.FeatureStatus{}
	for _, c := range list {
		got[c.Component] = map[domain.Feature]domain.FeatureStatus{}
		for _, f := range c.Features {
			got[c.Component][f.Feature] = f
		}
	}
	for _, tc := range []struct {
		component domain.ComponentName
		feature   domain.Feature
		state     domain.FeatureState
		candidate string
	}{
		{"kube-scheduler", domain.FeatureBuild, domain.FeatureUsable, "make 'DBG=1'"},
		{"kube-scheduler", domain.FeatureDefinitions, domain.FeatureUsable, "workspace"},
		{"kube-scheduler", domain.FeatureUsage, domain.FeatureUsable, "website"},
		{"kube-scheduler", domain.FeatureDelve, domain.FeatureUndetermined, "v1.27.2"},
		{"kube-proxy", domain.FeatureBuild, domain.FeatureUnusable, "make 'DBG=1' 'GOGCFLAGS=-trimpath='"},
		{"kube-proxy", domain.FeatureUsage, domain.FeatureUnusable, "website"},
		{"kube-apiserver", domain.FeatureBuild, domain.FeatureUndetermined, "make 'DBG=1' 'GOGCFLAGS=-trimpath='"},
	} {
		f := got[tc.component][tc.feature]
		if f.State != tc.state || f.Candidate != tc.candidate {
			t.Errorf("%s %s = %s %q (missing %v), want %s %q", tc.component, tc.feature, f.State, f.Candidate, f.Missing, tc.state, tc.candidate)
		}
		if f.State != domain.FeatureUsable && len(f.Missing) == 0 {
			t.Errorf("%s %s is %s without a reason", tc.component, tc.feature, f.State)
		}
	}
}
