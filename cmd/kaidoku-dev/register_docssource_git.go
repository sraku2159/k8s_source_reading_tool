package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	gitdocs "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docssource/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 公式ドキュメント: kubernetes/website を git の CLI で部分クローンする。ディレクトリは、ソースのクローンと同じ
// gitCacheDir の下の docs/。
func init() {
	docsSources.Register("git", func(env Env) (port.DocsSource, error) {
		format, err := definitions.CurrentWhole(docsDefinitions, env.Definitions)
		if err != nil {
			return nil, err
		}
		return gitdocs.New(gitCacheDir(env), gitdocs.DefaultLocation, format)
	})
}
