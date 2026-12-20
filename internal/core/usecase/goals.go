package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Goals は、ゴールを作り、読み、書き換え、消す（docs/decisions/0023-goal-driven-reading.md、0031-goal-store.md）。
// ゴールを閉じた時刻はここで決める（ID と作った時刻、書き換えた時刻は置き場が決める）。
type Goals struct {
	store port.GoalStore
	now   func() time.Time
	// mu は、Update で前のゴールを読んでから置き換えるまでを、ほかの Update と混ぜないようにする。
	mu sync.Mutex
}

// GoalsConfig は Goals の入力。
type GoalsConfig struct {
	Store port.GoalStore
	// Now は、ゴールを閉じた時刻にする今の時刻。nil なら time.Now。
	Now func() time.Time
}

// NewGoals は Goals を作る。Store は要る。
func NewGoals(cfg GoalsConfig) (*Goals, error) {
	if cfg.Store == nil {
		return nil, errors.New("goals: store is required")
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Goals{store: cfg.Store, now: now}, nil
}

// GoalChange は、ゴールを作るか書き換えるときに渡す中身。Goal の ID、ClosedAt、CreatedAt、UpdatedAt は見ない。
type GoalChange struct {
	Goal domain.Goal
	// Closed は、ゴールを閉じるか。閉じた時刻は Goals が決める。
	Closed bool
}

// Create はゴールを残し、その ID を返す。Closed なら今の時刻で閉じたゴールにする。
// ゴールが domain.Goal.Validate を満たさないときはその誤り（domain.ErrInvalidArgument）を返す。
func (s *Goals) Create(ctx context.Context, c GoalChange) (domain.GoalID, error) {
	g := c.Goal.Clone()
	g.ClosedAt = closedAt(time.Time{}, c.Closed, s.now())
	id, err := s.store.Create(ctx, g)
	if err != nil {
		return "", fmt.Errorf("goals: create: %w", err)
	}
	return id, nil
}

// Get はゴールを返す。知らない ID には domain.ErrNotFound を返す。
func (s *Goals) Get(ctx context.Context, id domain.GoalID) (domain.Goal, error) {
	g, err := s.store.Get(ctx, id)
	if err != nil {
		return domain.Goal{}, fmt.Errorf("goals: goal %s: %w", id, err)
	}
	return g, nil
}

// List は、すべてのゴールを書き換えた時刻の新しいものから順に返す（port.GoalStore.List）。
func (s *Goals) List(ctx context.Context) ([]domain.Goal, error) {
	gs, err := s.store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("goals: list: %w", err)
	}
	return gs, nil
}

// Update は、id のゴールを c の中身で置き換える。閉じた時刻は、Closed で前から閉じていれば前のまま、
// 今閉じるなら今の時刻、Closed でなければ消す（開き直す）。ブレークポイントの場所は c を使わず前のままにする（今のゴールの
// ブレークポイントを置く・外すと GoalBreakpoints が書き換える。古い中身で置き換えて、置いた場所と食い違わないように）。
// 知らない ID には domain.ErrNotFound を、
// ゴールが domain.Goal.Validate を満たさないときはその誤り（domain.ErrInvalidArgument）を返す。
func (s *Goals) Update(ctx context.Context, id domain.GoalID, c GoalChange) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, err := s.store.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("goals: goal %s: %w", id, err)
	}
	g := c.Goal.Clone()
	g.ID = id
	g.ClosedAt = closedAt(prev.ClosedAt, c.Closed, s.now())
	g.Breakpoints = prev.Breakpoints
	if err := s.store.Update(ctx, g); err != nil {
		return fmt.Errorf("goals: update %s: %w", id, err)
	}
	return nil
}

// editBreakpoints は、id のゴールのブレークポイントの場所を edit が返したものに置き換える（GoalBreakpoints が使う）。
// edit には写した場所を渡す。知らない ID には domain.ErrNotFound を返す。
func (s *Goals) editBreakpoints(ctx context.Context, id domain.GoalID, edit func([]domain.GoalBreakpoint) []domain.GoalBreakpoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.store.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("goals: goal %s: %w", id, err)
	}
	g.Breakpoints = edit(slices.Clone(g.Breakpoints))
	if err := s.store.Update(ctx, g); err != nil {
		return fmt.Errorf("goals: update %s: %w", id, err)
	}
	return nil
}

// Delete はゴールを消す。結んだトレースやスナップショットは消さない。知らない ID には domain.ErrNotFound を返す。
func (s *Goals) Delete(ctx context.Context, id domain.GoalID) error {
	if err := s.store.Delete(ctx, id); err != nil {
		return fmt.Errorf("goals: delete %s: %w", id, err)
	}
	return nil
}

// closedAt は、ゴールを閉じた時刻を決める。閉じないならゼロ値、前から閉じていれば（prev がゼロ値でなければ）前の時刻、
// 今閉じるなら now を返す。
func closedAt(prev time.Time, closed bool, now time.Time) time.Time {
	switch {
	case !closed:
		return time.Time{}
	case !prev.IsZero():
		return prev
	default:
		return now
	}
}
