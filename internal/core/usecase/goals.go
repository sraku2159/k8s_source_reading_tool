package usecase

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Goals は、ゴールを作り、読み、書き換え、消す（docs/decisions/0023-goal-driven-reading.md、0031-goal-store.md）。
// ゴールを閉じた時刻はここで決める（ID と作った時刻、書き換えた時刻は保存先が決める）。
type Goals struct {
	store       port.GoalStore
	concurrency GoalConcurrency
	now         func() time.Time
	random      io.Reader
	notes       *Notes
	// mu は、Update で前のゴールを読み、バージョンを比べて置き換えるまでを、ほかの書き換えと混ぜないようにする。
	mu sync.Mutex
}

// GoalsConfig は Goals の入力。
type GoalsConfig struct {
	Store port.GoalStore
	// Concurrency は、同じゴールへの書き換えが重なったときの扱い。nil なら CASGoals（楽観ロック）。
	Concurrency GoalConcurrency
	// Now は、ゴールを閉じた時刻にする今の時刻。nil なら time.Now。
	Now func() time.Time
	// Random はサブゴールの ID を作る乱数。nil なら crypto/rand。
	Random io.Reader
	// Notes は独立したメモ（docs/decisions/0043-notes.md）。ゴールを消すときに、そのゴールに付いている先を外し、MoveNotes で
	// ゴールの中のメモをコピーする。nil なら、どちらもしない。
	Notes *Notes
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
	concurrency := cfg.Concurrency
	if concurrency == nil {
		concurrency = CASGoals{}
	}
	random := cfg.Random
	if random == nil {
		random = rand.Reader
	}
	return &Goals{store: cfg.Store, concurrency: concurrency, now: now, random: random, notes: cfg.Notes}, nil
}

// GoalChange は、ゴールを作るか書き換えるときに渡す中身。Goal の ID、ClosedAt、CreatedAt、UpdatedAt は見ない。
type GoalChange struct {
	Goal domain.Goal
	// Closed は、ゴールを閉じるか。閉じた時刻は Goals が決める。
	Closed bool
}

// Create はゴールを残し、その ID を返す。Closed なら今の時刻で閉じたゴールにする。
// ゴールが domain.Goal.Validate を満たさないときはそのエラー（domain.ErrInvalidArgument）を返す。
func (s *Goals) Create(ctx context.Context, c GoalChange) (domain.GoalID, error) {
	g := c.Goal.Clone()
	g.ClosedAt = closedAt(time.Time{}, c.Closed, s.now())
	g.NotesMoved = false
	g, err := s.withSubgoalIDs(g)
	if err != nil {
		return "", fmt.Errorf("goals: create: %w", err)
	}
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

// List は、すべてのゴールを書き換えた時刻の新しいものから順に返す（port.GoalStore.List）。読めないゴールがあれば、読めたゴールを
// *domain.UnreadableError と一緒に返す。
func (s *Goals) List(ctx context.Context) ([]domain.Goal, error) {
	gs, err := s.store.List(ctx)
	if err != nil {
		return gs, fmt.Errorf("goals: list: %w", err)
	}
	return gs, nil
}

// Revision は、g を読んだ読み手に渡すバージョンを返す。Update にはこのバージョンを添える。
func (s *Goals) Revision(g domain.Goal) GoalRevision {
	return s.concurrency.Revision(g)
}

// Update は、base のバージョンを読んで作った c の中身で、id のゴールを置き換える。base のあとでほかの書き換えが入っていたときの扱いは
// GoalConcurrency が決める（CASGoals なら書き換えずに domain.ErrConflict を返す）。閉じた時刻は、Closed で前から閉じていれば前のまま、
// 今閉じるなら今の時刻、Closed でなければ消す（開き直す）。ブレークポイントの場所、スナップショット、トレース、観測する箇所、
// 独立したメモにコピーし終えたゴールの中のメモは c を使わず前のままにする（今のゴールのブレークポイントを置く・外すと
// GoalBreakpoints が、スナップショットを取る・消すと Snapshotting と SnapshotCatalog が、ゴールを添えて記録を始めるか、記録済みの
// トレースを足すと AddTrace が書き換える。観測する箇所も、今のゴールで足す・外すと書き換える。古い中身で置き換えて、置いた場所や
// 目録、記録したトレース、記録に使う定義と食い違わないように）。知らない ID には domain.ErrNotFound を、ゴールが
// domain.Goal.Validate を満たさないときはそのエラー（domain.ErrInvalidArgument）を返す。
func (s *Goals) Update(ctx context.Context, id domain.GoalID, base GoalRevision, c GoalChange) error {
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
	g.Snapshots = prev.Snapshots
	g.Traces = prev.Traces
	g.Probes = prev.Probes
	g = keepMovedNotes(prev, g)
	if g, err = s.withSubgoalIDs(g); err != nil {
		return fmt.Errorf("goals: update %s: %w", id, err)
	}
	g, err = s.concurrency.Merge(base, prev, g)
	if err != nil {
		return fmt.Errorf("goals: update %s: %w", id, err)
	}
	if err := s.store.Update(ctx, g); err != nil {
		return fmt.Errorf("goals: update %s: %w", id, err)
	}
	return nil
}

// edit は、id のゴールを f が返したものに置き換える。Update と違いバージョンを比べない。UpdateGoal では書き換えない項目
// （ブレークポイントの場所、スナップショット、トレース、観測する箇所）を書き換えるのに使う。f にはコピーしたゴールを渡す。
// 知らない ID には domain.ErrNotFound を返す。
func (s *Goals) edit(ctx context.Context, id domain.GoalID, f func(domain.Goal) domain.Goal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.store.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("goals: goal %s: %w", id, err)
	}
	if err := s.store.Update(ctx, f(g.Clone())); err != nil {
		return fmt.Errorf("goals: update %s: %w", id, err)
	}
	return nil
}

