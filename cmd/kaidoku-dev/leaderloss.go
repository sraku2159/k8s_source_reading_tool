package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// watchLeaderLoss は、リーダーを失って自分で終わったコンポーネントを起動し直す見張り（usecase.LeaderLoss）を始め、
// 見張りが終わると閉じるチャネルを返す。ctx が終わると見張りも終わる（docs/experiments/0005-breakpoint-lease.md の案C）。
// 起動し直す回数の上限は restartLimit から読む。記録を組み立てていれば（recording が recordingControl なら）、起動し直したことを記録の途中のトレースに伝える。
func watchLeaderLoss(ctx context.Context, cluster *usecase.Cluster, catalog port.ComponentCatalog, store *definitions.Store,
	runtime port.ComponentRuntime, recording httpapi.Recording, restartLimit func() int, log *slog.Logger) (<-chan struct{}, error) {
	loss, err := usecase.NewLeaderLoss(usecase.LeaderLossConfig{
		Catalog:   catalog,
		Processes: runtime,
		Logs:      runtime,
		Restarter: rereadingRestarter{ComponentRestarter: cluster, store: store, log: log},
		Targets:   cluster,
		Tracing:   restartListener(recording),

		ReadRestartLimit: restartLimit,
		OnRetry: func(ctx context.Context, name domain.ComponentName, at time.Time) {
			if err := cluster.NoteRestartRetry(ctx, name, at); err != nil {
				log.Warn("tell that the component restarts again", "component", name, "err", err)
			}
		},
		OnError: func(err error) {
			log.Error("restart a component that lost leadership", "err", err)
		},
	})
	if err != nil {
		return nil, err
	}
	return loss.Watch(ctx)
}

// restartListener は、記録の操作 recording から、起動し直したことを伝える先（usecase.Tracing）を取り出す。
// 記録を組み立てていなければ nil（伝えない）。
func restartListener(recording httpapi.Recording) usecase.RestartListener {
	if r, ok := recording.(recordingControl); ok && r.tracing != nil {
		return r.tracing
	}
	return nil
}
