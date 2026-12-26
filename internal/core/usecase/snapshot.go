package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"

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
	// Goals は、取ったスナップショットをゴールに足すのに使う。nil なら、ゴールを指定して取ると domain.ErrNotReady を返す。
	Goals *Goals
}

// Snapshotting は、動いているすべてのコンポーネントの同じ瞬間のスナップショットを取り、記録の途中なら、
// そのトレースにマークを足し、ゴールを指定されたらそのゴールに足すユースケース（docs/decisions/0007-ebpf-main-tracing.md の
// 「決めたこと」の4、docs/decisions/0011-snapshot-storage.md の案「マーク1」、0031-goal-store.md の「スナップショットをゴールに結ぶ」）。
// スナップショットの一覧と削除は SnapshotCatalog が行う。
type Snapshotting struct {
	snapshots port.Snapshotter
	targets   TargetSource
	traces    port.TraceStore
	current   CurrentTrace
	goals     *Goals
}

// NewSnapshotting は Snapshotting を返す。Snapshots か Targets がなければ error を返す。
func NewSnapshotting(cfg SnapshottingConfig) (*Snapshotting, error) {
	switch {
	case cfg.Snapshots == nil:
		return nil, errors.New("snapshotting: missing Snapshots")
	case cfg.Targets == nil:
		return nil, errors.New("snapshotting: missing Targets")
	}
	s := &Snapshotting{snapshots: cfg.Snapshots, targets: cfg.Targets, goals: cfg.Goals}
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
	// Goal は、スナップショットを足したゴールの ID。ゴールを指定しなかったとき、足せなかったときは空。
	Goal domain.GoalID
}

var errNoGoals = fmt.Errorf("goals are not configured: %w", domain.ErrNotReady)

// Take は、動いているすべてのコンポーネントのスナップショットを取る。goal が空でなければ、取ったスナップショットをそのゴールに足す。
// 動いているコンポーネントがなければ domain.ErrNotReady を返す。goal を指定したのに Goals がないときは domain.ErrNotReady を、
// 知らないゴールには domain.ErrNotFound を、スナップショットを取る前に返す。スナップショットを取れなければ、Snapshotter のエラーを
// 返す（スナップショットは残らない）。
//
// 記録の途中なら、そのトレースにマーク（ID と TakenAt）を足す。マークを足す前に記録が終わっていたら（domain.ErrTraceFinished）、
// マークは足さずに成功とする。マークかゴールに足せなかったときは、取ったスナップショットとともにエラーを返す
// （スナップショットは目録に残るので、捨てずに返す。片方に足せなくても、もう片方には足す）。
func (s *Snapshotting) Take(ctx context.Context, goal domain.GoalID) (TakenSnapshot, error) {
	if err := s.checkGoal(ctx, goal); err != nil {
		return TakenSnapshot{}, fmt.Errorf("take snapshot: %w", err)
	}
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
	trace, markErr := s.mark(ctx, snap)
	out.Trace = trace
	var goalErr error
	if goal != "" {
		if goalErr = s.goals.addSnapshot(ctx, goal, snap.ID); goalErr == nil {
			out.Goal = goal
		} else {
			goalErr = fmt.Errorf("add snapshot %s to goal %s: %w", snap.ID, goal, goalErr)
		}
	}
	return out, errors.Join(markErr, goalErr)
}

// checkGoal は、goal を指定したときに、ゴールに足せるかを確かめる。goal が空なら何もしない。
func (s *Snapshotting) checkGoal(ctx context.Context, goal domain.GoalID) error {
	if goal == "" {
		return nil
	}
	if s.goals == nil {
		return errNoGoals
	}
	_, err := s.goals.Get(ctx, goal)
	return err
}

