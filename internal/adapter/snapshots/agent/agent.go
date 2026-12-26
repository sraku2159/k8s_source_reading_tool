// Package agent は、コンポーネントの Box のエージェントにダンプを取らせ、ダンプを一覧する port.Snapshots の実装（バックエンドの
// 側）。ダンプは Box のデータディレクトリに置かれ、開くのも Box の中（docs/decisions/0011-snapshot-storage.md）。
// domain.Process のコンポーネントで Box を選ぶ（docs/decisions/0006-runtime-topology.md の「決めたこと」の3と6）。
//
// 目録の正は Box にある（取り終えたときに、ダンプの隣に残す）。一覧は、そのたびにすべての Box に聞いて組み立てるので、
// バックエンドを起動し直しても変わらない。目録のないダンプは、ファイルから分かる分だけで並べる
// （domain.Snapshot.Recovered）。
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
	byName map[domain.ComponentName]boxagent.SnapshotAPI
	now    func() time.Time

	// takeMu は、Take を1つずつにする（Box のエージェントが止められるのは一度に1組）。
	takeMu sync.Mutex

	mu sync.Mutex
	// started は、このプロセスで取り始めたスナップショット。始めた順。settled は、そのうち終わった（取れたか、消した）数。
	// Take は1つずつなので、終わっていないのは多くても最後の1つ。
	started []domain.SnapshotID
	settled int
}

var _ port.Snapshots = (*Snapshots)(nil)

// New は、コンポーネントの名前から、それを置いた Box のエージェントを引く Snapshots を返す。
func New[A boxagent.SnapshotAPI](agents map[domain.ComponentName]A) *Snapshots {
	byName := make(map[domain.ComponentName]boxagent.SnapshotAPI, len(agents))
	for c, a := range agents {
		byName[c] = a
	}
	return &Snapshots{byName: byName, now: time.Now}
}

// box は、1つの Box のエージェントと、そこで止めるプロセス。
type box struct {
	agent     boxagent.SnapshotAPI
	processes []domain.Process
}

// boxes は、processes を Box ごとに分ける。同じエージェントに置いたコンポーネントは同じ Box。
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

// Take は port.Snapshotter を満たす。すべての Box でプロセスを止めてから、それぞれのダンプを取り、すべての Box で動かす。
// Box ごとの操作は同時に行う。1つでも失敗したら、取れたダンプを消してエラーを返す。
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
	s.begin(id)
	defer s.settle()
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
	if err := eachBox(boxes, func(_ int, b *box) error { return b.agent.RecordSnapshot(ctx, snap) }); err != nil {
		return domain.Snapshot{}, errors.Join(err, deleteAll(cleanupCtx, boxes, id))
	}
	return snap, nil
}

func (s *Snapshots) begin(id domain.SnapshotID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = append(s.started, id)
}

func (s *Snapshots) settle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settled = len(s.started)
}

func (s *Snapshots) settledCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settled
}

// startedFrom は、n 番目（0 から）より後に取り始めたスナップショットを返す。
func (s *Snapshots) startedFrom(n int) []domain.SnapshotID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.started[n:])
}

// dumpAll は、止めているすべてのプロセスのダンプを取り、processes と同じ Box の順に返す。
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

// deleteAll は、すべての Box から id のダンプを消す。ダンプのない Box（domain.ErrNotFound）は飛ばす。
func deleteAll(ctx context.Context, boxes []*box, id domain.SnapshotID) error {
	return eachBox(boxes, func(_ int, b *box) error {
		if err := b.agent.DeleteSnapshot(ctx, id); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		return nil
	})
}

// eachBox は、Box ごとに fn を同時に呼び、すべて終わるのを待って、エラーをまとめて返す。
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

// allBoxes は、すべての Box を、コンポーネントの名前の順で返す（processes は空）。
func (s *Snapshots) allBoxes() []*box {
	var out []*box
	for _, name := range slices.Sorted(maps.Keys(s.byName)) {
		a := s.byName[name]
		if !slices.ContainsFunc(out, func(b *box) bool { return b.agent == a }) {
			out = append(out, &box{agent: a})
		}
	}
	return out
}

