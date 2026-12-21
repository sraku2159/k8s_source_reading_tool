package main

import (
	probebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 観測する箇所の定義: 実験で選んだ案の観測箇所（0002、0003、0009）。行の定義の行は、取得の実装（sourcefetcher/git）が
// gitCacheDir に作るクローンを git の CLI で読み（sourcebrowser/git）、関数の中のコードの並びから探す（#783）。
func init() {
	probeCatalogs.Register(probebuiltin.Name, func(env Env) (port.ProbeCatalog, error) {
		browser, err := gitbrowser.New(gitCacheDir(env))
		if err != nil {
			return nil, err
		}
		return probebuiltin.New(browser)
	})
}
