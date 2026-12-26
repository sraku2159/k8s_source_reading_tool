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
//
// Probes を渡すと、観測する箇所も今のゴールと結ぶ（0031 の「観測する箇所をゴールごとに持つ形」）。ゴールを開くと、重ねる内容を
// そのゴールのものに入れ替え、記録の途中ならすぐ反映する。今のゴールがあるあいだの足す・外す・戻すは GoalProbeEditor が
// 今のゴールに残す。今のゴールを1つの排他で守るので、ゴールを開くことと足す・外すが混ざらない。
type GoalBreakpoints struct {
	goals       *Goals
	breakpoints *Breakpoints
	probes      *ProbeEditor

	// mu は current を守り、ゴールを開く、置く、外すを1つずつ行う（置いた場所とゴールの記録を食い違わせないため）。
	mu      sync.Mutex
	current domain.GoalID
}

// GoalBreakpointsConfig は GoalBreakpoints の入力。
type GoalBreakpointsConfig struct {
	Goals       *Goals
	Breakpoints *Breakpoints
	// Probes は、記録に使う観測する箇所を変える interface（任意）。渡さなければ、ゴールを開いても観測する箇所は変えない。
	Probes *ProbeEditor
}

// NewGoalBreakpoints は GoalBreakpoints を作る。Goals と Breakpoints は要る。
func NewGoalBreakpoints(cfg GoalBreakpointsConfig) (*GoalBreakpoints, error) {
	switch {
	case cfg.Goals == nil:
		return nil, errors.New("goal breakpoints: missing Goals")
	case cfg.Breakpoints == nil:
		return nil, errors.New("goal breakpoints: missing Breakpoints")
	}
	return &GoalBreakpoints{goals: cfg.Goals, breakpoints: cfg.Breakpoints, probes: cfg.Probes}, nil
}

// GoalOpenOptions は、Open に渡す任意の指定。
type GoalOpenOptions struct {
	// DiscardUnsavedProbes は、今のゴールがないときに足した・外した観測する箇所（どのゴールにも残していない分）が
	// あっても、外して開くこと。false なら、外れる分があるときは開かずに *UnsavedProbesError を返す（本人の決め:
	// 「消える前に出す」）。
	DiscardUnsavedProbes bool
}

// UnsavedProbesError は、ゴールを開くと、どのゴールにも残していない観測する箇所の変更が外れるので開かなかったこと。
type UnsavedProbesError struct {
	// Probes は、外れる分（足した定義と外した組み込みの ID）。
	Probes domain.GoalProbes
}

func (e *UnsavedProbesError) Error() string {
	return fmt.Sprintf("opening the goal would drop %d added and %d removed probes that no goal keeps", len(e.Probes.Added), len(e.Probes.Removed))
}

// OpenedGoal は、開いたゴールと、置き直したブレークポイント。
type OpenedGoal struct {
	Goal domain.Goal
	// Breakpoints は、ゴールの場所のブレークポイント。ゴールの場所の順。動いていないコンポーネントの場所と、今置けなかった
	// 場所も、覚えて入れる（Clear で外すと、ゴールからも外れる）。
	Breakpoints []BreakpointInfo
	// Failed は、今置けなかったゴールの場所と、そのエラー。
	Failed []BreakpointPlaceError
	// ProbesNotApplied は、観測する箇所をゴールのものに入れ替えたが、記録の途中のトレースに反映できなかったエラー
	// （ErrProbesNotApplied を包む）。入れ替えたものは次に記録を始めるときから効く（追跡の方式が断った定義は、直すまで観測しない）。反映できたか、記録の途中でなければ nil。
	ProbesNotApplied error
}

