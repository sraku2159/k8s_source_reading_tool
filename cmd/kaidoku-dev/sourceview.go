package main

import (
	"errors"
	"io"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newSourceAPI は、ソースコードの閲覧と書き換えの設定を組み立てる。返す io.Closer（開いた CodeNavigator を持つ閲覧）は、
// 呼び出し側が閉じる。
func newSourceAPI(env Env, opts options, parts clusterParts, shared sharedParts) (httpapi.SourceConfig, io.Closer, error) {
	sources, err := newSourceView(env, opts, parts.cluster, shared.browser, shared.featureGates, parts.edits)
	if err != nil {
		return httpapi.SourceConfig{}, nil, err
	}
	// トレースのステップから開くときは、記録したときに動いていたビルドのソースで答える。
	traces, err := usecase.NewTraceReadings(usecase.TraceReadingsConfig{Traces: shared.traces, Locator: parts.cluster, Sources: sources.view, Lines: sources.lines, DirExists: dirExists})
	if err != nil {
		return httpapi.SourceConfig{}, nil, errors.Join(err, sources.view.Close())
	}
	cfg := httpapi.SourceConfig{
		View:        sources.view,
		Lines:       sources.lines,
		Traces:      traces,
		Definitions: sources.names,
		References:  sources.refs,
		UsageDocs:   sources.usage,
	}
	// 書き換えたソースの保存先がないときは、nil の *SourceEditor を interface に入れない（nil でない interface になるため）。
	if sources.editor != nil {
		cfg.Edits = sources.editor
	}
	return cfg, sources.view, nil
}

// newSourceView は、スタックのフレームからソースコードを開き、定義と実装と呼び出し元の一覧を返すユースケース（#373）と、
// 選んだ行の周辺情報（行を変更した PR、行で判定している feature gate）を返すユースケース（#380）と、説明パネルの
// 定義のタブのために名前から定義の位置を返すユースケースと、関連のタブのために名前を使っている箇所を返すユースケース
// （#534）と、使い方のタブのために名前が出てくる公式ドキュメントのページを返すユースケース（#773）を作る。
// 2つは同じ参照先の読み方 browser を使う。参照先は cluster が最後にビルドしたもの。gates は詳細ページの
// 設定値と同じ feature gate の取得元。edits は書き換えのバージョンの保存先で、バージョンを重ねてビルドしたコンポーネントの
// ファイルをバージョンの中身で開き、行の周辺情報をバージョンの行で答えるのに使う。edits があれば、ソースを書き換えたバージョンを残す
// ユースケース（SourceEditor）も作る。使い終わったら SourceView の Close で gopls などを閉じる。
func newSourceView(env Env, opts options, cluster usecase.SourceLister, browser port.SourceBrowser, gates port.FeatureGateSource, edits port.SourceEdits) (sourceParts, error) {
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
	kinds, err := kindDefinitionSources.Select(env, opts.use)
	if err != nil {
		return sourceParts{}, err
	}
	flags, err := flagDefinitionSources.Select(env, opts.use)
	if err != nil {
		return sourceParts{}, err
	}
	names, err := usecase.NewNameDefinitions(cluster, browser, kinds, flags, usecase.WithNameDefinitionsEdits(edits))
	if err != nil {
		return sourceParts{}, err
	}
	informers, err := newInformerLocator(env)
	if err != nil {
		return sourceParts{}, err
	}
	libraries, err := librarySources.Select(env, opts.use)
	if err != nil {
		return sourceParts{}, err
	}
	view, err := usecase.NewSourceView(cluster, browser, usecase.CodeNavigatorFactory(navigators), usecase.WithEdits(edits), usecase.WithLibraries(libraries))
	if err != nil {
		return sourceParts{}, err
	}
	refs, err := usecase.NewNameReferences(cluster, browser, kinds, flags, gates, view, informers, usecase.WithNameReferencesEdits(edits))
	if err != nil {
		_ = view.Close()
		return sourceParts{}, err
	}
	docs, err := docsSources.Select(env, opts.use)
	if err != nil {
		_ = view.Close()
		return sourceParts{}, err
	}
	format, err := definitions.CurrentWhole(docsDefinitions, env.Definitions)
	if err != nil {
		_ = view.Close()
		return sourceParts{}, err
	}
	kubeVersions, err := definitions.CurrentWhole(kubernetesVersionDefinition, env.Definitions)
	if err != nil {
		_ = view.Close()
		return sourceParts{}, err
	}
	usage, err := usecase.NewUsageDocs(cluster, browser, docs, format, kubeVersions)
	if err != nil {
		_ = view.Close()
		return sourceParts{}, err
	}
	parts := sourceParts{view: view, lines: lines, names: names, refs: refs, usage: usage}
	if edits != nil {
		if parts.editor, err = usecase.NewSourceEditor(cluster, browser, edits); err != nil {
			_ = view.Close()
			return sourceParts{}, err
		}
	}
	return parts, nil
}

// sourceParts は、newSourceView が作るユースケース。editor は、バージョンの保存先がなければ nil。
type sourceParts struct {
	view   *usecase.SourceView
	lines  *usecase.LineDetails
	names  *usecase.NameDefinitions
	refs   *usecase.NameReferences
	usage  *usecase.UsageDocs
	editor *usecase.SourceEditor
}

// editedProbeLines は、書き換えのバージョンを重ねてビルドしたプロセスで、行の観測をバージョンの中身の行に移すもの
// （usecase.EditedProbeLines）を返す。バージョンの保存先 edits がなければ nil を返す（移さない）。
func editedProbeLines(edits port.SourceEdits, browser port.SourceBrowser) (*usecase.EditedProbeLines, error) {
	if edits == nil {
		return nil, nil
	}
	return usecase.NewEditedProbeLines(edits, browser)
}
