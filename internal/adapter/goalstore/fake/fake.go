// Package fake は port.GoalStore のフェイク実装。ゴールをメモリに持つ。
package fake

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

var _ port.GoalStore = (*Store)(nil)

// Store はゴールをメモリに持つ。ゼロ値で使える。
type Store struct {
	mu    sync.Mutex
	goals map[domain.GoalID]saved
	ids   int
	seq   int
	// broken は、Break で読めなくしたゴールと、その理由。
	broken map[domain.GoalID]error
	// Now は Create と Update が使う時刻。nil なら time.Now。
	Now func() time.Time
}

// saved は残したゴールと、最後に残した順（同じ時刻のゴールを並べるため）。
type saved struct {
	goal domain.Goal
	seq  int
}

// New は空の保存先を返す。
func New() *Store { return &Store{} }

// Break は、残してあるゴール id を、理由 err で読めないものにする（テスト用。ファイルが壊れたときの代わり）。
func (s *Store) Break(id domain.GoalID, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.broken == nil {
		s.broken = map[domain.GoalID]error{}
	}
	s.broken[id] = err
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) Create(_ context.Context, g domain.Goal) (domain.GoalID, error) {
	if err := g.Validate(); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids++
	g = g.Clone()
	g.ID = domain.GoalID("goal-" + strconv.Itoa(s.ids))
	g.CreatedAt = s.now()
	g.UpdatedAt = g.CreatedAt
	s.put(g)
	return g.ID, nil
}

func (s *Store) Get(_ context.Context, id domain.GoalID) (domain.Goal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.goals[id]
	if !ok {
		return domain.Goal{}, fmt.Errorf("goal %s: %w", id, domain.ErrNotFound)
	}
	if err := s.broken[id]; err != nil {
		return domain.Goal{}, err
	}
	return v.goal.Clone(), nil
}

func (s *Store) List(context.Context) ([]domain.Goal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := make([]saved, 0, len(s.goals))
	var unreadable []domain.Unreadable
	for id, v := range s.goals {
		if err := s.broken[id]; err != nil {
			unreadable = append(unreadable, domain.Unreadable{Kind: domain.UnreadableGoal, ID: string(id), Err: err})
			continue
		}
		all = append(all, v)
	}
	slices.SortFunc(all, func(a, b saved) int {
		return cmp.Or(b.goal.UpdatedAt.Compare(a.goal.UpdatedAt), cmp.Compare(b.seq, a.seq))
	})
	out := make([]domain.Goal, len(all))
	for i, v := range all {
		out[i] = v.goal.Clone()
	}
	return out, domain.NewUnreadableError(unreadable)
}

func (s *Store) Update(_ context.Context, g domain.Goal) error {
	if err := g.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.goals[g.ID]
	if !ok {
		return fmt.Errorf("goal %s: %w", g.ID, domain.ErrNotFound)
	}
	if err := s.broken[g.ID]; err != nil {
		return err
	}
	g = g.Clone()
	g.CreatedAt = old.goal.CreatedAt
	g.UpdatedAt = s.now()
	s.put(g)
	return nil
}

func (s *Store) Delete(_ context.Context, id domain.GoalID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.goals[id]; !ok {
		return fmt.Errorf("goal %s: %w", id, domain.ErrNotFound)
	}
	delete(s.goals, id)
	return nil
}

// put は g を残す。s.mu を持って呼ぶ。
func (s *Store) put(g domain.Goal) {
	if s.goals == nil {
		s.goals = map[domain.GoalID]saved{}
	}
	s.seq++
	s.goals[g.ID] = saved{goal: g, seq: s.seq}
}