// List は port.SnapshotStore を満たす。1つでも聞けない Box があれば、欠けた一覧を返さずにエラーを返す。スナップショットを
// 取れない Box（domain.ErrNotReady）には何も残っていないので飛ばす。
func (s *Snapshots) List(ctx context.Context) ([]domain.Snapshot, error) {
	settled := s.settledCount()
	boxes := s.allBoxes()
	stored := make([][]boxagent.StoredSnapshot, len(boxes))
	err := eachBox(boxes, func(i int, b *box) error {
		list, err := b.agent.ListSnapshots(ctx)
		if errors.Is(err, domain.ErrNotReady) {
			return nil
		}
		stored[i] = list
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("agent snapshots: list: %w", err)
	}
	// 聞き始めたときに取り終えていなかったものは、Box ごとに答えの時点が違うので、そろったものを読めたとは限らない。
	unsettled := s.startedFrom(settled)
	return slices.DeleteFunc(assemble(slices.Concat(stored...)), func(x domain.Snapshot) bool { return slices.Contains(unsettled, x.ID) }), nil
}

// assemble は、すべての Box から集めた stored を、スナップショットごとに1つにまとめ、TakenAt の新しいものから並べる
// （純粋な関数）。同じ ID の目録はどの Box でも同じなので、1つでもあればそれを使い、ダンプのファイルが見つからない
// コンポーネントを Missing にする。大きさは、いま残っているファイルのもの（なければ 0）。目録がなければ、ファイルから分かる分だけで作る（Recovered）。
func assemble(stored []boxagent.StoredSnapshot) []domain.Snapshot {
	byID := map[domain.SnapshotID][]boxagent.StoredSnapshot{}
	for _, st := range stored {
		byID[st.ID] = append(byID[st.ID], st)
	}
	out := make([]domain.Snapshot, 0, len(byID))
	for id, parts := range byID {
		out = append(out, assembleOne(id, parts))
	}
	slices.SortFunc(out, func(a, b domain.Snapshot) int {
		return cmp.Or(b.TakenAt.Compare(a.TakenAt), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func assembleOne(id domain.SnapshotID, parts []boxagent.StoredSnapshot) domain.Snapshot {
	files := map[domain.ComponentName]domain.ComponentDump{}
	var oldest time.Time
	var record *domain.Snapshot
	for _, p := range parts {
		for _, d := range p.Dumps {
			files[d.Component] = d
		}
		if oldest.IsZero() || p.ModifiedAt.Before(oldest) {
			oldest = p.ModifiedAt
		}
		if record == nil {
			record = p.Record
		}
	}
	if record == nil {
		dumps := slices.SortedFunc(maps.Values(files), func(a, b domain.ComponentDump) int { return cmp.Compare(a.Component, b.Component) })
		return domain.Snapshot{ID: id, TakenAt: oldest, Dumps: dumps, Recovered: true}
	}
	snap := *record
	snap.Dumps = slices.Clone(record.Dumps)
	for i, d := range snap.Dumps {
		f, ok := files[d.Component]
		f.Component, f.PID, f.Missing = d.Component, d.PID, !ok || f.Missing
		snap.Dumps[i] = f
	}
	return snap
}

// Get は port.SnapshotStore を満たす。
func (s *Snapshots) Get(ctx context.Context, id domain.SnapshotID) (domain.Snapshot, error) {
	list, err := s.List(ctx)
	if err != nil {
		return domain.Snapshot{}, err
	}
	i := slices.IndexFunc(list, func(x domain.Snapshot) bool { return x.ID == id })
	if i < 0 {
		return domain.Snapshot{}, notFound(id)
	}
	return list[i], nil
}

func notFound(id domain.SnapshotID) error {
	return fmt.Errorf("agent snapshots: snapshot %q: %w", id, domain.ErrNotFound)
}

// Delete は port.SnapshotStore を満たす。すべての Box から消す。消せない Box があればエラーを返し、残った分は一覧に残る
// （もう一度消せる）。
func (s *Snapshots) Delete(ctx context.Context, id domain.SnapshotID) error {
	boxes := s.allBoxes()
	deleted := make([]bool, len(boxes))
	err := eachBox(boxes, func(i int, b *box) error {
		err := b.agent.DeleteSnapshot(ctx, id)
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrNotReady) {
			return nil
		}
		deleted[i] = err == nil
		return err
	})
	if err != nil {
		return err
	}
	if !slices.Contains(deleted, true) {
		return notFound(id)
	}
	return nil
}

// Open は port.SnapshotReader を満たす。ダンプを持つ Box のエージェントに開かせる。
func (s *Snapshots) Open(ctx context.Context, id domain.SnapshotID, component domain.ComponentName) (port.SnapshotView, error) {
	a, ok := s.byName[component]
	if !ok {
		return nil, fmt.Errorf("agent snapshots: no box has component %q: %w", component, domain.ErrNotFound)
	}
	vid, err := a.OpenSnapshot(ctx, id, component)
	if err != nil {
		return nil, err
	}
	return boxagent.RemoteView(a, vid), nil
}
