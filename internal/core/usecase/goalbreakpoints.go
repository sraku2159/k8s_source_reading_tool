package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// GoalBreakpoints は、今のゴールを持ち、動いているクラスタのブレークポイントを今のゴールの場所と結ぶ
// （docs/decisions/0031-goal-store.md の「ゴールを切り替えたときのブレークポイント」の案B）。ゴールを開くと、
// ブレークポイントをそのゴールの場所に置き直す。今のゴールがあるあいだは、ブレークポイントを置く・外すと、今のゴールの
// 場所も一緒に書き換える。今のゴールはメモリにだけ持ち、起動し直すと消える。
//
// 置く・外す以外の操作（一覧、止まった位置、スタック、値、続き）は、そのまま Breakpoints に渡す。
type GoalBreakpoints struct {
	goals       *Goals
	breakpoints *Breakpoints

	// mu は current を守り、ゴールを開く、置く、外すを1つずつ行う（置いた場所とゴールの記録を食い違わせないため）。
	mu      sync.Mutex
	current domain.GoalID
}

// GoalBreakpointsConfig は GoalBreakpoints の入力。
type GoalBreakpointsConfig struct {
	Goals       *Goals
	Breakpoints *Breakpoints
}

// NewGoalBreakpoints は GoalBreakpoints を作る。Goals と Breakpoints は要る。
func NewGoalBreakpoints(cfg GoalBreakpointsConfig) (*GoalBreakpoints, error) {
	switch {
	case cfg.Goals == nil:
		return nil, errors.New("goal breakpoints: missing Goals")
	case cfg.Breakpoints == nil:
		return nil, errors.New("goal breakpoints: missing Breakpoints")
	}
	return &GoalBreakpoints{goals: cfg.Goals, breakpoints: cfg.Breakpoints}, nil
}

// OpenedGoal は、開いたゴールと、置き直したブレークポイント。
type OpenedGoal struct {
	Goal domain.Goal
	// Breakpoints は、ゴールの場所のブレークポイント。ゴールの場所の順。動いていないコンポーネントの場所と、今置けなかった
	// 場所も、覚えて入れる（Clear で外すと、ゴールからも外れる）。
	Breakpoints []BreakpointInfo
	// Failed は、今置けなかったゴールの場所と、その誤り。
	Failed []BreakpointPlaceError
}

// Open は、id のゴールを今のゴールにし、ブレークポイントをそのゴールの場所に置き直す（Breakpoints.Replace）。
// 知らない ID には domain.ErrNotFound を返し、今のゴールもブレークポイントも変えない。
func (g *GoalBreakpoints) Open(ctx context.Context, id domain.GoalID) (OpenedGoal, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	goal, err := g.goals.Get(ctx, id)
	if err != nil {
		return OpenedGoal{}, fmt.Errorf("open goal: %w", err)
	}
	infos, failed := g.breakpoints.Replace(ctx, goal.Breakpoints)
	g.current = id
	return OpenedGoal{Goal: goal, Breakpoints: infos, Failed: failed}, nil
}

// Current は今のゴールを返す。今のゴールがない（開いていない、消された）ときは false を返す。
func (g *GoalBreakpoints) Current(ctx context.Context) (domain.Goal, bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.current == "" {
		return domain.Goal{}, false, nil
	}
	goal, err := g.goals.Get(ctx, g.current)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		g.current = ""
		return domain.Goal{}, false, nil
	case err != nil:
		return domain.Goal{}, false, fmt.Errorf("current goal: %w", err)
	}
	return goal, true, nil
}

