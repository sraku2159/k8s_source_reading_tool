package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newSnapshots は、スナップショットの操作（usecase.Snapshotting と目録）を組み立てて、httpapi のスナップショットの操作として
// 返す。snapshots が nil なら組み立てず nil を返す（UI の取る・消すは failed_precondition、一覧は空になる）。
// 止めてダンプを取るプロセスは cluster の起動の結果から選び、記録の途中なら recording のトレースにマークを足す
// （recording が nil ならマークは足さない）。
func newSnapshots(snapshots port.Snapshots, cluster usecase.TargetSource, traces port.TraceStore, recording httpapi.Recording) (httpapi.Snapshots, error) {
	if snapshots == nil {
		return nil, nil
	}
	cfg := usecase.SnapshottingConfig{Snapshots: snapshots, Targets: cluster}
	if recording != nil {
		cfg.Traces, cfg.Current = traces, recording
	}
	taking, err := usecase.NewSnapshotting(cfg)
	if err != nil {
		return nil, err
	}
	return snapshotControl{Snapshotting: taking, SnapshotStore: snapshots}, nil
}

// snapshotControl は httpapi.Snapshots を満たす。取るのは usecase.Snapshotting、一覧と消すのは目録に任せる。
type snapshotControl struct {
	*usecase.Snapshotting
	port.SnapshotStore
}