// editBreakpoints は、id のゴールのブレークポイントの場所を f が返したものに置き換える（GoalBreakpoints が使う）。f にはコピーした場所を
// 渡す。知らない ID には domain.ErrNotFound を返す。
func (s *Goals) editBreakpoints(ctx context.Context, id domain.GoalID, f func([]domain.GoalBreakpoint) []domain.GoalBreakpoint) error {
	return s.edit(ctx, id, func(g domain.Goal) domain.Goal {
		g.Breakpoints = f(g.Breakpoints)
		return g
	})
}

// editProbes は、id のゴールの観測する箇所を p に置き換える（GoalProbeEditor が使う）。バージョン（Revision）は変わらない。
// 知らない ID には domain.ErrNotFound を返す。
func (s *Goals) editProbes(ctx context.Context, id domain.GoalID, p domain.GoalProbes) error {
	return s.edit(ctx, id, func(g domain.Goal) domain.Goal {
		g.Probes = p.Clone()
		return g
	})
}

// addSnapshot は、id のゴールにスナップショット snap を足す（Snapshotting が使う）。同じ ID が前からあれば足さない。
// 知らない ID には domain.ErrNotFound を返す。
func (s *Goals) addSnapshot(ctx context.Context, id domain.GoalID, snap domain.SnapshotID) error {
	return s.edit(ctx, id, func(g domain.Goal) domain.Goal {
		g.Snapshots = withID(g.Snapshots, snap)
		return g
	})
}

// AddTrace は、id のゴールにトレース trace を足す。ゴールを添えて記録を始めた操作（送信と記録の開始）が始めたトレースか
// 記録の途中のトレースを足すのと、記録済みのトレースをあとから足すのに使う（docs/decisions/0031-goal-store.md の
// 「トレースをゴールに結ぶ」）。同じ ID が前からあれば足さない。バージョン（Revision）は変わらない。知らない ID には
// domain.ErrNotFound を返す。
func (s *Goals) AddTrace(ctx context.Context, id domain.GoalID, trace domain.TraceID) error {
	return s.edit(ctx, id, func(g domain.Goal) domain.Goal {
		g.Traces = withID(g.Traces, trace)
		return g
	})
}