// Set は、今のゴールがなければ Breakpoints.Set でブレークポイントを置く。今のゴールがあれば Breakpoints.Prepare で置き
// （動いていないコンポーネントの場所は、覚えて準備中で返す）、その場所をゴールに足す（同じ場所が前からあれば足さない）。
// ゴールを書き換えられなければ、置いたブレークポイントを外して誤りを返す。今のゴールが消されていたら、今のゴールを
// なくして置くだけにする（動いていないコンポーネントの場所も、覚えたままにする）。
func (g *GoalBreakpoints) Set(ctx context.Context, component domain.ComponentName, loc domain.Location) (BreakpointInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	set := g.breakpoints.Set
	if g.current != "" {
		set = g.breakpoints.Prepare
	}
	info, err := set(ctx, component, loc)
	if err != nil || g.current == "" {
		return info, err
	}
	place := domain.GoalBreakpoint{Component: component, Location: loc}
	err = g.goals.editBreakpoints(ctx, g.current, func(bps []domain.GoalBreakpoint) []domain.GoalBreakpoint {
		if slices.Contains(bps, place) {
			return bps
		}
		return append(bps, place)
	})
	if err := g.forgetIfDeleted(err); err != nil {
		if cerr := g.breakpoints.Clear(ctx, info.ID); cerr != nil {
			err = errors.Join(err, fmt.Errorf("clear the breakpoint again: %w", cerr))
		}
		return BreakpointInfo{}, fmt.Errorf("set breakpoint: record it in goal %s: %w", g.current, err)
	}
	return info, nil
}

// Clear は Breakpoints.Clear でブレークポイントを外し、今のゴールがあれば、その場所をゴールから外す（同じ場所に
// ほかのブレークポイントが残っていれば外さない）。ゴールを書き換えられなければ誤りを返す（ブレークポイントは外れたままで、
// ゴールを開き直すと、また置かれる）。今のゴールが消されていたら、今のゴールをなくして外すだけにする。
func (g *GoalBreakpoints) Clear(ctx context.Context, id domain.BreakpointID) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	before := g.breakpoints.List()
	if err := g.breakpoints.Clear(ctx, id); err != nil || g.current == "" {
		return err
	}
	place, remains := clearedPlace(before, id)
	if remains {
		return nil
	}
	err := g.goals.editBreakpoints(ctx, g.current, func(bps []domain.GoalBreakpoint) []domain.GoalBreakpoint {
		return slices.DeleteFunc(bps, func(b domain.GoalBreakpoint) bool { return b == place })
	})
	if err := g.forgetIfDeleted(err); err != nil {
		return fmt.Errorf("clear breakpoint %s: remove it from goal %s: %w", id, g.current, err)
	}
	return nil
}

// clearedPlace は、before のうち id のブレークポイントの場所と、同じ場所にほかのブレークポイントがあるかを返す。
func clearedPlace(before []BreakpointInfo, id domain.BreakpointID) (domain.GoalBreakpoint, bool) {
	var place domain.GoalBreakpoint
	for _, b := range before {
		if b.ID == id {
			place = domain.GoalBreakpoint{Component: b.Component, Location: b.Location}
		}
	}
	remains := slices.ContainsFunc(before, func(b BreakpointInfo) bool {
		return b.ID != id && b.Component == place.Component && b.Location == place.Location
	})
	return place, remains
}

// forgetIfDeleted は、今のゴールが消されていた（domain.ErrNotFound）なら今のゴールをなくして nil を返し、ほかの誤りは
// そのまま返す（mu を持って呼ぶ）。
func (g *GoalBreakpoints) forgetIfDeleted(err error) error {
	if errors.Is(err, domain.ErrNotFound) {
		g.current = ""
		return nil
	}
	return err
}

// List は Breakpoints.List を返す。
func (g *GoalBreakpoints) List() []BreakpointInfo { return g.breakpoints.List() }

// Stops は Breakpoints.Stops を返す。
func (g *GoalBreakpoints) Stops() []BreakpointStop { return g.breakpoints.Stops() }

// Stack は Breakpoints.Stack を返す。
func (g *GoalBreakpoints) Stack(ctx context.Context, component domain.ComponentName, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	return g.breakpoints.Stack(ctx, component, depth)
}

// LoadValue は Breakpoints.LoadValue を返す。
func (g *GoalBreakpoints) LoadValue(ctx context.Context, component domain.ComponentName, ref domain.ValueRef) (domain.Value, error) {
	return g.breakpoints.LoadValue(ctx, component, ref)
}

// Continue は Breakpoints.Continue を返す。
func (g *GoalBreakpoints) Continue(ctx context.Context, component domain.ComponentName) error {
	return g.breakpoints.Continue(ctx, component)
}
