package usecase

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// EditedProbeLines は、書き換えのバージョンを重ねてビルドしたプロセスで、行で置く観測の行を、コミットの行からバージョンの中身の
// 行に移す（docs/decisions/0029-source-edit-versions.md）。行の観測の定義（組み込みの定義も、使う人が足した定義も）は
// コミットの行で書いてあるが、バージョンを重ねたバイナリの行はバージョンの中身の行なので、移さないとバージョンで行がずれたファイルでは
// 違う行に観測が付く。Recorder と Breakpoints が使う。
type EditedProbeLines struct {
	edits   port.SourceEdits
	browser port.SourceBrowser
}

// NewEditedProbeLines は EditedProbeLines を返す。edits は書き換えのバージョンの保存先、browser はバージョンを重ねる前の中身を
// 読む参照先の読み方。どちらかが nil なら error を返す。
func NewEditedProbeLines(edits port.SourceEdits, browser port.SourceBrowser) (*EditedProbeLines, error) {
	if edits == nil || browser == nil {
		return nil, errors.New("edited probe lines: edits and browser are required")
	}
	return &EditedProbeLines{edits: edits, browser: browser}, nil
}

// Move は、ビルドに重ねたバージョン edit（src から作ったバージョン）が書き換えたファイルにある行の観測を、バージョンの中身の行に移した
// probes を返す。バージョンで書き換えた行と消した行にある観測は外し、その ID を dropped に probes の順で返す。入口と戻りの
// 観測、バージョンが書き換えていないファイルの観測はそのまま返す。edit が空のとき、m が nil のときは probes をそのまま返す。
// バージョンを保存先から読めないとき、元のファイルを読めないときは error を返す（違う行に観測を付けないため）。
func (m *EditedProbeLines) Move(ctx context.Context, src domain.ResolvedSource, edit domain.EditVersionID, probes []domain.Probe) (moved []domain.Probe, dropped []domain.ProbeID, err error) {
	maps, err := m.lineMaps(ctx, src, edit, probes)
	if err != nil {
		return nil, nil, err
	}
	moved, dropped = moveProbeLines(probes, maps)
	return moved, dropped, nil
}

// Back は、バージョンの中身の行で書いた行の観測 p（読む画面でバージョンの中身を開いて足した定義）を、コミットの行に戻した定義を
// 返す。観測の定義はコミットの行で持つ（ProbeOverrides.Set）ので、足す前に戻す。バージョンで書き換えた行と足した行は
// コミットに対応する行がないので domain.ErrInvalidArgument を包んで返す。行の観測でないとき、バージョンが p のファイルを
// 書き換えていないとき、edit が空のとき、m が nil のときは p をそのまま返す。
func (m *EditedProbeLines) Back(ctx context.Context, src domain.ResolvedSource, edit domain.EditVersionID, p domain.Probe) (domain.Probe, error) {
	maps, err := m.lineMaps(ctx, src, edit, []domain.Probe{p})
	if err != nil {
		return domain.Probe{}, err
	}
	lm, ok := maps[p.File]
	if !ok {
		return p, nil
	}
	line, ok := lm.Backward(p.Line)
	if !ok {
		return domain.Probe{}, fmt.Errorf("probe %q: line %d of %s was rewritten or added by edit %s, so it has no line in the commit: %w",
			p.ID, p.Line, p.File, edit, domain.ErrInvalidArgument)
	}
	p.Line = line
	return p, nil
}

// lineMaps は、probes の行の観測のファイルのうち、バージョン edit が書き換えたファイルの、コミットの中身からバージョンの中身への
// LineMap を返す。edit が空のとき、m が nil のときは空を返す。
func (m *EditedProbeLines) lineMaps(ctx context.Context, src domain.ResolvedSource, edit domain.EditVersionID, probes []domain.Probe) (map[string]domain.LineMap, error) {
	maps := map[string]domain.LineMap{}
	if m == nil || edit == "" {
		return maps, nil
	}
	ver, err := m.edits.Get(ctx, edit)
	if err != nil {
		return nil, fmt.Errorf("edit %s: %w", edit, err)
	}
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
		lm, err := editedLineMap(ctx, m.browser, src, f)
		if err != nil {
			return nil, fmt.Errorf("edit %s: %s: %w", edit, p.File, err)
		}
		maps[p.File] = lm
	}
	return maps, nil
}

// moveProbeLines は、maps（バージョンが書き換えたファイルのパスから、コミットの中身からバージョンの中身への LineMap）にあるファイルの
// 行の観測を、バージョンの中身の行に移した probes と、移せない（バージョンで書き換えた行か消した行にある）観測の ID を返す。
// probes は変えない。
func moveProbeLines(probes []domain.Probe, maps map[string]domain.LineMap) (moved []domain.Probe, dropped []domain.ProbeID) {
	moved = make([]domain.Probe, 0, len(probes))
	for _, p := range probes {
		q, ok := forwardProbeLine(p, maps)
		if !ok {
			dropped = append(dropped, p.ID)
			continue
		}
		moved = append(moved, q)
	}
	return moved, dropped
}

// forwardProbeLine は、p が maps にあるファイルの行の観測なら、バージョンの中身の行に移した定義を返す。移せない行なら ok が
// false。ほかの観測はそのまま返す。
func forwardProbeLine(p domain.Probe, maps map[string]domain.LineMap) (domain.Probe, bool) {
	lm, ok := maps[p.File]
	if !ok || p.Point() != domain.ProbeLine {
		return p, true
	}
	line, ok := lm.Forward(p.Line)
	if !ok {
		return p, false
	}
	p.Line = line
	return p, true
}
