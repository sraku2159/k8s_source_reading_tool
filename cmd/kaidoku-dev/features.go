package main

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docsformat"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	kubetypes "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objecttypesource/kubernetes"
	probebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 使える機能の一覧（docs/decisions/0036-dynamic-capabilities.md の「画面に出す一覧」、#844）の組み立て。

// currentCandidates は、いまの定義から作った、1つの機能の使い方の候補を返す。
type currentCandidates func() []domain.Candidate[domain.FeatureUse]

// candidatesOf は、種類 k のいまの定義から、candidates で候補を作る関数を返す。
func candidatesOf[T any](env Env, k definitions.Kind[T], candidates func(T) []domain.Candidate[domain.FeatureUse]) (currentCandidates, error) {
	current, err := definitions.CurrentWhole(k, env.Definitions)
	if err != nil {
		return nil, err
	}
	return func() []domain.Candidate[domain.FeatureUse] { return candidates(current()) }, nil
}

// buildCandidates は、ビルドの方法の名前（domain.ComponentDefinition.Builder）から、そのビルドの候補の作り方へ。
var buildCandidates = map[string]func(Env) (currentCandidates, error){}

// registerBuildCandidates は、ビルドの方法 name の候補を、定義 k から candidates で作るように登録する。ビルドの方法の登録の
// ファイル（register_builder_<名前>.go）で呼ぶ。名前が重なったら、組み込みの間違いなので panic する。
func registerBuildCandidates[T any](name string, k definitions.Kind[T], candidates func(T) []domain.Candidate[domain.FeatureUse]) {
	if _, dup := buildCandidates[name]; dup {
		panic(fmt.Sprintf("build candidates of %q are registered twice", name))
	}
	buildCandidates[name] = func(env Env) (currentCandidates, error) { return candidatesOf(env, k, candidates) }
}

// newFeatureAPI は、使える機能、外の定義、バージョンの組み合わせの設定を組み立てる（docs/decisions/0036-dynamic-capabilities.md）。
func newFeatureAPI(env Env, parts clusterParts, log *slog.Logger) (httpapi.FeatureConfig, error) {
	list, err := newFeatureView(env, parts.cluster, parts.catalog)
	if err != nil {
		return httpapi.FeatureConfig{}, err
	}
	skews, err := newSkewView(env, parts.cluster, parts.catalog)
	if err != nil {
		return httpapi.FeatureConfig{}, err
	}
	return httpapi.FeatureConfig{List: list, Definitions: definitionControl{store: env.Definitions, log: log}, VersionSkews: skews}, nil
}

// newFeatureView は、登録されたすべての事実の出どころと、機能ごとの表から、使える機能の一覧を組み立てる。
func newFeatureView(env Env, sources usecase.SelectedSourceLister, catalog port.ComponentCatalog) (*usecase.FeatureView, error) {
	collector, err := newFactCollector(env)
	if err != nil {
		return nil, err
	}
	candidates, err := newFeatureCandidates(env)
	if err != nil {
		return nil, err
	}
	return usecase.NewFeatureView(usecase.FeatureViewConfig{Sources: sources, Catalog: catalog, Facts: collector, Candidates: candidates})
}

// newFactCollector は、登録されたすべての出どころから事実を集める FactCollector を組み立てる。
func newFactCollector(env Env) (*usecase.FactCollector, error) {
	facts, err := factSources.All(env)
	if err != nil {
		return nil, err
	}
	return usecase.NewFactCollector(slices.Collect(maps.Values(facts))...)
}

// newFeatureCandidates は、コンポーネントの定義から、機能ごとの使い方の候補を返す関数を作る。返す関数は、呼ぶたびに
// いまの定義（env の外の定義を重ねたもの）で答える。
func newFeatureCandidates(env Env) (func(domain.ComponentDefinition) []domain.FeatureCandidates, error) {
	builds := make(map[string]currentCandidates, len(buildCandidates))
	for name, of := range buildCandidates {
		c, err := of(env)
		if err != nil {
			return nil, err
		}
		builds[name] = c
	}
	delves, err := candidatesOf(env, delveDefinition, delve.Definition.FeatureCandidates)
	if err != nil {
		return nil, err
	}
	readings, err := candidatesOf(env, goplsDefinition, gopls.Definition.FeatureCandidates)
	if err != nil {
		return nil, err
	}
	docs, err := definitions.CurrentWhole(docsDefinitions, env.Definitions)
	if err != nil {
		return nil, err
	}
	catalog, err := probeCatalogs.Select(env, env.Use)
	if err != nil {
		return nil, err
	}
	return func(def domain.ComponentDefinition) []domain.FeatureCandidates {
		// 参照先を決めずに引くので、ソースは読まない。定義の式が読むものを知るためだけに使う。引けなければ、置けたかだけで決める。
		probes, _ := catalog.ProbesFor(context.Background(), def.Name, domain.ResolvedSource{})
		build := domain.FeatureCandidates{Feature: domain.FeatureBuild}
		if candidates, ok := builds[def.Builder]; ok {
			build.Candidates = candidates()
		}
		return []domain.FeatureCandidates{
			build,
			process.StartCandidates(def),
			process.ReadyCandidates(def),
			probebuiltin.FeatureCandidates(probes),
			{Feature: domain.FeatureDelve, Candidates: delves()},
			{Feature: domain.FeatureDefinitions, Candidates: readings()},
			docsformat.FeatureCandidates(docs()),
			kubetypes.FeatureCandidates(def.Name, usecase.KindComponent),
		}
	}, nil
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
