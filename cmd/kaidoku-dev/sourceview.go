package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newSourceView は、スタックのフレームからソースコードを開き、定義と実装と呼び出し元の一覧を返すユースケース（#373）と、
// 選んだ行の周辺情報（行を変更した PR、行で判定している feature gate）を返すユースケース（#380）を作る。
// 2つは同じ参照先の読み方（sourcebrowser）を使う。参照先は cluster が最後にビルドしたもの。gates は詳細ページの
// 設定値と同じ feature gate の取得元。edits は書き換えた版の置き場で、版を重ねてビルドしたコンポーネントの
// ファイルを版の中身で開き、行の周辺情報を版の行で答えるのに使う。edits があれば、ソースを書き換えた版を残す
// ユースケース（SourceEditor）も作る。使い終わったら SourceView の Close で gopls などを閉じる。
func newSourceView(env Env, opts options, cluster usecase.SourceLister, gates port.FeatureGateSource, edits port.SourceEdits) (sourceParts, error) {
	browser, err := sourceBrowsers.Select(env, opts.use)
	if err != nil {
		return sourceParts{}, err
	}
	navigators, err := codeNavigators.Select(env, opts.use)
	if err != nil {
		return sourceParts{}, err
	}
	info, err := lineInfoSources.Select(env, opts.use)
	if err != nil {
		return sourceParts{}, err
	}
	lines, err := usecase.NewLineDetails(cluster, browser, info, gates, usecase.WithLineDetailsEdits(edits))
	if err != nil {
		return sourceParts{}, err
	}
	view, err := usecase.NewSourceView(cluster, browser, usecase.CodeNavigatorFactory(navigators), usecase.WithEdits(edits))
	if err != nil {
		return sourceParts{}, err
	}
	parts := sourceParts{view: view, lines: lines}
	if edits != nil {
		if parts.editor, err = usecase.NewSourceEditor(cluster, browser, edits); err != nil {
			_ = view.Close()
			return sourceParts{}, err
		}
	}
	return parts, nil
}

// sourceParts は、newSourceView が作るユースケース。editor は、版の置き場がなければ nil。
type sourceParts struct {
	view   *usecase.SourceView
	lines  *usecase.LineDetails
	editor *usecase.SourceEditor
}
