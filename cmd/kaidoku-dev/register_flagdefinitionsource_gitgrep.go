package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdefinitionsource/gitgrep"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 起動オプションの定義: 取得の実装（sourcefetcher/git）が gitCacheDir に作るクローンを、git grep で探す。
func init() {
	flagDefinitionSources.Register("gitgrep", func(env Env) (port.FlagDefinitionSource, error) {
		return gitgrep.New(gitCacheDir(env)), nil
	})
}
