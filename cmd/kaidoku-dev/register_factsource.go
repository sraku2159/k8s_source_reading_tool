package main

import (
	"context"
	"io/fs"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/binary"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/discovery"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/flagdoc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/probes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/source"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 使える機能を決める事実の出どころ（docs/decisions/0036-dynamic-capabilities.md の案B）。1つを選ぶのではなく、すべてを
// usecase.FactCollector に渡し、事実の種類で使い分ける。作るだけでは、ソースを読まず、バイナリを実行せず、クラスタにも接続しない。
func init() {
	factSources.Register(flagdoc.Name, func(env Env) (port.FactSource, error) {
		flags, err := flagDocSources.Select(env, env.Use)
		if err != nil {
			return nil, err
		}
		return flagdoc.New(flags)
	})
	factSources.Register(binary.Name, func(env Env) (port.FactSource, error) {
		planner, err := newBuildPlanner(env)
		if err != nil {
			return nil, err
		}
		return binary.New(func(ctx context.Context, target domain.FactTarget) (string, error) {
			plan, err := planner.Plan(ctx, target.Component, target.Source)
			return plan.Binary, err
		})
	})
	factSources.Register(source.Name, func(env Env) (port.FactSource, error) {
		planner, err := newBuildPlanner(env)
		if err != nil {
			return nil, err
		}
		current, err := definitions.CurrentWhole(goplsDefinition, env.Definitions)
		if err != nil {
			return nil, err
		}
		kubeVersions, err := definitions.CurrentWhole(kubernetesVersionDefinition, env.Definitions)
		if err != nil {
			return nil, err
		}
		read := func(tree fs.FS, key domain.FactKey) (string, bool, error) { return current().Fact(tree, key) }
		var readers []source.Reader
		for _, kind := range gopls.FactKinds() {
			readers = append(readers, source.Reader{Kind: kind, Read: read})
		}
		return source.New(locateSource(planner), kubeVersions, readers...)
	})
	factSources.Register(probes.Name, func(env Env) (port.FactSource, error) {
		catalog, err := probeCatalogs.Select(env, env.Use)
		if err != nil {
			return nil, err
		}
		return probes.New(catalog)
	})
	factSources.Register(discovery.Name, func(env Env) (port.FactSource, error) {
		return discovery.New(kubernetesConfig(env))
	})
}
