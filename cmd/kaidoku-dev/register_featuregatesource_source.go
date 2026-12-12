package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/source"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// feature gate の定義: 参照先のソースコードを読む。ファイルは、取得の実装（sourcefetcher/git）が WorkDir に作る
// クローンから、git の CLI で読む（sourcebrowser/git）。
func init() {
	featureGateSources.Register("source", func(env Env) (port.FeatureGateSource, error) {
		browser, err := gitbrowser.New(env.WorkDir)
		if err != nil {
			return nil, err
		}
		return source.New(browser)
	})
}
