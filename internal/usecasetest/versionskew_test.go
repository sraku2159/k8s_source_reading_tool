package usecasetest_test

import (
	"errors"
	"testing"

	componentfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	factfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/fake"
	sourcefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/versionskew"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newSkewView は、kube-apiserver、kube-scheduler、kube-proxy、etcd のクラスタの SkewView を作る。
func newSkewView(t *testing.T, selected []usecase.ComponentSource, facts *factfake.Source) *usecase.SkewView {
	t.Helper()
	var defs []domain.ComponentDefinition
	for _, name := range []domain.ComponentName{"kube-apiserver", "kube-scheduler", "kube-proxy"} {
		defs = append(defs, domain.ComponentDefinition{Name: name, Source: "kubernetes"})
	}
	catalog, err := componentfake.New(append(defs, domain.ComponentDefinition{Name: "etcd", Source: "etcd"})...)
	if err != nil {
		t.Fatal(err)
	}
	collector, err := usecase.NewFactCollector(facts)
	if err != nil {
		t.Fatal(err)
	}
	sources, err := sourcefake.New(
		domain.SourceDefinition{Name: "kubernetes", Default: domain.SourceSpec{Location: "k8s", Ref: "v1.36.0"}},
		domain.SourceDefinition{Name: "etcd", Follow: &domain.DependencyRule{From: "kubernetes", Reader: "kubernetes", Name: "etcd", Location: "etcd"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	view, err := usecase.NewSkewView(usecase.SkewViewConfig{
		Selected: selectedSources{selected: selected}, Catalog: catalog, Facts: collector, Policy: versionskew.Builtin,
		Sources: sources,
	})
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func selectedAt(name domain.ComponentName, ref, commit string) usecase.ComponentSource {
	spec := domain.SourceSpec{Location: "k8s", Ref: ref}
	return usecase.ComponentSource{Component: name, Source: domain.PreparedSource{
		Name: "kubernetes", Build: domain.BuildSource{Resolved: domain.ResolvedSource{Spec: spec, Commit: commit}},
	}}
}

// checkSkews は、結果の状態と、分からない理由が付いているかを確かめる。
func checkSkews(t *testing.T, got []domain.SkewResult, want map[domain.ComponentName]domain.SkewState) {
	t.Helper()
	states := map[domain.ComponentName]domain.SkewState{}
	for _, r := range got {
		states[r.Component] = r.State
		unknown := r.ComponentVersion.Unknown != "" || r.ReferenceVersion.Unknown != ""
		if r.Reference != "kube-apiserver" || r.State == domain.SkewUnknown && !unknown {
			t.Errorf("result = %+v, want the reference kube-apiserver and a reason when unknown", r)
		}
	}
	if len(got) != len(want) {
		t.Errorf("results = %+v, want %v", got, want)
	}
	for name, state := range want {
		if states[name] != state {
			t.Errorf("%s = %q, want %q", name, states[name], state)
		}
	}
}

func TestSkewOfStartedCluster(t *testing.T) {
	facts := factfake.New(domain.FactKube)
	facts.Set("kube-scheduler", domain.FactKubeVersion, "1.34")
	view := newSkewView(t, []usecase.ComponentSource{
		selectedAt("etcd", "v3.6.8", "e"), selectedAt("kube-apiserver", "v1.36.0", "a"),
		// ブランチは、取り出したソースから読む。
		selectedAt("kube-scheduler", "release-1.34", "b"),
		// ソースからも読めない。
		selectedAt("kube-proxy", "master", "c"),
	}, facts)
	got, err := view.Started(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	checkSkews(t, got, map[domain.ComponentName]domain.SkewState{"kube-scheduler": domain.SkewTooOld, "kube-proxy": domain.SkewUnknown})

	// 読めなくても、同じコミットなら同じバージョン。
	facts.Fail(errors.New("no such directory"))
	view = newSkewView(t, []usecase.ComponentSource{selectedAt("kube-apiserver", "master", "c"), selectedAt("kube-proxy", "master", "c")}, facts)
	if got, err = view.Started(testContext(t)); err != nil {
		t.Fatal(err)
	}
	checkSkews(t, got, map[domain.ComponentName]domain.SkewState{"kube-proxy": domain.SkewWithin})

	if got, err = newSkewView(t, nil, facts).Started(testContext(t)); err != nil || len(got) != 0 {
		t.Errorf("Started before the first start = %+v, %v, want none", got, err)
	}
}

func TestSkewOfPlannedStart(t *testing.T) {
	facts := factfake.New(domain.FactKube)
	facts.Set("kube-scheduler", domain.FactKubeVersion, "1.35")
	view := newSkewView(t, []usecase.ComponentSource{selectedAt("kube-scheduler", "release-1.35", "b")}, facts)
	const within, tooNew, tooOld, unknown = domain.SkewWithin, domain.SkewTooNew, domain.SkewTooOld, domain.SkewUnknown
	for name, tt := range map[string]struct {
		whole      string
		components map[domain.ComponentName]string
		want       []domain.SkewState // kube-scheduler、kube-proxy の順。
	}{
		"defaults":                         {want: []domain.SkewState{within, within}},
		"one component":                    {components: map[domain.ComponentName]string{"kube-scheduler": "v1.37.0"}, want: []domain.SkewState{tooNew, within}},
		"whole version":                    {whole: "v1.30.0", components: map[domain.ComponentName]string{"kube-apiserver": "v1.35.0"}, want: []domain.SkewState{tooOld, tooOld}},
		"branch read in the last start":    {components: map[domain.ComponentName]string{"kube-scheduler": "release-1.35"}, want: []domain.SkewState{within, within}},
		"branch not fetched yet":           {components: map[domain.ComponentName]string{"kube-scheduler": "release-1.34"}, want: []domain.SkewState{unknown, within}},
		"the same branch for the whole":    {whole: "master", want: []domain.SkewState{within, within}},
		"a tag against an unknown version": {whole: "master", components: map[domain.ComponentName]string{"kube-proxy": "v1.36.0"}, want: []domain.SkewState{within, unknown}},
	} {
		t.Run(name, func(t *testing.T) {
			pins := domain.SourcePins{Components: map[domain.ComponentName]domain.SourceSpec{}}
			if tt.whole != "" {
				pins.Sources = map[domain.SourceName]domain.SourceSpec{"kubernetes": {Ref: tt.whole}}
			}
			for c, ref := range tt.components {
				pins.Components[c] = domain.SourceSpec{Ref: ref}
			}
			got, err := view.Planned(testContext(t), pins)
			if err != nil {
				t.Fatal(err)
			}
			checkSkews(t, got, map[domain.ComponentName]domain.SkewState{"kube-scheduler": tt.want[0], "kube-proxy": tt.want[1]})
		})
	}
}

func TestNewSkewViewErrors(t *testing.T) {
	if _, err := usecase.NewSkewView(usecase.SkewViewConfig{}); err == nil {
		t.Error("NewSkewView without inputs succeeded")
	}
	collector, err := usecase.NewFactCollector()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := componentfake.New()
	if err != nil {
		t.Fatal(err)
	}
	sources, err := sourcefake.New()
	if err != nil {
		t.Fatal(err)
	}
	_, err = usecase.NewSkewView(usecase.SkewViewConfig{
		Selected: selectedSources{}, Catalog: catalog, Sources: sources, Facts: collector,
		Policy: func() domain.SkewPolicy { return nil },
	})
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("NewSkewView with an empty policy = %v, want ErrInvalidArgument", err)
	}
}
