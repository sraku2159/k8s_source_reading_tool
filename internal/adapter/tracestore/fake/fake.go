// Package fake は port.TraceStore のフェイク実装。トレースをメモリに持つ。
//
// 保存と読み出しのたびに JSON でコピーを作り、呼び出し側と中身を共有しない。
// そのため、ファイルなどに保存する実装と同じく、時刻のモノトニックな読みは保存されない。
package fake

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

type record struct {
	seq int
	// broken は、Break で読めなくした理由。読めるなら nil。
	broken error
	trace  domain.Trace
	values map[domain.StepID]domain.StepValues
}

// Backend は保存先。同じ Backend を指す Store どうしは、同じトレースを読み書きする。
type Backend struct {
	mu      sync.Mutex
	nextSeq int
	traces  map[domain.TraceID]*record
}

// Store は port.TraceStore のフェイク実装。
type Store struct {
	backend *Backend
}

var _ port.TraceStore = (*Store)(nil)

// New は新しい保存先を持つ Store を返す。
func New() *Store {
	return &Store{backend: &Backend{traces: map[domain.TraceID]*record{}}}
}

// Break は、残してあるトレース id を、理由 err で読めないものにする（テスト用。ファイルが壊れたときの代わり）。知らない ID なら
// 何もしない。
func (s *Store) Break(id domain.TraceID, err error) {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	if r, ok := b.traces[id]; ok {
		r.broken = err
	}
}

func (r *record) unreadable() domain.Unreadable {
	return domain.Unreadable{Kind: domain.UnreadableTrace, ID: string(r.trace.ID), Err: r.broken}
}

// Reopen は、同じ保存先を読む新しい Store を返す。
func (s *Store) Reopen() *Store { return &Store{backend: s.backend} }

func deepCopy[T any](v T) T {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("fake trace store: marshal: %v", err))
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		panic(fmt.Sprintf("fake trace store: unmarshal: %v", err))
	}
	return out
}

func (b *Backend) get(id domain.TraceID) (*record, error) {
	r, ok := b.traces[id]
	if !ok {
		return nil, fmt.Errorf("fake trace store: trace %q: %w", id, domain.ErrNotFound)
	}
	return r, nil
}

// Create は port.TraceStore を満たす。
func (s *Store) Create(_ context.Context, header domain.TraceHeader) (domain.TraceID, error) {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextSeq++
	id := domain.TraceID(fmt.Sprintf("trace-%d", b.nextSeq))
	b.traces[id] = &record{
		seq:    b.nextSeq,
		trace:  domain.Trace{ID: id, Header: deepCopy(header)},
		values: map[domain.StepID]domain.StepValues{},
	}
	return id, nil
}

// AppendStep は port.TraceStore を満たす。
func (s *Store) AppendStep(_ context.Context, id domain.TraceID, step domain.Step, values domain.StepValues) error {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.get(id)
	if err != nil {
		return err
	}
	if r.trace.Result != nil {
		return fmt.Errorf("fake trace store: trace %q: %w", id, domain.ErrTraceFinished)
	}
	r.trace.Steps = append(r.trace.Steps, deepCopy(step))
	r.values[step.ID] = deepCopy(values)
	return nil
}

// AppendSnapshot は port.TraceStore を満たす。
func (s *Store) AppendSnapshot(_ context.Context, id domain.TraceID, mark domain.SnapshotMark) error {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.get(id)
	if err != nil {
		return err
	}
	if r.trace.Result != nil {
		return fmt.Errorf("fake trace store: trace %q: %w", id, domain.ErrTraceFinished)
	}
	r.trace.Snapshots = append(r.trace.Snapshots, deepCopy(mark))
	return nil
}

// AppendRestart は port.TraceStore を満たす。
func (s *Store) AppendRestart(_ context.Context, id domain.TraceID, mark domain.RestartMark) error {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.get(id)
	if err != nil {
		return err
	}
	if r.trace.Result != nil {
		return fmt.Errorf("fake trace store: trace %q: %w", id, domain.ErrTraceFinished)
	}
	r.trace.Restarts = append(r.trace.Restarts, deepCopy(mark))
	return nil
}

