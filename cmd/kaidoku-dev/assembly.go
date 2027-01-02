package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 機能ごとの組み立て。関数 new<機能>API は、httpapi の同じ機能の設定（httpapi.SourceConfig など）を返す。ほかの機能が使うものも
// 作る記録とゴールは、設定とまとめて返す（recordingParts、goalParts）。機能に項目を足すときは、その関数と設定だけを変える。
// クラスタと送信のほかの機能の関数は、その機能のファイルにある。

// sharedParts は、2つ以上の機能が同じものを使う実装。
type sharedParts struct {
	traces    port.TraceStore
	goals     *usecase.Goals
	submitter port.ObjectSubmitter
	// browser は、参照先の読み方。ソースコードの閲覧と、書き換えたバージョンで行の観測を移すのに同じものを使う。
	browser      port.SourceBrowser
	featureGates port.FeatureGateSource
	// probes は、観測する箇所の定義。組み込みに、使う人が UI で足した・外した定義を重ねる（#399）。記録とブレークポイントに使う。
	probes *usecase.ProbeOverrides
	// lines は、書き換えたバージョンでの、行の観測の移し先。書き換えたソースの保存先がなければ nil。
	lines *usecase.EditedProbeLines
	// detailed は、詳しく記録する関数の一覧（#372）。UI で足した・外した一覧を、記録を始めるときに読んでスナップショットを取る。
	detailed *usecase.DetailedFunctions
}

// newSharedParts は、登録された実装から sharedParts を選ぶ。edits は、書き換えたソースの保存先（clusterParts.edits）。
func newSharedParts(env Env, opts options, edits port.SourceEdits) (sharedParts, error) {
	s := sharedParts{detailed: usecase.NewDetailedFunctions()}
	var err error
	if s.traces, err = traceStores.Select(env, opts.use); err != nil {
		return sharedParts{}, err
	}
	if s.goals, err = newGoals(env, opts); err != nil {
		return sharedParts{}, err
	}
	if s.submitter, err = objectSubmitters.Select(env, opts.use); err != nil {
		return sharedParts{}, err
	}
	if s.browser, err = sourceBrowsers.Select(env, opts.use); err != nil {
		return sharedParts{}, err
	}
	if s.featureGates, err = featureGateSources.Select(env, opts.use); err != nil {
		return sharedParts{}, err
	}
	builtin, err := probeCatalogs.Select(env, opts.use)
	if err != nil {
		return sharedParts{}, err
	}
	s.probes = usecase.NewProbeOverrides(builtin)
	if s.lines, err = editedProbeLines(edits, s.browser); err != nil {
		return sharedParts{}, err
	}
	return s, nil
}

// appFeatures は、組み立てたすべての機能。
type appFeatures struct {
	// api は、API に渡す設定のうち機能の分。UI、Port、Context、Logger は newApp が入れる。
	api httpapi.Config
	// watchingLeader、pruning、finishing は app の同じ名前の項目。
	watchingLeader, pruning, finishing <-chan struct{}
	// closers は、終えるときに後始末するもの。閉じるのと逆の順（closeAll）。ブレークポイントを最後に置き、最初に閉じる。
	closers []io.Closer
}

