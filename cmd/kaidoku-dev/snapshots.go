package main

import (
	"log/slog"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newSnapshotAPI は、スナップショットの設定を組み立てる。opts.snapshots が nil ならスナップショットは取れず、中も見られない。
// opts.captures が nil なら、詳しく記録する関数の入口でスナップショットを取らない（#372、#400）。
func newSnapshotAPI(opts options, cluster *usecase.Cluster, shared sharedParts, recording httpapi.Recording, budget func() int64, log *slog.Logger) (httpapi.SnapshotConfig, error) {
	control, err := newSnapshots(opts.snapshots, cluster, shared.traces, recording, shared.goals)
	if err != nil {
		return httpapi.SnapshotConfig{}, err
	}
	space, err := newCaptureSpace(opts.captures, shared.traces, shared.goals, shared.detailed, cluster, budget, log)
	if err != nil {
		return httpapi.SnapshotConfig{}, err
	}
	return httpapi.SnapshotConfig{Control: control, Reader: opts.snapshots, Captures: opts.captures, CaptureSpace: space}, nil
}

// newSnapshots は、スナップショットの操作（usecase.Snapshotting と usecase.SnapshotCatalog）を組み立てて、httpapi の
// スナップショットの操作として返す。snapshots が nil なら組み立てず nil を返す（UI の取る・消すは failed_precondition、一覧は空になる）。
// 止めてダンプを取るプロセスは cluster の起動の結果から選び、記録の途中なら recording のトレースにマークを足す
// （recording が nil ならマークは足さない）。ゴールを指定して取ると goals のゴールに足し、消すとゴールからも外す。
func newSnapshots(snapshots port.Snapshots, cluster usecase.TargetSource, traces port.TraceStore, recording httpapi.Recording, goals *usecase.Goals) (httpapi.Snapshots, error) {
	if snapshots == nil {
		return nil, nil
	}
	cfg := usecase.SnapshottingConfig{Snapshots: snapshots, Targets: cluster, Goals: goals}
	if recording != nil {
		cfg.Traces, cfg.Current = traces, recording
	}
	taking, err := usecase.NewSnapshotting(cfg)
	if err != nil {
		return nil, err
	}
	catalog, err := usecase.NewSnapshotCatalog(usecase.SnapshotCatalogConfig{Snapshots: snapshots, Goals: goals})
	if err != nil {
		return nil, err
	}
	return snapshotControl{Snapshotting: taking, SnapshotCatalog: catalog}, nil
}

// snapshotControl は httpapi.Snapshots を満たす。取るのは usecase.Snapshotting、一覧と消すのは usecase.SnapshotCatalog に任せる。
type snapshotControl struct {
	*usecase.Snapshotting
	*usecase.SnapshotCatalog
}
