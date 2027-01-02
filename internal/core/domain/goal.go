package domain

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// GoalID はゴールの ID。保存先（port.GoalStore）が決める。
type GoalID string

// Goal は、読み手が確かめたいこと（docs/decisions/0023-goal-driven-reading.md の 1、保存先は 0031）。
// ブレークポイント、観測する箇所、スナップショットはゴールごとに持つ（0023 の 6）。
type Goal struct {
	ID GoalID
	// Title はゴールの文。空白だけにはできない。
	Title string
	// Object は送る YAML。よくある操作の一覧から選ぶと入り、あとで書き換えられる。空でもよい。
	Object string
	// Subgoals はサブゴール。並べた順に持つ。
	Subgoals []Subgoal
	// Note はゴールのメモ（Markdown）。
	Note string
	// Conclusion は、ゴールを閉じるときに書く一言の結論。
	Conclusion string
	// ClosedAt はゴールを閉じた時刻。開いているゴールはゼロ値。
	ClosedAt time.Time
	// Traces は、このゴールで動かしたトレース。足した順に持つ。
	Traces []TraceID
	// StepNotes はステップごとのメモ。
	StepNotes []StepNote
	// Breakpoints は、このゴールで置くブレークポイント。
	Breakpoints []GoalBreakpoint
	// Snapshots は、このゴールで取ったスナップショット。足した順に持つ。
	Snapshots []SnapshotID
	// Probes は、このゴールで組み込みの観測する箇所に重ねる内容。
	Probes GoalProbes
	// NotesMoved は Note と StepNotes を、独立したメモ（Note）にコピーし終えたか
	// （docs/decisions/0043-notes.md）。元の本文は残す。
	NotesMoved bool
	// CreatedAt と UpdatedAt は保存先が決める。
	CreatedAt time.Time
	UpdatedAt time.Time
}

// SubgoalID はゴールの中でのサブゴールの ID。並べ替えても、ほかのサブゴールを消しても変わらない。
type SubgoalID string

// Subgoal はゴールの中の小さな区切り。
type Subgoal struct {
	// ID はメモの付いている先（SubgoalLink）がサブゴールを指すのに使う。同じゴールの中で重ならない。この項目を足す前に
	// 保存したサブゴールでは空。
	ID SubgoalID
	// Title はサブゴールの文。空白だけにはできない。
	Title string
	// Done は読み終えたか。
	Done bool
	// Note はトレースから下書きしたときに入る、その範囲の処理の説明。本人が書くメモは、独立したメモ（Note）をサブゴールに付ける。
	Note string
	// Steps は、サブゴールが話題にするトレースのステップの範囲。トレースから下書きしたサブゴールが持ち、手で足した
	// サブゴールはゼロ値。読む画面は、読んでいるステップを含む範囲のサブゴールを今のサブゴールにする。
	Steps StepRange
}

// StepRange は、トレースの中で続いたステップの範囲。
// ゼロ値は範囲がないことを表す。範囲が指すトレースやステップが消えたときも、範囲がないものとして扱う。
type StepRange struct {
	Trace TraceID
	// From と To は、範囲を決めたときの並びで、範囲の最初と最後のステップ。
	From StepID
	To   StepID
	// StepIDs は、From から To までのすべてのステップ（両端を含む）。範囲を決めたときの並びで持つ。ステップの並べ方
	// （Trace.InFlowOrder）が変わっても、範囲に入る処理が変わらないように、両端だけでなくすべて持つ。
	// この項目を足す前に保存した範囲では空で、From から To までを、記録に届いた順（Trace.Steps の並び）で読む。
	StepIDs []StepID
}

// IsZero は、範囲がないかを返す。
func (r StepRange) IsZero() bool {
	return r.Trace == "" && r.From == "" && r.To == "" && len(r.StepIDs) == 0
}

// Clone は、スライスまでコピーした範囲を返す。
func (r StepRange) Clone() StepRange {
	r.StepIDs = slices.Clone(r.StepIDs)
	return r
}