// newFeatures は、機能を順に組み立てる。ctx が終わると、機能が裏で続ける処理も終わる。
// 途中で失敗したら、それまでに作ったものを閉じる（成功したら閉じるのは呼び出し側）。
func newFeatures(ctx context.Context, env Env, opts options, parts clusterParts, shared sharedParts, log *slog.Logger) (_ appFeatures, err error) {
	var closers []io.Closer
	defer func() {
		if err != nil {
			err = errors.Join(err, closeAll(closers))
		}
	}()
	cluster, err := newClusterAPI(env, opts, parts, shared, log)
	if err != nil {
		return appFeatures{}, err
	}
	objects, err := newObjectAPI(env, opts, shared.submitter)
	if err != nil {
		return appFeatures{}, err
	}
	breakpoints, err := newBreakpoints(env, opts, parts.cluster, shared.probes, shared.lines, parts.events, log)
	if err != nil {
		return appFeatures{}, err
	}
	recording, err := newRecordingAPI(ctx, env, opts, parts, shared, pausesOf(breakpoints), log)
	if err != nil {
		return appFeatures{}, err
	}
	snapshots, err := newSnapshotAPI(opts, parts.cluster, shared, recording.api.Control, log)
	if err != nil {
		return appFeatures{}, err
	}
	parts.attach.set(recording.api.Control, breakpoints, log)
	if breakpoints != nil {
		closers = append(closers, followBreakpoints(ctx, breakpoints, parts.cluster))
	}
	// 見張りは、戻る前に起動し直しを始めうるので、起動する前にアタッチするもの（parts.attach）を入れてから始める。
	watchingLeader, err := watchLeaderLoss(ctx, parts.cluster, parts.catalog, env.Definitions, parts.runtime, recording.api.Control, log)
	if err != nil {
		return appFeatures{}, err
	}
	sources, view, err := newSourceAPI(env, opts, parts, shared)
	if err != nil {
		return appFeatures{}, err
	}
	// ブレークポイントを先に閉じる。ソースの閲覧は gopls の終わりを最大10秒待つので、先に閉じると、Docker の強制終了までに、
	// ブレークポイントで止まったコンポーネントからデバッガを外せないことがある。
	closers = slices.Insert(closers, 0, io.Closer(view))
	goals, err := newGoalAPI(opts, shared, breakpoints, recording.editor)
	if err != nil {
		return appFeatures{}, err
	}
	recording.api.Probes = goals.probes
	features, err := newFeatureAPI(env, parts, log)
	if err != nil {
		return appFeatures{}, err
	}
	releases, err := newReleaseList(env, parts, log)
	if err != nil {
		return appFeatures{}, err
	}
	disk, err := newDiskReports(ctx, env, opts, parts.cluster, parts.catalog, shared.traces, shared.goals)
	if err != nil {
		return appFeatures{}, err
	}
	return appFeatures{
		api: httpapi.Config{
			Cluster:     cluster,
			Objects:     objects,
			Recording:   recording.api,
			Snapshots:   snapshots,
			Breakpoints: goals.breakpoints,
			Sources:     sources,
			Goals:       goals.api,
			Features:    features,
			Releases:    releases,
			Disk:        disk,

			ToolSettings: httpapi.ToolSettingsConfig{Retention: recording.retention, GitHubToken: env.GitHubToken},

			Events: httpapi.EventConfig{Handler: parts.events, Publisher: parts.events},
		},
		watchingLeader: watchingLeader,
		pruning:        recording.pruning,
		finishing:      recording.finishing,
		closers:        closers,
	}, nil
}

// newClusterAPI は、クラスタの起動と停止、全体図、詳細ページの設定を組み立てる。
func newClusterAPI(env Env, opts options, parts clusterParts, shared sharedParts, log *slog.Logger) (httpapi.ClusterConfig, error) {
	flagDocs, err := flagDocSources.Select(env, opts.use)
	if err != nil {
		return httpapi.ClusterConfig{}, err
	}
	// 起動時に読み込んだ値は、選んだ runtime から読む。feature gate の定義の位置は、ソースコードの閲覧と同じ
	// browser と保存先で、書き換えたバージョンの中身の行に移す。
	settings, err := usecase.NewComponentSettingsView(parts.cluster, parts.catalog, flagDocs, shared.featureGates, parts.runtime, usecase.WithSettingsEdits(shared.browser, parts.edits))
	if err != nil {
		return httpapi.ClusterConfig{}, err
	}
	previews, err := newStartPreviewer(env, parts)
	if err != nil {
		return httpapi.ClusterConfig{}, err
	}
	return httpapi.ClusterConfig{
		Operations:    rereadingCluster{Cluster: parts.cluster, store: env.Definitions, log: log},
		Components:    parts.catalog,
		SourceCatalog: parts.sourceCatalog,
		StartPreviews: previews,
		Settings:      settings,
		Logs:          parts.runtime,
		OperationLog:  parts.log,
	}, nil
}

// newObjectAPI は、オブジェクトの送信の設定を組み立てる。送信先の実装が httpapi.NamespaceResolver も満たせば、記録の起点の
// namespace を送信した先にそろえるのに使う。満たさなければ、マニフェストに書いてある namespace のまま使う。種類を読む実装が
// httpapi.KindDescriber も満たせば、種類の説明をまとめて読むのに使う。
func newObjectAPI(env Env, opts options, submitter port.ObjectSubmitter) (httpapi.ObjectConfig, error) {
	types, err := objectTypeSources.Select(env, opts.use)
	if err != nil {
		return httpapi.ObjectConfig{}, err
	}
	namespaces, _ := submitter.(httpapi.NamespaceResolver)
	descriptions, _ := types.(httpapi.KindDescriber)
	return httpapi.ObjectConfig{Types: types, Submitter: submitter, Namespaces: namespaces, Descriptions: descriptions}, nil
}
