package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/versionskew"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// skewDefinition は、外から置き換えることのできる、バージョンの組み合わせの公式の範囲の定義。
var skewDefinition = registerDefinitions(versionskew.Kind())

// newSkewView は、バージョンの組み合わせを調べる SkewView を組み立てる（#841）。
func newSkewView(env Env, cluster *usecase.Cluster, catalog port.ComponentCatalog) (*usecase.SkewView, error) {
	sources, err := sourceCatalogs.Select(env, env.Use)
	if err != nil {
		return nil, err
	}
	collector, err := newFactCollector(env)
	if err != nil {
		return nil, err
	}
	policy, err := definitions.CurrentWhole(skewDefinition, env.Definitions)
	if err != nil {
		return nil, err
	}
	return usecase.NewSkewView(usecase.SkewViewConfig{Selected: cluster, Catalog: catalog, Sources: sources, Facts: collector, Policy: policy})
}