// validate は、範囲がないか、トレースと両端がそろい、StepIDs があれば両端を最初と最後に持つことを確かめる。
func (r StepRange) validate() error {
	if r.IsZero() {
		return nil
	}
	if r.Trace == "" || r.From == "" || r.To == "" {
		return fmt.Errorf("a trace and both ends of its steps are needed: %w", ErrInvalidArgument)
	}
	if len(r.StepIDs) == 0 {
		return nil
	}
	if r.StepIDs[0] != r.From || r.StepIDs[len(r.StepIDs)-1] != r.To {
		return fmt.Errorf("the steps do not start at %s and end at %s: %w", r.From, r.To, ErrInvalidArgument)
	}
	return uniqueIDs("step", r.StepIDs)
}

// StepNote は、トレースのステップに書いたメモ。
type StepNote struct {
	Trace TraceID
	Step  StepID
	Note  string
}

// GoalBreakpoint は、ゴールで置くブレークポイントの場所。Location は関数の名前か、ファイルと行を指定する。
type GoalBreakpoint struct {
	Component ComponentName
	Location  Location
}

// Closed は、ゴールを閉じたかを返す。
func (g Goal) Closed() bool { return !g.ClosedAt.IsZero() }

// Clone は、スライスまでコピーしたゴールを返す。保存先が持つ値と、渡した値や返した値が中身を共有しないようにする。
func (g Goal) Clone() Goal {
	g.Subgoals = slices.Clone(g.Subgoals)
	for i := range g.Subgoals {
		g.Subgoals[i].Steps = g.Subgoals[i].Steps.Clone()
	}
	g.Traces = slices.Clone(g.Traces)
	g.StepNotes = slices.Clone(g.StepNotes)
	g.Breakpoints = slices.Clone(g.Breakpoints)
	g.Snapshots = slices.Clone(g.Snapshots)
	g.Probes = g.Probes.Clone()
	return g
}

// Validate は、保存先が残せるゴールかを確かめる。ID と時刻は見ない（保存先が決める）。
// 受け付けないときは ErrInvalidArgument を包んで返す。
func (g Goal) Validate() error {
	if strings.TrimSpace(g.Title) == "" {
		return fmt.Errorf("goal needs a title: %w", ErrInvalidArgument)
	}
	ids := make(map[SubgoalID]bool, len(g.Subgoals))
	for i, s := range g.Subgoals {
		if s.ID != "" && ids[s.ID] {
			return fmt.Errorf("goal has subgoal %s twice: %w", s.ID, ErrInvalidArgument)
		}
		ids[s.ID] = true
		if strings.TrimSpace(s.Title) == "" {
			return fmt.Errorf("subgoal %d needs a title: %w", i, ErrInvalidArgument)
		}
		if err := s.Steps.validate(); err != nil {
			return fmt.Errorf("subgoal %d: %w", i, err)
		}
	}
	if err := uniqueIDs("trace", g.Traces); err != nil {
		return err
	}
	if err := uniqueIDs("snapshot", g.Snapshots); err != nil {
		return err
	}
	if err := validateStepNotes(g.StepNotes); err != nil {
		return err
	}
	if err := validateGoalBreakpoints(g.Breakpoints); err != nil {
		return err
	}
	return g.Probes.Validate()
}

func uniqueIDs[T ~string](what string, ids []T) error {
	seen := make(map[T]bool, len(ids))
	for _, id := range ids {
		if id == "" {
			return fmt.Errorf("goal has an empty %s ID: %w", what, ErrInvalidArgument)
		}
		if seen[id] {
			return fmt.Errorf("goal has %s %s twice: %w", what, id, ErrInvalidArgument)
		}
		seen[id] = true
	}
	return nil
}

func validateStepNotes(notes []StepNote) error {
	type key struct {
		trace TraceID
		step  StepID
	}
	seen := make(map[key]bool, len(notes))
	for _, n := range notes {
		if n.Trace == "" || n.Step == "" {
			return fmt.Errorf("step note needs a trace and a step: %w", ErrInvalidArgument)
		}
		k := key{n.Trace, n.Step}
		if seen[k] {
			return fmt.Errorf("goal has two notes for step %s of trace %s: %w", n.Step, n.Trace, ErrInvalidArgument)
		}
		seen[k] = true
	}
	return nil
}

