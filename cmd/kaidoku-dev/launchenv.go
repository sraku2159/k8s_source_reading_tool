package main

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/binary"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/helpoutput"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/source"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// envFactSources は、定義の環境変数の条件に書ける事実（domain.FitEnv）の出どころ。起動オプションの出どころは、ここで
// 決めた環境変数を渡してバイナリを実行するので、入れない。
var envFactSources = []string{helpoutput.Name, binary.Name, source.Name}

// newLaunchEnviron は、起動オプションを調べるためにバイナリを実行するときに、コンポーネントを起動するときと同じ環境変数を渡す
// ための関数を返す。usecase.Cluster が起動のときに決めるのと同じ決まりで、いまの定義から決める。
func newLaunchEnviron(env Env) (func(context.Context, domain.FactTarget) ([]string, error), error) {
	catalog, err := componentCatalogs.Select(env, env.Use)
	if err != nil {
		return nil, err
	}
	sources := make([]port.FactSource, 0, len(envFactSources))
	for _, name := range envFactSources {
		s, err := factSources.Select(env, map[string]string{factSources.point: name})
		if err != nil {
			return nil, err
		}
		sources = append(sources, s)
	}
	facts, err := usecase.NewFactCollector(sources...)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, target domain.FactTarget) ([]string, error) {
		def, err := catalog.Get(ctx, target.Component)
		if err != nil {
			return nil, err
		}
		got, err := facts.Collect(ctx, target, domain.EnvFitKeys(def))
		if err != nil {
			return nil, err
		}
		return domain.FitEnv(def, got).Changes().Env, nil
	}, nil
}
