package usecase

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// EditedProbeLines は、書き換えた版を重ねてビルドしたプロセスで、行で置く観測の行を、コミットの行から版の中身の
// 行に移す（docs/decisions/0029-source-edit-versions.md）。行の観測の定義（組み込みの定義も、使う人が足した定義も）は
// コミットの行で書いてあるが、版を重ねたバイナリの行は版の中身の行なので、移さないと版で行がずれたファイルでは
// 違う行に観測が付く。Recorder と Breakpoints が使う。
type EditedProbeLines struct {
	edits   port.SourceEdits
	browser port.SourceBrowser
}

// NewEditedProbeLines は EditedProbeLines を返す。edits は書き換えた版の置き場、browser は版を重ねる前の中身を
// 読む参照先の読み方。どちらかが nil なら error を返す。
func NewEditedProbeLines(edits port.SourceEdits, browser port.SourceBrowser) (*EditedProbeLines, error) {
	if edits == nil || browser == nil {
		return nil, errors.New("edited probe lines: edits and browser are required")
	}
	return &EditedProbeLines{edits: edits, browser: browser}, nil
}

// Move は、t のビルドに重ねた版（t.Edit）が書き換えたファイルにある行の観測を、版の中身の行に移した probes を返す。
// 版で書き換えた行と消した行にある観測は外し、その ID を dropped に probes の順で返す。入口と戻りの観測、
// 版が書き換えていないファイルの観測はそのまま返す。t.Edit が空のとき、m が nil のときは probes をそのまま返す。
// 版を置き場から読めないとき、元のファイルを読めないときは error を返す（違う行に観測を付けないため）。
func (m *EditedProbeLines) Move(ctx context.Context, t Target, probes []domain.Probe) (moved []domain.Probe, dropped []domain.ProbeID, err error) {
	if m == nil || t.Edit == "" {
		return probes, nil, nil
	}
	ver, err := m.edits.Get(ctx, t.Edit)
	if err != nil {
		return nil, nil, fmt.Errorf("edit %s: %w", t.Edit, err)
	}
	maps := map[string]domain.LineMap{}
	for _, p := range probes {
		if p.Point() != domain.ProbeLine {
			continue
		}
		if _, ok := maps[p.File]; ok {
			continue
		}
		f, ok := ver.File(p.File)
		if !ok {
			continue
		}
		lm, err := editedLineMap(ctx, m.browser, t.Source, f)
		if err != nil {
			return nil, nil, fmt.Errorf("edit %s: %s: %w", t.Edit, p.File, err)
		}
		maps[p.File] = lm
	}
	moved, dropped = moveProbeLines(probes, maps)
	return moved, dropped, nil
}

// moveProbeLines は、maps（版が書き換えたファイルのパスから、コミットの中身から版の中身への LineMap）にあるファイルの
// 行の観測を、版の中身の行に移した probes と、移せない（版で書き換えた行か消した行にある）観測の ID を返す。
// probes は変えない。
func moveProbeLines(probes []domain.Probe, maps map[string]domain.LineMap) (moved []domain.Probe, dropped []domain.ProbeID) {
	moved = make([]domain.Probe, 0, len(probes))
	for _, p := range probes {
		lm, ok := maps[p.File]
		if !ok || p.Point() != domain.ProbeLine {
			moved = append(moved, p)
			continue
		}
		line, ok := lm.Forward(p.Line)
		if !ok {
			dropped = append(dropped, p.ID)
			continue
		}
		p.Line = line
		moved = append(moved, p)
	}
	return moved, dropped
}
