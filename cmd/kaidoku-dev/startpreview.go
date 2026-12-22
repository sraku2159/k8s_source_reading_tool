package main

import (
	"context"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newStartPreviewer は、起動の前の確認に出す見込み（#842）を返す StartPreviewer を組み立てる。
func newStartPreviewer(env Env, parts clusterParts) (*usecase.StartPreviewer, error) {
	sources, err := sourceCatalogs.Select(env, env.Use)
	if err != nil {
		return nil, err
	}
	local, err := newLocalDependency(env)
	if err != nil {
		return nil, err
	}
	return usecase.NewStartPreviewer(usecase.StartPreviewConfig{
		Cluster: parts.cluster, Catalog: parts.catalog, Sources: sources, Data: parts.runtime, LocalDependency: local,
	})
}

// localResolver は、参照先を、リモートに問い合わせずにコミットに解決する。sourcefetcher/git が満たす。
type localResolver interface {
	Local(ctx context.Context, spec domain.SourceSpec) (domain.ResolvedSource, error)
}

// fileDependencyReader は、依存の情報を、ディレクトリに取り出していないソースコードから読む。dependencyreader/kubernetes が
// 満たす。
type fileDependencyReader interface {
	ReadFiles(read func(path string) ([]byte, error), name string) (domain.DependencyVersion, error)
}

// newLocalDependency は、手元のクローンから依存の情報を読む関数（usecase.StartPreviewConfig.LocalDependency）を返す。選んだ
// 参照先の取得の実装が localResolver を満たさなければ nil を返す。
func newLocalDependency(env Env) (func(context.Context, domain.DependencyRule, domain.SourceSpec) (domain.DependencyVersion, error), error) {
	fetcher, err := sourceFetchers.Select(env, env.Use)
	if err != nil {
		return nil, err
	}
	resolver, ok := fetcher.(localResolver)
	if !ok {
		return nil, nil
	}
	browser, err := sourceBrowsers.Select(env, env.Use)
	if err != nil {
		return nil, err
	}
	readers, err := dependencyReaders.All(env)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, rule domain.DependencyRule, from domain.SourceSpec) (domain.DependencyVersion, error) {
		reader, ok := readers[rule.Reader].(fileDependencyReader)
		if !ok {
			return domain.DependencyVersion{}, fmt.Errorf("dependency reader %q cannot read a clone: %w", rule.Reader, domain.ErrNotReady)
		}
		src, err := resolver.Local(ctx, from)
		if err != nil {
			return domain.DependencyVersion{}, err
		}
		return reader.ReadFiles(func(path string) ([]byte, error) { return browser.ReadFile(ctx, src, path) }, rule.Name)
	}, nil
}
