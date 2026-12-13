package main

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"

// newSourceView は、スタックのフレームからソースコードを開き、定義と実装の一覧を返すユースケースを作る（#373）。
// 参照先は cluster が最後にビルドしたもの。使い終わったら Close で gopls などを閉じる。
func newSourceView(env Env, opts options, cluster usecase.SourceLister) (*usecase.SourceView, error) {
	browser, err := sourceBrowsers.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	navigators, err := codeNavigators.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	return usecase.NewSourceView(cluster, browser, usecase.CodeNavigatorFactory(navigators))
}
