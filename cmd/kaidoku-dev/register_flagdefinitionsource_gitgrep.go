package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdefinitionsource/gitgrep"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// flagDefinitionPlaces は、外から置き換えることのできる、起動オプションの定義の行を並べる順。
var flagDefinitionPlaces = registerDefinitions(gitgrep.Kind())

// 起動オプションの定義: 取得の実装（sourcefetcher/git）が gitCacheDir に作るクローンを、git grep で探す。
func init() {
	flagDefinitionSources.Register("gitgrep", func(env Env) (port.FlagDefinitionSource, error) {
		places, err := definitions.CurrentWhole(flagDefinitionPlaces, env.Definitions)
		if err != nil {
			return nil, err
		}
		return gitgrep.NewFrom(gitCacheDir(env), places), nil
	})
}