func validateGoalBreakpoints(bps []GoalBreakpoint) error {
	seen := make(map[GoalBreakpoint]bool, len(bps))
	for _, b := range bps {
		if b.Component == "" {
			return fmt.Errorf("goal breakpoint needs a component: %w", ErrInvalidArgument)
		}
		if b.Location.Function == "" && (b.Location.File == "" || b.Location.Line <= 0) {
			return fmt.Errorf("goal breakpoint in %s needs a function or a file and line: %w", b.Component, ErrInvalidArgument)
		}
		if seen[b] {
			return fmt.Errorf("goal has the breakpoint %+v in %s twice: %w", b.Location, b.Component, ErrInvalidArgument)
		}
		seen[b] = true
	}
	return nil
}

// GoalProbes は、ゴールで組み込みの観測する箇所の定義（port.ProbeCatalog）に重ねる内容（docs/decisions/0031-goal-store.md の
// 「観測する箇所をゴールごとに持つ形」の案2）。足した定義はまるごと、外した組み込みの定義は ID だけを持ち、組み込みの定義
// そのものは持たない。組み込みの定義の直しは、どのゴールにも届く。ゼロ値は何も重ねないこと。
type GoalProbes struct {
	// Added は、足した定義。同じコンポーネントで同じ ID の定義は1つだけ。組み込みと同じ ID なら、組み込みの代わりになる。
	Added []AddedProbe
	// Removed は、外した組み込みの定義。同じものは1つだけ。ツールを新しくして組み込みからなくなった ID も残す。
	Removed []ProbeRef
}

// AddedProbe は、使う人が足した観測する箇所の定義。
type AddedProbe struct {
	Probe Probe
	// Commit は、行を観測する定義を書いたときのソースのバージョン（コミット）。行はバージョンで変わるので、そのコミットのときだけ使う。
	// 行を観測しない定義では空にする。
	Commit string
}

// ProbeRef は、コンポーネントの中の1つの観測する箇所を指す。
type ProbeRef struct {
	Component ComponentName
	ID        ProbeID
}

// Ref は、足した定義を指す ProbeRef を返す。
func (a AddedProbe) Ref() ProbeRef { return ProbeRef{a.Probe.Component, a.Probe.ID} }

// IsZero は、何も重ねていないかを返す。
func (p GoalProbes) IsZero() bool { return len(p.Added) == 0 && len(p.Removed) == 0 }

// Clone は、足した定義の取り出す式までコピーしたものを返す。
func (p GoalProbes) Clone() GoalProbes {
	added := slices.Clone(p.Added)
	for i := range added {
		added[i].Probe.Extract = slices.Clone(added[i].Probe.Extract)
	}
	return GoalProbes{Added: added, Removed: slices.Clone(p.Removed)}
}

// Validate は、足した定義が Probe.Validate を満たし、行を観測する定義だけがコミットを持ち、同じ定義と同じ外した ID が
// 2回ないことを確かめる。満たさなければ ErrInvalidArgument を包んで返す。
func (p GoalProbes) Validate() error {
	added := make(map[ProbeRef]bool, len(p.Added))
	for _, a := range p.Added {
		if err := a.Probe.Validate(); err != nil {
			return fmt.Errorf("goal probe: %w", err)
		}
		line := a.Probe.Point() == ProbeLine
		switch {
		case line && a.Commit == "":
			return fmt.Errorf("goal probe %s %s observes a line, but has no commit: %w", a.Probe.Component, a.Probe.ID, ErrInvalidArgument)
		case !line && a.Commit != "":
			return fmt.Errorf("goal probe %s %s does not observe a line, but has commit %s: %w", a.Probe.Component, a.Probe.ID, a.Commit, ErrInvalidArgument)
		case added[a.Ref()]:
			return fmt.Errorf("goal has probe %s %s twice: %w", a.Probe.Component, a.Probe.ID, ErrInvalidArgument)
		}
		added[a.Ref()] = true
	}
	removed := make(map[ProbeRef]bool, len(p.Removed))
	for _, r := range p.Removed {
		switch {
		case r.Component == "" || r.ID == "":
			return fmt.Errorf("removed goal probe %q %q needs a component and an ID: %w", r.Component, r.ID, ErrInvalidArgument)
		case removed[r]:
			return fmt.Errorf("goal removes probe %s %s twice: %w", r.Component, r.ID, ErrInvalidArgument)
		}
		removed[r] = true
	}
	return nil
}
