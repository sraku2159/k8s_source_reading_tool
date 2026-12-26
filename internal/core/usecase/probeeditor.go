package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ProbeReloader は、観測する箇所の定義が変わったことを記録の途中のトレースに伝える。*Tracing が満たす。
type ProbeReloader interface {
	ReloadProbes(ctx context.Context) error
}

// ErrProbesNotApplied は、定義の変更は持ったが、記録の途中のトレースに反映できなかったものがあること。変更は次に記録を
// 始めるときから効く。追跡の方式が断った定義（式のエラーなど）は、直すまで観測しない。ProbeEditor の Set、Remove、Restore が、反映のエラーと一緒に包んで返す。
var ErrProbesNotApplied = errors.New("probe change kept but not applied to the recording")

// ProbeEditor は、観測する箇所を足す・外す・戻す操作を受け、ProbeOverrides を変えてから、記録の途中なら
// そのトレースにすぐ反映するユースケース（#399）。UI の API はこれを呼ぶ。プロセスは止めない。
//
// 書き換えのバージョンを重ねてビルドしたコンポーネント（BuildSource.Edit）では、読む画面はバージョンの中身の行で開くので、
// WithProbeEditorEditedLines を渡すと、行の観測をバージョンの中身の行で受け取ってコミットの行に戻して持ち、一覧ではバージョンの
// 中身の行に移して返す。
type ProbeEditor struct {
	overrides *ProbeOverrides
	reloader  ProbeReloader
	lines     *EditedProbeLines
}

// ProbeEditorOption は、NewProbeEditor に渡す任意の設定。
type ProbeEditorOption func(*ProbeEditor)

// WithProbeEditorEditedLines は、書き換えのバージョンの行とコミットの行を移し合うものを渡す（Recorder の EditedLines と
// 同じもの）。渡さなければ、行はいつもコミットの行として扱う。
func WithProbeEditorEditedLines(lines *EditedProbeLines) ProbeEditorOption {
	return func(e *ProbeEditor) { e.lines = lines }
}

// NewProbeEditor は ProbeEditor を返す。overrides は Recorder の Probes に渡したものと同じにする（そうでないと、
// 変えた定義が記録に効かない）。入力に欠けがあれば error を返す。
func NewProbeEditor(overrides *ProbeOverrides, reloader ProbeReloader, opts ...ProbeEditorOption) (*ProbeEditor, error) {
	switch {
	case overrides == nil:
		return nil, errors.New("probe editor: missing ProbeOverrides")
	case reloader == nil:
		return nil, errors.New("probe editor: missing ProbeReloader")
	}
	e := &ProbeEditor{overrides: overrides, reloader: reloader}
	for _, o := range opts {
		o(e)
	}
	return e, nil
}

// List は、build でビルドしたコンポーネントの ProbeOverrides.List。build に書き換えのバージョンを重ねていれば、バージョンが書き換えた
// ファイルの行の観測をバージョンの中身の行に移して返す。バージョンで書き換えた行と消した行の観測は、バージョンの中身に対応する行がないので
// Line を 0 にし、NotInEdit を付けて返す（このバージョンの記録には付けない。Recorder の EditedLines）。足した定義を参照先のソースに
// 置けないと分かれば、記録する前に分かるように Unplaced を付ける。
func (e *ProbeEditor) List(ctx context.Context, component domain.ComponentName, build domain.BuildSource) ([]ListedProbe, error) {
	listed, err := e.overrides.List(ctx, component, build.Resolved)
	if err != nil {
		return nil, err
	}
	probes := make([]domain.Probe, len(listed))
	for i, l := range listed {
		probes[i] = l.Probe
	}
	maps, err := e.lines.lineMaps(ctx, build.Resolved, build.Edit, probes)
	if err != nil {
		return nil, fmt.Errorf("list probes of %s: %w", component, err)
	}
	for i := range listed {
		if listed[i].Unplaced != "" {
			// 置けなかった定義には、移す行がない。
			continue
		}
		p, ok := forwardProbeLine(listed[i].Probe, maps)
		if !ok {
			// バージョンの中身に対応する行がない。コミットの行のまま返すと、一覧から直して Set に送り返したときにバージョンの行と
			// みなされて別の行にずれるので、行を 0 にして返す（Set は 0 の行を受け付けない）。
			p.Line = 0
		}
		listed[i].Probe = p
		listed[i].NotInEdit = !ok
	}
	return e.checkAdded(ctx, listed, build)
}

// checkAdded は、listed の足した定義のうち、build のソースに置けないと分かったものに理由を付けて返す。今のビルドで使わない定義
// （Inactive）は確かめない。書き換えのバージョンを重ねたビルドでは、バージョンで足した関数や変数をコミットのソースでは確かめられないので、どれも
// 確かめない。
func (e *ProbeEditor) checkAdded(ctx context.Context, listed []ListedProbe, build domain.BuildSource) ([]ListedProbe, error) {
	if build.Edit != "" {
		return listed, nil
	}
	out := slices.Clone(listed)
	for i, l := range out {
		if l.Origin != ProbeAdded || l.Inactive {
			continue
		}
		u, bad, err := e.overrides.Check(ctx, l.Probe, build.Resolved)
		if err != nil {
			return nil, fmt.Errorf("check probe %s %s: %w", l.Probe.Component, l.Probe.ID, err)
		}
		if bad {
			out[i].Unplaced, out[i].UnplacedLines, out[i].UnplacedVariables = u.Reason, slices.Clone(u.Lines), slices.Clone(u.Variables)
		}
	}
	return out, nil
}

// Set は定義を足して（ProbeOverrides.Set）、記録の途中なら反映する。定義のエラーは ProbeOverrides.Set のもの。
// build に書き換えのバージョンを重ねていれば、行の観測の行はバージョンの中身の行とみなし、コミットの行に戻して持つ。バージョンで書き換えた
// 行と足した行は domain.ErrInvalidArgument を包んで返す（EditedProbeLines.Back）。
// 反映に失敗したら、変更は持ったまま ErrProbesNotApplied を包んで返す。
func (e *ProbeEditor) Set(ctx context.Context, p domain.Probe, build domain.BuildSource) error {
	p, err := e.lines.Back(ctx, build.Resolved, build.Edit, p)
	if err != nil {
		return err
	}
	if err := e.overrides.Set(ctx, p, build.Resolved); err != nil {
		return err
	}
	return e.apply(ctx, fmt.Sprintf("set probe %s %s", p.Component, p.ID))
}

// Remove は観測する箇所を外して（ProbeOverrides.Remove。build はコンポーネントを最後にビルドしたソースで、まだビルドして
// いなければゼロ値）、記録の途中なら反映する。
func (e *ProbeEditor) Remove(ctx context.Context, component domain.ComponentName, id domain.ProbeID, build domain.BuildSource) error {
	if err := e.overrides.Remove(ctx, component, id, build.Resolved); err != nil {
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
