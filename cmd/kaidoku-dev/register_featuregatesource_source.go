package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/source"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// featureGateDefinitions は、外から足す・置き換えることのできる、feature gate の定義の置き場所。
var featureGateDefinitions = registerDefinitions(source.Kind())

// feature gate の定義: 参照先のソースコードを読む。ファイルは、取得の実装（sourcefetcher/git）が gitCacheDir に
// 作るクローンから、git の CLI で読む（sourcebrowser/git）。
func init() {
	featureGateSources.Register("source", func(env Env) (port.FeatureGateSource, error) {
		browser, err := gitbrowser.New(gitCacheDir(env))
		if err != nil {
			return nil, err
		}
		current, err := featureGateDefinitions.Current(env.Definitions)
		if err != nil {
			return nil, err
		}
		versions, err := definitions.CurrentWhole(kubernetesVersionDefinition, env.Definitions)
		if err != nil {
			return nil, err
		}
		return source.NewFrom(browser, versions, current)
	})
}
