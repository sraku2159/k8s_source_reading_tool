package domain

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// GoalID はゴールの ID。置き場（port.GoalStore）が決める。
type GoalID string

// Goal は、読み手が確かめたいこと（docs/decisions/0023-goal-driven-reading.md の 1、置き場は 0031）。
// ブレークポイントとスナップショットはゴールごとに持つ（0023 の 6）。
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
	// CreatedAt と UpdatedAt は置き場が決める。
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Subgoal はゴールの中の小さな区切り。
type Subgoal struct {
	// Title はサブゴールの文。空白だけにはできない。
	Title string
	// Done は読み終えたか。
	Done bool
	// Note はサブゴールのメモ（Markdown）。
	Note string
	// Steps は、サブゴールが話題にするトレースのステップの範囲。トレースから下書きしたサブゴールが持ち、手で足した
	// サブゴールはゼロ値。読む画面は、読んでいるステップを含む範囲のサブゴールを今のサブゴールにする。
	Steps StepRange
}

// StepRange は、トレースの中で続いたステップの範囲。Trace.Steps の並びで From から To まで（両端を含む）。
// ゼロ値は範囲がないことを表す。範囲が指すトレースやステップが消えたときも、範囲がないものとして扱う。
type StepRange struct {
	Trace TraceID
	From  StepID
	To    StepID
}

// IsZero は、範囲がないかを返す。
func (r StepRange) IsZero() bool { return r == StepRange{} }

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

// Clone は、スライスまで写したゴールを返す。置き場が持つ値と、渡した値や返した値が中身を共有しないようにする。
func (g Goal) Clone() Goal {
	g.Subgoals = slices.Clone(g.Subgoals)
	g.Traces = slices.Clone(g.Traces)
	g.StepNotes = slices.Clone(g.StepNotes)
	g.Breakpoints = slices.Clone(g.Breakpoints)
	g.Snapshots = slices.Clone(g.Snapshots)
	return g
}

// Validate は、置き場が残せるゴールかを確かめる。ID と時刻は見ない（置き場が決める）。
// 受け付けないときは ErrInvalidArgument を包んで返す。
func (g Goal) Validate() error {
	if strings.TrimSpace(g.Title) == "" {
		return fmt.Errorf("goal needs a title: %w", ErrInvalidArgument)
	}
	for i, s := range g.Subgoals {
		if strings.TrimSpace(s.Title) == "" {
			return fmt.Errorf("subgoal %d needs a title: %w", i, ErrInvalidArgument)
		}
		if r := s.Steps; !r.IsZero() && (r.Trace == "" || r.From == "" || r.To == "") {
			return fmt.Errorf("subgoal %d needs a trace and both ends of its steps: %w", i, ErrInvalidArgument)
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
	return validateGoalBreakpoints(g.Breakpoints)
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
