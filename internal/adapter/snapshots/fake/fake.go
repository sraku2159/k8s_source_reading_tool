// Package fake は port.Snapshots のフェイク実装。テストが用意した goroutine とスタックを、取った瞬間のまま覚えて返す。
package fake

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Goroutine は、フェイクのプロセスの中の goroutine と、そのスタックと値。
type Goroutine struct {
	domain.Goroutine
	Stack  []domain.Frame
	Values []domain.FrameValues
	// Refs は LoadValue で開ける値。
	Refs map[domain.ValueRef]domain.Value
}

// Process は、フェイクのプロセスと、ダンプを取ったときに入る goroutine。
type Process struct {
	domain.Process
	Goroutines []Goroutine
}

type process struct {
	Process
	stopped bool
}

type dump struct {
	goroutines map[domain.GoroutineID]Goroutine
}

type stored struct {
	snapshot domain.Snapshot
	dumps    map[domain.ComponentName]dump
}

// Snapshots は port.Snapshots のフェイク実装。
type Snapshots struct {
	mu        sync.Mutex
	processes map[domain.ComponentName]*process
	snapshots map[domain.SnapshotID]*stored
	seq       int
	last      time.Time
}

var _ port.Snapshots = (*Snapshots)(nil)

// New は、processes のダンプを取れる Snapshots を返す。
func New(processes ...Process) *Snapshots {
	s := &Snapshots{processes: map[domain.ComponentName]*process{}, snapshots: map[domain.SnapshotID]*stored{}}
	for _, p := range processes {
		s.processes[p.Component] = &process{Process: p}
	}
	return s
}

// Running は、p が止められたままになっていないことを返す。知らないプロセスには false。
func (s *Snapshots) Running(p domain.Process) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	q, ok := s.processes[p.Component]
	return ok && q.PID == p.PID && !q.stopped
}

// Take は port.Snapshotter.Take。
func (s *Snapshots) Take(_ context.Context, ps []domain.Process) (domain.Snapshot, error) {
	if len(ps) == 0 {
		return domain.Snapshot{}, fmt.Errorf("%w: no processes", domain.ErrInvalidArgument)
	}
	seen := map[domain.ComponentName]bool{}
	for _, p := range ps {
		if seen[p.Component] {
			return domain.Snapshot{}, fmt.Errorf("%w: %s appears twice", domain.ErrInvalidArgument, p.Component)
		}
		seen[p.Component] = true
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	var targets []*process
	for _, p := range ps {
		q, ok := s.processes[p.Component]
		if !ok || q.PID != p.PID {
			return domain.Snapshot{}, fmt.Errorf("%w: %s (PID %d)", domain.ErrNotFound, p.Component, p.PID)
		}
		targets = append(targets, q)
	}
	start := s.now()
	for _, q := range targets {
		q.stopped = true
	}
	st := &stored{dumps: map[domain.ComponentName]dump{}}
	snap := domain.Snapshot{TakenAt: start}
	for _, q := range targets {
		d := dump{goroutines: map[domain.GoroutineID]Goroutine{}}
		for _, g := range q.Goroutines {
			d.goroutines[g.ID] = Goroutine{
				Goroutine: g.Goroutine,
				Stack:     slices.Clone(g.Stack),
				Values:    slices.Clone(g.Values),
				Refs:      maps.Clone(g.Refs),
			}
		}
		st.dumps[q.Component] = d
		// 本物のダンプと同じく、ディスクの使用は見かけの大きさより小さくする（疎なファイル）。
		size := int64(1024 * (1 + len(q.Goroutines)))
		snap.Dumps = append(snap.Dumps, domain.ComponentDump{Component: q.Component, PID: q.PID, Size: size, DiskUsage: size / 8})
	}
	for _, q := range targets {
		q.stopped = false
	}
	snap.Paused = time.Since(start)
	if snap.Paused <= 0 {
		snap.Paused = time.Microsecond
	}
	s.seq++
	snap.ID = domain.SnapshotID(fmt.Sprintf("fake-%d", s.seq))
	st.snapshot = snap
	s.snapshots[snap.ID] = st
	return cloneSnapshot(snap), nil
}

// now は、前のスナップショットより後の時刻を返す。
func (s *Snapshots) now() time.Time {
	t := time.Now().UTC()
	if !t.After(s.last) {
		t = s.last.Add(time.Nanosecond)
	}
	s.last = t
	return t
}

// List は port.SnapshotStore.List。
func (s *Snapshots) List(context.Context) ([]domain.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.Snapshot, 0, len(s.snapshots))
	for _, st := range s.snapshots {
		out = append(out, cloneSnapshot(st.snapshot))
	}
	slices.SortFunc(out, func(a, b domain.Snapshot) int { return b.TakenAt.Compare(a.TakenAt) })
	return out, nil
}

