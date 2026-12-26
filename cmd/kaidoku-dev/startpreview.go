package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newStartPreviewer は、起動の前の確認に出す見込み（#842）を返す StartPreviewer を組み立てる。
func newStartPreviewer(env Env, parts clusterParts) (*usecase.StartPreviewer, error) {
	sources, err := sourceCatalogs.Select(env, env.Use)
	if err != nil {
		return nil, err
	}
	read, err := newLocalReader(env)
	if err != nil {
		return nil, err
	}
	cfg := usecase.StartPreviewConfig{Cluster: parts.cluster, Catalog: parts.catalog, Sources: sources, Data: parts.runtime}
	if read != nil {
		if cfg.LocalDependency, err = newLocalDependency(env, read); err != nil {
			return nil, err
		}
		if cfg.LocalGo, err = newLocalGo(env, read); err != nil {
			return nil, err
		}
	}
	return usecase.NewStartPreviewer(cfg)
}

// localResolver は、参照先を、リモートに問い合わせずにコミットに解決する。sourcefetcher/git が満たす。
type localResolver interface {
	Local(ctx context.Context, spec domain.SourceSpec) (domain.ResolvedSource, error)
}

// localReader は、参照先 spec のファイルを手元のクローンから読む関数を返す。クローンになければエラーを返す。読む関数は、ない
// ファイルに domain.ErrNotFound を返す。
type localReader func(ctx context.Context, spec domain.SourceSpec) (func(path string) ([]byte, error), error)

// newLocalReader は、env で選んだ実装の localReader を返す。参照先の取得の実装が localResolver を満たさなければ nil を返す。
func newLocalReader(env Env) (localReader, error) {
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
	return func(ctx context.Context, spec domain.SourceSpec) (func(string) ([]byte, error), error) {
		src, err := resolver.Local(ctx, spec)
		if err != nil {
			return nil, err
		}
		return func(path string) ([]byte, error) { return browser.ReadFile(ctx, src, path) }, nil
	}, nil
}

// fileDependencyReader は、依存の情報を、ディレクトリに取り出していないソースコードから読む。dependencyreader/kubernetes が
// 満たす。
type fileDependencyReader interface {
	ReadFiles(read func(path string) ([]byte, error), name string) (domain.DependencyVersion, error)
}

// newLocalDependency は、read で依存の情報を読む関数（usecase.StartPreviewConfig.LocalDependency）を返す。
func newLocalDependency(env Env, read localReader) (func(context.Context, domain.DependencyRule, domain.SourceSpec) (domain.DependencyVersion, error), error) {
	readers, err := dependencyReaders.All(env)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, rule domain.DependencyRule, from domain.SourceSpec) (domain.DependencyVersion, error) {
		reader, ok := readers[rule.Reader].(fileDependencyReader)
		if !ok {
			return domain.DependencyVersion{}, fmt.Errorf("dependency reader %q cannot read a clone: %w", rule.Reader, domain.ErrNotReady)
		}
		readFile, err := read(ctx, from)
		if err != nil {
			return domain.DependencyVersion{}, err
		}
		return reader.ReadFiles(readFile, rule.Name)
	}, nil
}

// newLocalGo は、read で、参照先のビルドに使う Go を決める関数（usecase.StartPreviewConfig.LocalGo）を返す。
func newLocalGo(env Env, read localReader) (func(context.Context, domain.SourceSpec) (domain.GoChoice, error), error) {
	rules, err := definitions.CurrentWhole(goVersionDefinition, env.Definitions)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, spec domain.SourceSpec) (domain.GoChoice, error) {
		readFile, err := read(ctx, spec)
		if err != nil {
			return domain.GoChoice{}, err
		}
		choice, err := rules().Read(readFile)
		if errors.Is(err, domain.ErrNotFound) {
			// ソースは手元にあり、Go のバージョンを書いたファイルがない。ソースがないこと（ErrNotFound）と分ける。
			return domain.GoChoice{}, fmt.Errorf("the source does not say its Go version (%v): %w", err, domain.ErrNotReady)
		}
		return choice, err
	}, nil
}
