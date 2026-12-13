// Package agent は、コンポーネントの箱のエージェントにダンプを取らせ、目録を持つ port.Snapshots の実装（バックエンドの
// 側）。ダンプは箱のデータ置き場に置かれ、開くのも箱の中（docs/decisions/0011-snapshot-storage.md）。この実装が持つのは
// 目録だけで、domain.Process のコンポーネントで箱を選ぶ（docs/decisions/0006-runtime-topology.md の「決めたこと」の3と6）。
//
// 目録はメモリの中だけに持ち、バックエンドを起動し直すと忘れる（箱のダンプは残る）。
package agent

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Snapshots は port.Snapshots を満たす。
type Snapshots struct {
	byName map[domain.ComponentName]boxagent.API
	now    func() time.Time

	// takeMu は、Take を1つずつにする（箱のエージェントが止められるのは一度に1組）。
	takeMu sync.Mutex

	mu      sync.Mutex
	catalog map[domain.SnapshotID]domain.Snapshot
}

var _ port.Snapshots = (*Snapshots)(nil)

// New は、コンポーネントの名前から、それを置いた箱のエージェントを引く Snapshots を返す。
func New(agents map[domain.ComponentName]boxagent.API) *Snapshots {
	return &Snapshots{byName: maps.Clone(agents), now: time.Now, catalog: map[domain.SnapshotID]domain.Snapshot{}}
}

// box は、1つの箱のエージェントと、そこで止めるプロセス。
type box struct {
	agent     boxagent.API
	processes []domain.Process
}

// boxes は、processes を箱ごとに分ける。同じエージェントに置いたコンポーネントは同じ箱。
func (s *Snapshots) boxes(processes []domain.Process) ([]*box, error) {
	if len(processes) == 0 {
		return nil, fmt.Errorf("agent snapshots: no processes: %w", domain.ErrInvalidArgument)
	}
	seen := map[domain.ComponentName]bool{}
	var out []*box
	for _, p := range processes {
		if seen[p.Component] {
			return nil, fmt.Errorf("agent snapshots: component %s appears twice: %w", p.Component, domain.ErrInvalidArgument)
		}
		seen[p.Component] = true
		a, ok := s.byName[p.Component]
		if !ok {
			return nil, fmt.Errorf("agent snapshots: no box has component %q: %w", p.Component, domain.ErrNotFound)
		}
		i := slices.IndexFunc(out, func(b *box) bool { return b.agent == a })
		if i < 0 {
			out = append(out, &box{agent: a})
			i = len(out) - 1
		}
		out[i].processes = append(out[i].processes, p)
	}
	return out, nil
}

// Take は port.Snapshotter を満たす。すべての箱でプロセスを止めてから、それぞれのダンプを取り、すべての箱で動かす。
// 箱ごとの操作は同時に行う。1つでも失敗したら、取れたダンプを消して誤りを返す。
func (s *Snapshots) Take(ctx context.Context, processes []domain.Process) (domain.Snapshot, error) {
	boxes, err := s.boxes(processes)
	if err != nil {
		return domain.Snapshot{}, err
	}
	id, err := newID()
	if err != nil {
		return domain.Snapshot{}, err
	}
	s.takeMu.Lock()
	defer s.takeMu.Unlock()
	// 止めたら、ctx が終わっていても必ず動かす。
	cleanupCtx := context.WithoutCancel(ctx)

	takenAt := s.now()
	frozen := make([]bool, len(boxes))
	err = eachBox(boxes, func(i int, b *box) error {
		if err := b.agent.FreezeForSnapshot(ctx, b.processes); err != nil {
			return err
		}
		frozen[i] = true
		return nil
	})
	var dumps []domain.ComponentDump
	if err == nil {
		dumps, err = dumpAll(ctx, boxes, id)
	}
	thawErr := eachBox(boxes, func(i int, b *box) error {
		if !frozen[i] {
			return nil
		}
		return b.agent.ThawAfterSnapshot(cleanupCtx)
	})
	paused := s.now().Sub(takenAt)
	if err = errors.Join(err, thawErr); err != nil {
		return domain.Snapshot{}, errors.Join(err, deleteAll(cleanupCtx, boxes, id))
	}
	snap := domain.Snapshot{ID: id, TakenAt: takenAt, Paused: paused, Dumps: dumps}
	if err := snap.Validate(); err != nil {
		return domain.Snapshot{}, errors.Join(err, deleteAll(cleanupCtx, boxes, id))
	}
	s.mu.Lock()
	s.catalog[id] = snap
	s.mu.Unlock()
	return cloneSnapshot(snap), nil
}

// dumpAll は、止めているすべてのプロセスのダンプを取り、processes と同じ箱の順に返す。
func dumpAll(ctx context.Context, boxes []*box, id domain.SnapshotID) ([]domain.ComponentDump, error) {
	perBox := make([][]domain.ComponentDump, len(boxes))
	err := eachBox(boxes, func(i int, b *box) error {
		for _, p := range b.processes {
			d, err := b.agent.DumpForSnapshot(ctx, id, p)
			if err != nil {
				return err
			}
			perBox[i] = append(perBox[i], d)
		}
		return nil
	})
	return slices.Concat(perBox...), err
}