// Open は、id のゴールを今のゴールにし、ブレークポイントをそのゴールの場所に置き直す（Breakpoints.Replace）。Probes を
// 渡していれば、観測する箇所もそのゴールのものに入れ替える。今のゴールがなく、どのゴールにも残していない観測する箇所の
// 変更があるときは、opts.DiscardUnsavedProbes でなければ開かずに *UnsavedProbesError を返す。
// 知らない ID には domain.ErrNotFound を返し、今のゴールもブレークポイントも観測する箇所も変えない。
func (g *GoalBreakpoints) Open(ctx context.Context, id domain.GoalID, opts GoalOpenOptions) (OpenedGoal, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	goal, err := g.goals.Get(ctx, id)
	if err != nil {
		return OpenedGoal{}, fmt.Errorf("open goal: %w", err)
	}
	if err := g.checkUnsavedProbes(ctx, opts); err != nil {
		return OpenedGoal{}, err
	}
	var notApplied error
	if g.probes != nil {
		if err := g.probes.overrides.Replace(goal.Probes); err != nil {
			return OpenedGoal{}, fmt.Errorf("open goal %s: probes: %w", id, err)
		}
		notApplied = g.probes.apply(ctx, fmt.Sprintf("open goal %s", id))
	}
	infos, failed := g.breakpoints.Replace(ctx, goal.Breakpoints)
	g.current = id
	return OpenedGoal{Goal: goal, Breakpoints: infos, Failed: failed, ProbesNotApplied: notApplied}, nil
}

// Leave は、今のゴールをやめる。置いたブレークポイントを外し、Probes を渡していれば観測する箇所を組み込みのものに戻す。どちらも
// ゴールには残したままなので、Open でまた置き直せる。今のゴールがなければ、何も外さずに nil を返す。記録の途中のトレースに
// 反映できなければ、やめたうえで ErrProbesNotApplied を包むエラーを返す。
func (g *GoalBreakpoints) Leave(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.current == "" {
		return nil
	}
	var notApplied error
	if g.probes != nil {
		if err := g.probes.overrides.Replace(domain.GoalProbes{}); err != nil {
			return fmt.Errorf("leave goal %s: probes: %w", g.current, err)
		}
		notApplied = g.probes.apply(ctx, fmt.Sprintf("leave goal %s", g.current))
	}
	g.breakpoints.Replace(ctx, nil)
	g.current = ""
	return notApplied
}

// checkUnsavedProbes は、今のゴールがなく（消されていたときも含む）、どのゴールにも残していない観測する箇所の変更が
// あれば、opts.DiscardUnsavedProbes でない限り *UnsavedProbesError を返す（mu を持って呼ぶ）。
func (g *GoalBreakpoints) checkUnsavedProbes(ctx context.Context, opts GoalOpenOptions) error {
	if g.probes == nil || opts.DiscardUnsavedProbes {
		return nil
	}
	if g.current != "" {
		if _, err := g.goals.Get(ctx, g.current); !errors.Is(err, domain.ErrNotFound) {
			// 今のゴールがあれば、変更はそのゴールに残してある。読めないエラーは、ここでは確かめずに開く。
			return nil
		}
	}
	if unsaved := g.probes.overrides.Overlay(); !unsaved.IsZero() {
		return &UnsavedProbesError{Probes: unsaved}
	}
	return nil
}

// withCurrent は、mu を持って、今のゴールの ID（なければ空）で f を呼ぶ。f が forget を返したら（今のゴールが消されていた）、
// 今のゴールをなくす。GoalProbeEditor が、足す・外すとゴールに残すことを1つの操作にするのに使う。
func (g *GoalBreakpoints) withCurrent(f func(id domain.GoalID) (forget bool, err error)) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	forget, err := f(g.current)
	if forget {
		g.current = ""
	}
	return err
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
// ゴールを書き換えられなければ、置いたブレークポイントを外してエラーを返す。今のゴールが消されていたら、今のゴールを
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
// ほかのブレークポイントが残っていれば外さない）。ゴールを書き換えられなければエラーを返す（ブレークポイントは外れたままで、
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

// forgetIfDeleted は、今のゴールが消されていた（domain.ErrNotFound）なら今のゴールをなくして nil を返し、ほかのエラーは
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