// Get は port.SnapshotStore.Get。
func (s *Snapshots) Get(_ context.Context, id domain.SnapshotID) (domain.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.snapshots[id]
	if !ok {
		return domain.Snapshot{}, fmt.Errorf("%w: snapshot %s", domain.ErrNotFound, id)
	}
	return cloneSnapshot(st.snapshot), nil
}

// Delete は port.SnapshotStore.Delete。
func (s *Snapshots) Delete(_ context.Context, id domain.SnapshotID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.snapshots[id]; !ok {
		return fmt.Errorf("%w: snapshot %s", domain.ErrNotFound, id)
	}
	delete(s.snapshots, id)
	return nil
}

// Open は port.SnapshotReader.Open。
func (s *Snapshots) Open(_ context.Context, id domain.SnapshotID, component domain.ComponentName) (port.SnapshotView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.snapshots[id]
	if !ok {
		return nil, fmt.Errorf("%w: snapshot %s", domain.ErrNotFound, id)
	}
	d, ok := st.dumps[component]
	if !ok {
		return nil, fmt.Errorf("%w: %s is not in snapshot %s", domain.ErrNotFound, component, id)
	}
	return &view{dump: d}, nil
}

func cloneSnapshot(s domain.Snapshot) domain.Snapshot {
	s.Dumps = slices.Clone(s.Dumps)
	return s
}

type view struct {
	mu     sync.Mutex
	dump   dump
	closed bool
}

func (v *view) open() error {
	if v.closed {
		return fmt.Errorf("%w: the dump is closed", domain.ErrNotReady)
	}
	return nil
}

func (v *view) Goroutines(context.Context) ([]domain.Goroutine, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.open(); err != nil {
		return nil, err
	}
	out := make([]domain.Goroutine, 0, len(v.dump.goroutines))
	for _, g := range v.dump.goroutines {
		out = append(out, g.Goroutine)
	}
	slices.SortFunc(out, func(a, b domain.Goroutine) int { return int(a.ID - b.ID) })
	return out, nil
}

func (v *view) Stack(_ context.Context, id domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.open(); err != nil {
		return nil, nil, err
	}
	g, ok := v.dump.goroutines[id]
	if !ok {
		return nil, nil, fmt.Errorf("%w: goroutine %d", domain.ErrNotFound, id)
	}
	frames, values := slices.Clone(g.Stack), slices.Clone(g.Values)
	if depth > 0 && depth < len(frames) {
		frames = frames[:depth]
		if len(values) > depth {
			values = values[:depth]
		}
	}
	return frames, values, nil
}

func (v *view) LoadValue(_ context.Context, ref domain.ValueRef) (domain.Value, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.open(); err != nil {
		return domain.Value{}, err
	}
	for _, g := range v.dump.goroutines {
		if val, ok := g.Refs[ref]; ok {
			return val, nil
		}
	}
	return domain.Value{}, fmt.Errorf("%w: value %s", domain.ErrNotFound, ref)
}

func (v *view) Close(context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.closed = true
	return nil
}