// deleteAll は、すべての箱から id のダンプを消す。ダンプのない箱（domain.ErrNotFound）は飛ばす。
func deleteAll(ctx context.Context, boxes []*box, id domain.SnapshotID) error {
	return eachBox(boxes, func(_ int, b *box) error {
		if err := b.agent.DeleteSnapshot(ctx, id); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		return nil
	})
}

// eachBox は、箱ごとに fn を同時に呼び、すべて終わるのを待って、誤りをまとめて返す。
func eachBox(boxes []*box, fn func(i int, b *box) error) error {
	errs := make([]error, len(boxes))
	var wg sync.WaitGroup
	for i, b := range boxes {
		wg.Go(func() { errs[i] = fn(i, b) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

// newID は、ファイルの名前に使える、重ならないスナップショットの ID を作る。
func newID() (domain.SnapshotID, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("agent snapshots: %w", err)
	}
	return domain.SnapshotID("snap-" + hex.EncodeToString(b)), nil
}

func cloneSnapshot(s domain.Snapshot) domain.Snapshot {
	s.Dumps = slices.Clone(s.Dumps)
	return s
}

// List は port.SnapshotStore を満たす。
func (s *Snapshots) List(context.Context) ([]domain.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.Snapshot, 0, len(s.catalog))
	for _, snap := range s.catalog {
		out = append(out, cloneSnapshot(snap))
	}
	slices.SortFunc(out, func(a, b domain.Snapshot) int {
		return cmp.Or(b.TakenAt.Compare(a.TakenAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// Get は port.SnapshotStore を満たす。
func (s *Snapshots) Get(_ context.Context, id domain.SnapshotID) (domain.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.catalog[id]
	if !ok {
		return domain.Snapshot{}, fmt.Errorf("agent snapshots: snapshot %q: %w", id, domain.ErrNotFound)
	}
	return cloneSnapshot(snap), nil
}

// Delete は port.SnapshotStore を満たす。ダンプを持つすべての箱で消してから、目録から除く。箱で消せなければ、目録に
// 残して誤りを返す（もう一度消せる）。
func (s *Snapshots) Delete(ctx context.Context, id domain.SnapshotID) error {
	snap, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	var boxes []*box
	for _, d := range snap.Dumps {
		a, ok := s.byName[d.Component]
		if !ok {
			continue
		}
		if !slices.ContainsFunc(boxes, func(b *box) bool { return b.agent == a }) {
			boxes = append(boxes, &box{agent: a})
		}
	}
	if err := deleteAll(ctx, boxes, id); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.catalog, id)
	s.mu.Unlock()
	return nil
}

// Open は port.SnapshotReader を満たす。ダンプを持つ箱のエージェントに開かせる。
func (s *Snapshots) Open(ctx context.Context, id domain.SnapshotID, component domain.ComponentName) (port.SnapshotView, error) {
	snap, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if _, ok := snap.Dump(component); !ok {
		return nil, fmt.Errorf("agent snapshots: snapshot %q has no dump of %s: %w", id, component, domain.ErrNotFound)
	}
	a, ok := s.byName[component]
	if !ok {
		return nil, fmt.Errorf("agent snapshots: no box has component %q: %w", component, domain.ErrNotFound)
	}
	vid, err := a.OpenSnapshot(ctx, id, component)
	if err != nil {
		return nil, err
	}
	return &view{agent: a, id: vid}, nil
}

// view は、箱のエージェントが開いたダンプ。
type view struct {
	agent boxagent.API
	id    boxagent.SnapshotViewID

	mu     sync.Mutex
	closed bool
}

func (v *view) open() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return fmt.Errorf("agent snapshots: view is closed: %w", domain.ErrNotReady)
	}
	return nil
}

func (v *view) Goroutines(ctx context.Context) ([]domain.Goroutine, error) {
	if err := v.open(); err != nil {
		return nil, err
	}
	return v.agent.SnapshotGoroutines(ctx, v.id)
}

func (v *view) Stack(ctx context.Context, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	if err := v.open(); err != nil {
		return nil, nil, err
	}
	return v.agent.SnapshotStack(ctx, v.id, g, depth)
}

func (v *view) LoadValue(ctx context.Context, ref domain.ValueRef) (domain.Value, error) {
	if err := v.open(); err != nil {
		return domain.Value{}, err
	}
	return v.agent.SnapshotLoadValue(ctx, v.id, ref)
}

// Close は、エージェントに閉じさせる。2回目以降は何もしない。
func (v *view) Close(ctx context.Context) error {
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return nil
	}
	v.closed = true
	v.mu.Unlock()
	return v.agent.CloseSnapshot(ctx, v.id)
}
