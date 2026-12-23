package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kinddefinitionsource/source"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// kindDefinitionLayouts は、外から足す・置き換えることのできる、種類の Go の型の置き場所。
var kindDefinitionLayouts = registerDefinitions(source.Kind())

// 種類の定義: 参照先のソースコードの API の型を読む。ファイルは、取得の実装（sourcefetcher/git）が gitCacheDir に
// 作るクローンから、git の CLI で読む（sourcebrowser/git）。
func init() {
	kindDefinitionSources.Register("source", func(env Env) (port.KindDefinitionSource, error) {
		browser, err := gitbrowser.New(gitCacheDir(env))
		if err != nil {
			return nil, err
		}
		current, err := kindDefinitionLayouts.Current(env.Definitions)
		if err != nil {
			return nil, err
		}
		return source.NewFrom(browser, current)
	})
}

// newInformerLocator は、いまの置き場所で、種類の型のファイルから informer を取り出すファイルを決める関数を返す。
func newInformerLocator(env Env) (usecase.InformerLocator, error) {
	current, err := kindDefinitionLayouts.Current(env.Definitions)
	if err != nil {
		return nil, err
	}
	return func(typeFile string) (string, string, bool) { return source.InformerFile(current(), typeFile) }, nil
}
