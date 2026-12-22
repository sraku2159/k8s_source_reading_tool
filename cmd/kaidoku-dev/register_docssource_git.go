package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docsformat"
	gitdocs "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docssource/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 公式ドキュメント: kubernetes/website を git の CLI で部分クローンする。置き場は、ソースのクローンと同じ
// gitCacheDir の下の docs/。
func init() {
	docsSources.Register("git", func(env Env) (port.DocsSource, error) {
		return gitdocs.New(gitCacheDir(env), gitdocs.DefaultLocation, docsformat.Builtin())
	})
}
