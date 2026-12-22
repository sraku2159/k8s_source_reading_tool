package main

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docsformat"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 使える機能の一覧（docs/decisions/0036-dynamic-capabilities.md の「画面に出す一覧」、#844）の組み立て。

// buildCandidates は、ビルドの方法の名前（domain.ComponentDefinition.Builder）から、そのビルドの候補を返す関数へ。
var buildCandidates = map[string]func() []domain.Candidate[domain.FeatureUse]{}

// registerBuildCandidates は、ビルドの方法 name の候補を登録する。ビルドの方法の登録のファイル（register_builder_<名前>.go）で
// 呼ぶ。名前が重なったら、組み込みの間違いなので panic する。
func registerBuildCandidates(name string, candidates func() []domain.Candidate[domain.FeatureUse]) {
	if _, dup := buildCandidates[name]; dup {
		panic(fmt.Sprintf("build candidates of %q are registered twice", name))
	}
	buildCandidates[name] = candidates
}

// newFeatureView は、登録されたすべての事実の出どころと、機能ごとの表から、使える機能の一覧を組み立てる。
func newFeatureView(env Env, sources usecase.SelectedSourceLister, catalog port.ComponentCatalog) (*usecase.FeatureView, error) {
	facts, err := factSources.All(env)
	if err != nil {
		return nil, err
	}
	collector, err := usecase.NewFactCollector(slices.Collect(maps.Values(facts))...)
	if err != nil {
		return nil, err
	}
	return usecase.NewFeatureView(usecase.FeatureViewConfig{Sources: sources, Catalog: catalog, Facts: collector, Candidates: featureCandidates})
}

// featureCandidates は、コンポーネント def の、機能ごとの使い方の候補を返す。
func featureCandidates(def domain.ComponentDefinition) []domain.FeatureCandidates {
	build := domain.FeatureCandidates{Feature: domain.FeatureBuild}
	if candidates, ok := buildCandidates[def.Builder]; ok {
		build.Candidates = candidates()
	}
	return []domain.FeatureCandidates{
		build,
		usecase.StartCandidates(def),
		usecase.ReadyCandidates(def),
		usecase.ProbeCandidates(),
		{Feature: domain.FeatureDelve, Candidates: delve.FeatureCandidates()},
		{Feature: domain.FeatureDefinitions, Candidates: gopls.Builtin().FeatureCandidates()},
		usecase.UsageCandidates(docsformat.Builtin().Branches),
		usecase.SubmitCandidates(def.Name),
	}
}

// locateSource は、target のソースを取り出したディレクトリを返す（source.Locate）。
func locateSource(p buildPlanner) func(context.Context, domain.FactTarget) (string, error) {
	return func(ctx context.Context, target domain.FactTarget) (string, error) {
		def, err := p.catalog.Get(ctx, target.Component)
		if err != nil {
			return "", err
		}
		dir, err := p.sourceDir(def.Source, target.Source)
		if err != nil {
			return "", fmt.Errorf("source of %s: %w", target.Component, err)
		}
		return dir, nil
	}
}
