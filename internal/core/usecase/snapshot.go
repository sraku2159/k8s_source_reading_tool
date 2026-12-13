package usecase

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// CurrentTrace は、記録の途中のトレース（Tracing が満たす）。
type CurrentTrace interface {
	// Current は、記録の途中のトレースの ID を返す。記録していなければ false を返す。
	Current() (domain.TraceID, bool)
}

// SnapshottingConfig は Snapshotting の入力。
type SnapshottingConfig struct {
	Snapshots port.Snapshotter
	// Targets は、スナップショットを取るプロセス（Cluster が満たす）。
	Targets TargetSource
	// Traces と Current は、記録の途中に取ったスナップショットのマークをトレースに足すのに使う。どちらかが nil なら
	// マークを足さない。
	Traces  port.TraceStore
	Current CurrentTrace
}

// Snapshotting は、動いているすべてのコンポーネントの同じ瞬間のスナップショットを取り、記録の途中なら、
// そのトレースにマークを足すユースケース（docs/decisions/0007-ebpf-main-tracing.md の「決めたこと」の4、
// docs/decisions/0011-snapshot-storage.md の案「印1」）。スナップショットの一覧と削除は port.SnapshotStore をそのまま使う。
type Snapshotting struct {
	snapshots port.Snapshotter
	targets   TargetSource
	traces    port.TraceStore
	current   CurrentTrace
}

// NewSnapshotting は Snapshotting を返す。Snapshots か Targets がなければ error を返す。
func NewSnapshotting(cfg SnapshottingConfig) (*Snapshotting, error) {
	switch {
	case cfg.Snapshots == nil:
		return nil, errors.New("snapshotting: missing Snapshots")
	case cfg.Targets == nil:
		return nil, errors.New("snapshotting: missing Targets")
	}
	s := &Snapshotting{snapshots: cfg.Snapshots, targets: cfg.Targets}
	if cfg.Traces != nil && cfg.Current != nil {
		s.traces, s.current = cfg.Traces, cfg.Current
	}
	return s, nil
}

// TakenSnapshot は Snapshotting.Take の結果。
type TakenSnapshot struct {
	Snapshot domain.Snapshot
	// Trace は、マークを足したトレースの ID。記録していなかったとき、マークを足す前に記録が終わったときは空。
	Trace domain.TraceID
}

// Take は、動いているすべてのコンポーネントのスナップショットを取る。動いているコンポーネントがなければ
// domain.ErrNotReady を返す。スナップショットを取れなければ、Snapshotter の誤りを返す（スナップショットは残らない）。
//
// 記録の途中なら、そのトレースにマーク（ID と TakenAt）を足す。マークを足す前に記録が終わっていたら（domain.ErrTraceFinished）、
// マークは足さずに成功とする。ほかの理由でマークを足せなかったときは、取ったスナップショットとともに誤りを返す
// （スナップショットは目録に残るので、捨てずに返す）。
func (s *Snapshotting) Take(ctx context.Context) (TakenSnapshot, error) {
	targets := s.targets.Targets()
	if len(targets) == 0 {
		return TakenSnapshot{}, fmt.Errorf("take snapshot: no running components: %w", domain.ErrNotReady)
	}
	processes := make([]domain.Process, len(targets))
	for i, t := range targets {
		processes[i] = t.Process
	}
	snap, err := s.snapshots.Take(ctx, processes)
	if err != nil {
		return TakenSnapshot{}, fmt.Errorf("take snapshot: %w", err)
	}
	out := TakenSnapshot{Snapshot: snap}
	if s.current == nil {
		return out, nil
	}
	id, ok := s.current.Current()
	if !ok {
		return out, nil
	}
	switch err := s.traces.AppendSnapshot(ctx, id, domain.SnapshotMark{ID: snap.ID, TakenAt: snap.TakenAt}); {
	case errors.Is(err, domain.ErrTraceFinished):
		return out, nil
	case err != nil:
		return out, fmt.Errorf("mark snapshot %s on trace %s: %w", snap.ID, id, err)
	}
	out.Trace = id
	return out, nil
}