// AppendAccess は port.TraceStore を満たす。
func (s *Store) AppendAccess(_ context.Context, id domain.TraceID, access domain.TraceAccess) error {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.get(id)
	if err != nil {
		return err
	}
	if r.trace.Result != nil {
		return fmt.Errorf("fake trace store: trace %q: %w", id, domain.ErrTraceFinished)
	}
	r.trace.Accesses = append(r.trace.Accesses, deepCopy(access))
	return nil
}

// AppendLoss は port.TraceStore を満たす。
func (s *Store) AppendLoss(_ context.Context, id domain.TraceID, loss domain.TraceLoss) error {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.get(id)
	if err != nil {
		return err
	}
	if r.trace.Result != nil {
		return fmt.Errorf("fake trace store: trace %q: %w", id, domain.ErrTraceFinished)
	}
	r.trace.Losses = append(r.trace.Losses, loss)
	return nil
}

// AppendCaptureDeletion は port.TraceStore を満たす。完了したトレースにも足す。
func (s *Store) AppendCaptureDeletion(_ context.Context, id domain.TraceID, deletion domain.CaptureDeletion) error {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.get(id)
	if err != nil {
		return err
	}
	r.trace.CaptureDeletions = append(r.trace.CaptureDeletions, deletion)
	return nil
}

// Finish は port.TraceStore を満たす。
func (s *Store) Finish(_ context.Context, id domain.TraceID, result domain.TraceResult) error {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.get(id)
	if err != nil {
		return err
	}
	if r.trace.Result != nil {
		return fmt.Errorf("fake trace store: trace %q: %w", id, domain.ErrTraceFinished)
	}
	res := deepCopy(result)
	r.trace.Result = &res
	return nil
}

// Get は port.TraceStore を満たす。
func (s *Store) Get(_ context.Context, id domain.TraceID) (domain.Trace, error) {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.get(id)
	if err != nil {
		return domain.Trace{}, err
	}
	if r.broken != nil {
		return domain.Trace{}, domain.NewUnreadableError([]domain.Unreadable{r.unreadable()})
	}
	return deepCopy(r.trace), nil
}

// List は port.TraceStore を満たす。
func (s *Store) List(_ context.Context, filter domain.TraceFilter) ([]domain.TraceSummary, error) {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	records := make([]*record, 0, len(b.traces))
	var unreadable []domain.Unreadable
	for _, r := range b.traces {
		if r.broken != nil {
			unreadable = append(unreadable, r.unreadable())
			continue
		}
		if filter.Matches(r.trace.Summarize()) {
			records = append(records, r)
		}
	}
	slices.SortFunc(records, func(x, y *record) int {
		if c := y.trace.Header.StartedAt.Compare(x.trace.Header.StartedAt); c != 0 {
			return c
		}
		return y.seq - x.seq
	})
	out := make([]domain.TraceSummary, len(records))
	for i, r := range records {
		out[i] = deepCopy(r.trace.Summarize())
	}
	return out, domain.NewUnreadableError(unreadable)
}

// LoadValues は port.TraceStore を満たす。
func (s *Store) LoadValues(_ context.Context, id domain.TraceID, step domain.StepID) (domain.StepValues, error) {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	r, err := b.get(id)
	if err != nil {
		return domain.StepValues{}, err
	}
	v, ok := r.values[step]
	if !ok {
		return domain.StepValues{}, fmt.Errorf("fake trace store: step %q of trace %q: %w", step, id, domain.ErrNotFound)
	}
	return deepCopy(v), nil
}

// Delete は port.TraceStore を満たす。
func (s *Store) Delete(_ context.Context, id domain.TraceID) error {
	b := s.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, err := b.get(id); err != nil {
		return err
	}
	delete(b.traces, id)
	return nil
}
