package usecase

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ProbeReloader は、観測する箇所の定義が変わったことを記録の途中のトレースに伝える。*Tracing が満たす。
type ProbeReloader interface {
	ReloadProbes(ctx context.Context) error
}

// ErrProbesNotApplied は、定義の変更は持ったが、記録の途中のトレースへの反映に失敗したこと。変更は次に記録を
// 始めるときから効く。ProbeEditor の Set、Remove、Restore が、反映の誤りと一緒に包んで返す。
var ErrProbesNotApplied = errors.New("probe change kept but not applied to the recording")

// ProbeEditor は、観測する箇所を足す・外す・戻す操作を受け、ProbeOverrides を変えてから、記録の途中なら
// そのトレースにすぐ反映するユースケース（#399）。UI の口はこれを呼ぶ。プロセスは止めない。
type ProbeEditor struct {
	overrides *ProbeOverrides
	reloader  ProbeReloader
}

// NewProbeEditor は ProbeEditor を返す。overrides は Recorder の Probes に渡したものと同じにする（そうでないと、
// 変えた定義が記録に効かない）。入力に欠けがあれば error を返す。
func NewProbeEditor(overrides *ProbeOverrides, reloader ProbeReloader) (*ProbeEditor, error) {
	switch {
	case overrides == nil:
		return nil, errors.New("probe editor: missing ProbeOverrides")
	case reloader == nil:
		return nil, errors.New("probe editor: missing ProbeReloader")
	}
	return &ProbeEditor{overrides: overrides, reloader: reloader}, nil
}

// List は ProbeOverrides.List。
func (e *ProbeEditor) List(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]ListedProbe, error) {
	return e.overrides.List(ctx, component, src)
}

// Set は定義を足して（ProbeOverrides.Set）、記録の途中なら反映する。定義の誤りは ProbeOverrides.Set のもの。
// 反映に失敗したら、変更は持ったまま ErrProbesNotApplied を包んで返す。
func (e *ProbeEditor) Set(ctx context.Context, p domain.Probe, src domain.ResolvedSource) error {
	if err := e.overrides.Set(ctx, p, src); err != nil {
		return err
	}
	return e.apply(ctx, fmt.Sprintf("set probe %s %s", p.Component, p.ID))
}

// Remove は観測する箇所を外して（ProbeOverrides.Remove）、記録の途中なら反映する。
func (e *ProbeEditor) Remove(ctx context.Context, component domain.ComponentName, id domain.ProbeID) error {
	if err := e.overrides.Remove(ctx, component, id); err != nil {
		return err
	}
	return e.apply(ctx, fmt.Sprintf("remove probe %s %s", component, id))
}

// Restore は外した組み込みの定義を戻して（ProbeOverrides.Restore）、記録の途中なら反映する。
func (e *ProbeEditor) Restore(ctx context.Context, component domain.ComponentName, id domain.ProbeID) error {
	if err := e.overrides.Restore(ctx, component, id); err != nil {
		return err
	}
	return e.apply(ctx, fmt.Sprintf("restore probe %s %s", component, id))
}

func (e *ProbeEditor) apply(ctx context.Context, what string) error {
	if err := e.reloader.ReloadProbes(ctx); err != nil {
		return fmt.Errorf("%s: %w: %w", what, ErrProbesNotApplied, err)
	}
	return nil
}
