package main

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/binary"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/discovery"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/flagdoc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 使える機能を決める事実の出どころ（docs/decisions/0036-dynamic-capabilities.md の案B）。1つを選ぶのではなく、すべてを
// usecase.FactCollector に渡し、事実の種類で使い分ける。作るだけでは、バイナリを実行せず、クラスタにも接続しない。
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
	factSources.Register(discovery.Name, func(env Env) (port.FactSource, error) {
		return discovery.New(kubernetesConfig(env))
	})
}
