package usecase

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// editVersionOf は、build に重ねた書き換えのバージョンを edits から返す（docs/decisions/0029-source-edit-versions.md）。
// 重ねていない、または edits が nil なら、どのファイルも書き換えていないゼロ値を返す。重ねたバージョンが保存先にもう
// なければ domain.ErrNotFound を返す。
func editVersionOf(ctx context.Context, edits port.SourceEdits, build domain.BuildSource) (domain.EditVersion, error) {
	if build.Edit == "" || edits == nil {
		return domain.EditVersion{}, nil
	}
	ver, err := edits.Get(ctx, build.Edit)
	if err != nil {
		return domain.EditVersion{}, fmt.Errorf("edit %s: %w", build.Edit, err)
	}
	return ver, nil
}

// editedLineMap は、バージョンで書き換えたファイル f の、参照先 src のコミットの中身からバージョンの中身への LineMap を返す。
// バージョンで足したファイル（コミットにない）は、元の行がないので、どの行も対応しない。
func editedLineMap(ctx context.Context, browser port.SourceBrowser, src domain.ResolvedSource, f domain.EditedFile) (domain.LineMap, error) {
	before, err := originalContent(ctx, browser, src, f.Path)
	if err != nil {
		return domain.LineMap{}, err
	}
	return domain.NewLineMap(before, f.Content), nil
}

// originalContent は、バージョンを重ねない参照先 src のファイル path の中身を返す。バージョンで足したファイル（参照先にない）は
// 空の中身を返す。
func originalContent(ctx context.Context, browser port.SourceBrowser, src domain.ResolvedSource, path string) ([]byte, error) {
	content, err := browser.ReadFile(ctx, src, path)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}
	return content, nil
}

// forwardPosition は、参照先 src のコミットのファイルの位置 p を、バージョン ver を重ねた中身の位置に移す（読む画面はバージョンの
// 中身でファイルを開くので、定義の位置もその行にする）。バージョンで書き換えていないファイルの位置はそのまま返す。バージョンで
// 消した行なら ok が false。同じバージョンでいくつもの位置を移すときは、editedLineMaps を1つ作って forwardPosition を呼ぶ
// （ファイルごとの LineMap を1回だけ作るため）。
func forwardPosition(ctx context.Context, browser port.SourceBrowser, src domain.ResolvedSource, ver domain.EditVersion, p domain.Position) (domain.Position, bool, error) {
	lines := editedLineMaps{browser: browser, src: src, ver: ver}
	return lines.forwardPosition(ctx, p)
}

// editedLineMaps は、1回の問い合わせのあいだ、バージョンで書き換えたファイルの LineMap を作って覚えておく。
// バージョンで書き換えていないファイルの行は、そのまま返す。列（Column）は移さない（書き換えた行は対応させないので、
// 対応する行の中身は前と後で同じ）。
type editedLineMaps struct {
	browser port.SourceBrowser
	src     domain.ResolvedSource
	ver     domain.EditVersion
	maps    map[string]domain.LineMap
}

func (m *editedLineMaps) backward(ctx context.Context, p string, line int) (int, bool, error) {
	return m.move(ctx, p, line, domain.LineMap.Backward)
}

func (m *editedLineMaps) forward(ctx context.Context, p string, line int) (int, bool, error) {
	return m.move(ctx, p, line, domain.LineMap.Forward)
}

func (m *editedLineMaps) move(ctx context.Context, p string, line int, by func(domain.LineMap, int) (int, bool)) (int, bool, error) {
	f, ok := m.ver.File(p)
	if !ok {
		return line, true, nil
	}
	lm, ok := m.maps[p]
	if !ok {
		var err error
		if lm, err = editedLineMap(ctx, m.browser, m.src, f); err != nil {
			return 0, false, err
		}
		if m.maps == nil {
			m.maps = map[string]domain.LineMap{}
		}
		m.maps[p] = lm
	}
	moved, ok := by(lm, line)
	return moved, ok, nil
}

// forwardPosition は、コミットの位置 p をバージョンの中身の位置に移す。バージョンで消した行なら ok が false。
func (m *editedLineMaps) forwardPosition(ctx context.Context, p domain.Position) (domain.Position, bool, error) {
	line, ok, err := m.forward(ctx, p.File, p.Line)
	if err != nil || !ok {
		return domain.Position{}, false, err
	}
	p.Line = line
	return p, true, nil
}
