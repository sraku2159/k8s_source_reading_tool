package usecase

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// GoalProbeEditor は、観測する箇所を足す・外す・戻す操作（ProbeEditor）を受け、今のゴールがあれば、変えたあとの重ねる内容を
// そのゴールに残す（docs/decisions/0031-goal-store.md の「観測する箇所をゴールごとに持つ形」）。今のゴールがないときは
// ProbeEditor と同じく、メモリにだけ持つ。今のゴールは GoalBreakpoints が持ち、ゴールを開くこととは1つずつ行う。
type GoalProbeEditor struct {
	editor  *ProbeEditor
	current *GoalBreakpoints
}

// NewGoalProbeEditor は GoalProbeEditor を返す。current は、同じ editor を Probes に渡した GoalBreakpoints にする（そうでないと、
// ゴールを開いても観測する箇所が入れ替わらない）。入力に欠けがあれば error を返す。
func NewGoalProbeEditor(editor *ProbeEditor, current *GoalBreakpoints) (*GoalProbeEditor, error) {
	switch {
	case editor == nil:
		return nil, errors.New("goal probe editor: missing ProbeEditor")
	case current == nil:
		return nil, errors.New("goal probe editor: missing GoalBreakpoints")
	case current.probes != editor:
		return nil, errors.New("goal probe editor: GoalBreakpoints does not switch this ProbeEditor's probes")
	}
	return &GoalProbeEditor{editor: editor, current: current}, nil
}

// List は ProbeEditor.List を返す。
func (e *GoalProbeEditor) List(ctx context.Context, component domain.ComponentName, build domain.BuildSource) ([]ListedProbe, error) {
	return e.editor.List(ctx, component, build)
}

// Set は ProbeEditor.Set のあと、今のゴールに残す。
func (e *GoalProbeEditor) Set(ctx context.Context, p domain.Probe, build domain.BuildSource) error {
	return e.change(ctx, func() error { return e.editor.Set(ctx, p, build) })
}

// Remove は ProbeEditor.Remove のあと、今のゴールに残す。
func (e *GoalProbeEditor) Remove(ctx context.Context, component domain.ComponentName, id domain.ProbeID, build domain.BuildSource) error {
	return e.change(ctx, func() error { return e.editor.Remove(ctx, component, id, build) })
}

// Restore は ProbeEditor.Restore のあと、今のゴールに残す。
func (e *GoalProbeEditor) Restore(ctx context.Context, component domain.ComponentName, id domain.ProbeID) error {
	return e.change(ctx, func() error { return e.editor.Restore(ctx, component, id) })
}

// change は、do で重ねる内容を変え、今のゴールがあれば変えたあとの内容をゴールに残す。do が変えなかった（ErrProbesNotApplied
// 以外のエラー）なら残さない。ゴールに残せなければ、重ねる内容を変える前に戻して（記録の途中なら反映し直して）エラーを返す。
// 今のゴールが消されていたら、今のゴールをなくし、変えた内容はメモリにだけ持つ。
func (e *GoalProbeEditor) change(ctx context.Context, do func() error) error {
	return e.current.withCurrent(func(id domain.GoalID) (bool, error) {
		before := e.editor.overrides.Overlay()
		err := do()
		if id == "" || (err != nil && !errors.Is(err, ErrProbesNotApplied)) {
			return false, err
		}
		serr := e.current.goals.editProbes(ctx, id, e.editor.overrides.Overlay())
		switch {
		case serr == nil:
			return false, err
		case errors.Is(serr, domain.ErrNotFound):
			return true, err
		}
		serr = fmt.Errorf("keep the probes in goal %s: %w", id, serr)
		if rerr := e.editor.overrides.Replace(before); rerr != nil {
			return false, errors.Join(serr, fmt.Errorf("undo the probe change: %w", rerr))
		}
		if aerr := e.editor.apply(ctx, "undo the probe change"); aerr != nil {
			return false, errors.Join(serr, aerr)
		}
		return false, serr
	})
}
