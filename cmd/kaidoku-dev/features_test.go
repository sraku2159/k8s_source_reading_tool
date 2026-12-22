package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	kubebuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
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
	candidates, err := newFeatureCandidates(env)
	if err != nil {
		t.Fatal(err)
	}
	for _, def := range defs {
		byFeature := map[domain.Feature]domain.FeatureCandidates{}
		for _, c := range candidates(def) {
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

// 外の定義を渡すと、ビルド、Delve、定義を読む、使い方の候補は、その定義のものになる。
func TestFeatureCandidatesFollowOuterDefinitions(t *testing.T) {
	dir := writeDefinitions(t, map[string]string{
		string(kubernetesBuildDefinition.Name) + "/a.yaml": kubernetesBuildYAML,
		string(delveDefinition.Name) + "/a.yaml":           delveYAML,
		string(goplsDefinition.Name) + "/a.yaml":           goplsYAML,
		string(docsDefinitions.Name) + "/a.yaml":           docsYAML,
	})
	candidates, err := newFeatureCandidates(Env{WorkDir: t.TempDir(), Definitions: definitions.Open(dir)})
	if err != nil {
		t.Fatal(err)
	}
	got := map[domain.Feature][]string{}
	var usage string
	for _, c := range candidates(domain.ComponentDefinition{Name: "kube-proxy", Builder: kubebuilder.Name}) {
		for _, cand := range c.Candidates {
			got[c.Feature] = append(got[c.Feature], cand.ID)
			if c.Feature == domain.FeatureUsage {
				usage = cand.Value.Description
			}
		}
	}
	for f, want := range map[domain.Feature]string{domain.FeatureBuild: "a", domain.FeatureDelve: "v1.26.3", domain.FeatureDefinitions: "a"} {
		if !slices.Equal(got[f], []string{want}) {
			t.Errorf("%s candidates = %v, want only %s", f, got[f], want)
		}
	}
	if !strings.Contains(usage, " main ") {
		t.Errorf("usage = %q, want the branch of the external definition", usage)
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
		{"kube-scheduler", domain.FeatureBuild, domain.FeatureUsable, "dbg"},
		{"kube-scheduler", domain.FeatureDefinitions, domain.FeatureUsable, "workspace"},
		{"kube-scheduler", domain.FeatureUsage, domain.FeatureUsable, "website"},
		{"kube-scheduler", domain.FeatureDelve, domain.FeatureUndetermined, "v1.27.2"},
		{"kube-proxy", domain.FeatureBuild, domain.FeatureUnusable, "dbg-with-trimpath"},
		{"kube-proxy", domain.FeatureUsage, domain.FeatureUnusable, "website"},
		{"kube-apiserver", domain.FeatureBuild, domain.FeatureUndetermined, "dbg-with-trimpath"},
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