// forgetSnapshot は、snap を持つすべてのゴールから snap を外す（SnapshotCatalog がスナップショットを消したあとに使う）。
// 外す途中でほかに消されたゴールは飛ばす。読めないゴールは書き換えない（あとで読めるようになって snap が残っていても、目録にない
// スナップショットは画面に出ない）。書き換えられなかったゴールがあれば、ほかのゴールは書き換えたうえで、そのエラーをまとめて返す。
func (s *Goals) forgetSnapshot(ctx context.Context, snap domain.SnapshotID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	gs, _, err := domain.SplitUnreadable(s.store.List(ctx))
	if err != nil {
		return fmt.Errorf("goals: list: %w", err)
	}
	var errs []error
	for _, g := range gs {
		if !slices.Contains(g.Snapshots, snap) {
			continue
		}
		g = g.Clone()
		g.Snapshots = withoutID(g.Snapshots, snap)
		if err := s.store.Update(ctx, g); err != nil && !errors.Is(err, domain.ErrNotFound) {
			errs = append(errs, fmt.Errorf("goals: forget snapshot %s in %s: %w", snap, g.ID, err))
		}
	}
	return errors.Join(errs...)
}

// withID は、ids の後ろに id を足したものを返す。id が前からあれば ids をコピーしたものを返す。ids は書き換えない。
func withID[ID comparable](ids []ID, id ID) []ID {
	if slices.Contains(ids, id) {
		return slices.Clone(ids)
	}
	return append(slices.Clone(ids), id)
}

// withoutID は、ids から id を除いたものを返す。ids は書き換えない。
func withoutID[ID comparable](ids []ID, id ID) []ID {
	return slices.DeleteFunc(slices.Clone(ids), func(x ID) bool { return x == id })
}

// withSubgoalIDs は ID のないサブゴールに新しい ID を付けたゴールを返す。消したサブゴールの ID を使い回して、そこに付いていたメモが
// 別のサブゴールに出ることのないように、乱数で決める。
func (s *Goals) withSubgoalIDs(g domain.Goal) (domain.Goal, error) {
	g = g.Clone()
	for i := range g.Subgoals {
		if g.Subgoals[i].ID != "" {
			continue
		}
		var b [8]byte
		if _, err := io.ReadFull(s.random, b[:]); err != nil {
			return domain.Goal{}, fmt.Errorf("make a subgoal ID: %w", err)
		}
		g.Subgoals[i].ID = domain.SubgoalID("sg-" + hex.EncodeToString(b[:]))
	}
	return g, nil
}

// keepMovedNotes は prev のメモを独立したメモにコピーし終えていれば、next の中のメモを prev のものに戻す。コピーし終えたあとは、
// ゴールの中のメモは前のバージョンのツールで読むために残しているだけなので、書き換えない。
func keepMovedNotes(prev, next domain.Goal) domain.Goal {
	next.NotesMoved = prev.NotesMoved
	if !prev.NotesMoved {
		return next
	}
	next.Note, next.StepNotes = prev.Note, prev.StepNotes
	return next
}

// Delete はゴールを消す。結んだトレースやスナップショット、メモは消さない。メモからは、ゴールを消したあとでそのゴールを外す。先に外すと、
// ゴールを消せなかったときに、メモの付いている先だけが失われるため。外せなかったメモは、消えたゴールを指したまま残り、もう一度呼ぶと
// 外れる。知らない ID には domain.ErrNotFound を返す。
func (s *Goals) Delete(ctx context.Context, id domain.GoalID) error {
	err := s.store.Delete(ctx, id)
	if s.notes != nil && (err == nil || errors.Is(err, domain.ErrNotFound)) {
		// ゴールはもうないので、呼び出しが取り消されても、メモから外し終える。
		err = errors.Join(err, s.notes.forgetGoal(context.WithoutCancel(ctx), id))
	}
	if err != nil {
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
