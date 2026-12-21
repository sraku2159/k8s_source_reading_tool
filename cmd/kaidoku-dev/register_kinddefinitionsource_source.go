package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kinddefinitionsource/source"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 種類の定義: 参照先のソースコードの API の型を読む。ファイルは、取得の実装（sourcefetcher/git）が gitCacheDir に
// 作るクローンから、git の CLI で読む（sourcebrowser/git）。
func init() {
	kindDefinitionSources.Register("source", func(env Env) (port.KindDefinitionSource, error) {
		browser, err := gitbrowser.New(gitCacheDir(env))
		if err != nil {
			return nil, err
		}
		return source.New(browser)
	})
}