// mark は、記録の途中なら、そのトレースに snap のマークを足し、トレースの ID を返す。記録していないか、マークを足す前に記録が
// 終わっていたら、空の ID を返す。
func (s *Snapshotting) mark(ctx context.Context, snap domain.Snapshot) (domain.TraceID, error) {
	if s.current == nil {
		return "", nil
	}
	id, ok := s.current.Current()
	if !ok {
		return "", nil
	}
	switch err := s.traces.AppendSnapshot(ctx, id, domain.SnapshotMark{ID: snap.ID, TakenAt: snap.TakenAt}); {
	case errors.Is(err, domain.ErrTraceFinished):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("mark snapshot %s on trace %s: %w", snap.ID, id, err)
	}
	return id, nil
}

// SnapshotCatalogConfig は SnapshotCatalog の入力。
type SnapshotCatalogConfig struct {
	Snapshots port.SnapshotStore
	// Goals は、ゴールのスナップショットだけを一覧し、消したスナップショットをゴールから外すのに使う。nil なら、ゴールを指定して
	// 一覧すると domain.ErrNotReady を返し、消してもゴールは書き換えない。
	Goals *Goals
}

// SnapshotCatalog は、スナップショットの目録を一覧し、消すユースケース（docs/decisions/0031-goal-store.md の
// 「スナップショットをゴールに結ぶ」）。ゴールを指定すると、そのゴールのスナップショットだけを一覧する。消すと、持っている
// ゴールからも外す。
type SnapshotCatalog struct {
	snapshots port.SnapshotStore
	goals     *Goals
}

// NewSnapshotCatalog は SnapshotCatalog を返す。Snapshots がなければ error を返す。
func NewSnapshotCatalog(cfg SnapshotCatalogConfig) (*SnapshotCatalog, error) {
	if cfg.Snapshots == nil {
		return nil, errors.New("snapshot catalog: missing Snapshots")
	}
	return &SnapshotCatalog{snapshots: cfg.Snapshots, goals: cfg.Goals}, nil
}

// List は、スナップショットを TakenAt の新しいものから順に返す。goal が空でなければ、そのゴールのスナップショット
// （domain.Goal.Snapshots）のうち目録にあるものだけを返す。goal を指定したのに Goals がないときは domain.ErrNotReady を、
// 知らないゴールには domain.ErrNotFound を返す。
func (c *SnapshotCatalog) List(ctx context.Context, goal domain.GoalID) ([]domain.Snapshot, error) {
	var ids []domain.SnapshotID
	if goal != "" {
		if c.goals == nil {
			return nil, fmt.Errorf("list snapshots of goal %s: %w", goal, errNoGoals)
		}
		g, err := c.goals.Get(ctx, goal)
		if err != nil {
			return nil, fmt.Errorf("list snapshots: %w", err)
		}
		ids = g.Snapshots
	}
	all, err := c.snapshots.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list snapshots: %w", err)
	}
	if goal == "" {
		return all, nil
	}
	return snapshotsIn(all, ids), nil
}

// snapshotsIn は、list のうち ID が ids にあるものを、list の順のまま返す。list は書き換えない。
func snapshotsIn(list []domain.Snapshot, ids []domain.SnapshotID) []domain.Snapshot {
	out := make([]domain.Snapshot, 0, len(ids))
	for _, s := range list {
		if slices.Contains(ids, s.ID) {
			out = append(out, s)
		}
	}
	return out
}

// Delete は、スナップショットのダンプを消して目録から除き（port.SnapshotStore.Delete）、持っているゴールからも外す。
// 知らない ID には domain.ErrNotFound を返す。ダンプを消したあとでゴールを書き換えられなかったときはエラーを返す
// （目録にないスナップショットは List に出ないので、ゴールに残った ID は画面に出ない）。
func (c *SnapshotCatalog) Delete(ctx context.Context, id domain.SnapshotID) error {
	if err := c.snapshots.Delete(ctx, id); err != nil {
		return fmt.Errorf("delete snapshot %s: %w", id, err)
	}
	if c.goals == nil {
		return nil
	}
	if err := c.goals.forgetSnapshot(ctx, id); err != nil {
		return fmt.Errorf("delete snapshot %s: %w", id, err)
	}
	return nil
}
