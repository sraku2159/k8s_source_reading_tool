package main

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"

// newStartPreviewer は、起動の前の確認に出す見込み（#842）を返す StartPreviewer を組み立てる。
func newStartPreviewer(env Env, parts clusterParts) (*usecase.StartPreviewer, error) {
	sources, err := sourceCatalogs.Select(env, env.Use)
	if err != nil {
		return nil, err
	}
	return usecase.NewStartPreviewer(usecase.StartPreviewConfig{Cluster: parts.cluster, Catalog: parts.catalog, Sources: sources, Data: parts.runtime})
}
