package usecase

import (
	"context"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// editVersionOf は、build に重ねた書き換えの版を edits から返す（docs/decisions/0029-source-edit-versions.md）。
// 重ねていない、または edits が nil なら、どのファイルも書き換えていないゼロ値を返す。重ねた版が置き場にもう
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

// editedLineMap は、版で書き換えたファイル f の、参照先 src のコミットの中身から版の中身への LineMap を返す。
// 版で足したファイル（コミットにない）は、元の行がないので、どの行も対応しない。
func editedLineMap(ctx context.Context, browser port.SourceBrowser, src domain.ResolvedSource, f domain.EditedFile) (domain.LineMap, error) {
	before, err := originalContent(ctx, browser, src, f.Path)
	if err != nil {
		return domain.LineMap{}, err
	}
	return domain.NewLineMap(before, f.Content), nil
}

// originalContent は、版を重ねない参照先 src のファイル path の中身を返す。版で足したファイル（参照先にない）は
// 空の中身を返す。
func originalContent(ctx context.Context, browser port.SourceBrowser, src domain.ResolvedSource, path string) ([]byte, error) {
	content, err := browser.ReadFile(ctx, src, path)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}
	return content, nil
}

// forwardPosition は、参照先 src のコミットのファイルの位置 p を、版 ver を重ねた中身の位置に移す（読む画面は版の
// 中身でファイルを開くので、定義の位置もその行にする）。版で書き換えていないファイルの位置はそのまま返す。版で
// 消した行なら ok が false。
func forwardPosition(ctx context.Context, browser port.SourceBrowser, src domain.ResolvedSource, ver domain.EditVersion, p domain.Position) (domain.Position, bool, error) {
	return newPositionForwarder(browser, src, ver)(ctx, p)
}

// positionForwarder は、参照先のコミットのファイルの位置を、版を重ねた中身の位置に移す。forwardPosition と同じ
// 答えを返す。
type positionForwarder func(ctx context.Context, p domain.Position) (domain.Position, bool, error)

// newPositionForwarder は、参照先 src のコミットの位置を版 ver の中身の位置に移す positionForwarder を返す。
// 書き換えたファイルの LineMap は、ファイルごとに最初に聞かれたときに1回だけ作る（同じファイルの位置をいくつも移す
// とき、たとえば feature gate の一覧の定義の位置で、ファイルを何度も読まないように）。返す関数は1つのゴルーチンから
// 呼ぶ。
func newPositionForwarder(browser port.SourceBrowser, src domain.ResolvedSource, ver domain.EditVersion) positionForwarder {
	// files は、聞かれたファイルごとの、版で書き換えたかどうかと、書き換えていればその LineMap。
	type file struct {
		edited bool
		lines  domain.LineMap
	}
	files := map[string]file{}
	return func(ctx context.Context, p domain.Position) (domain.Position, bool, error) {
		f, seen := files[p.File]
		if !seen {
			edited, ok := ver.File(p.File)
			f.edited = ok
			if ok {
				lines, err := editedLineMap(ctx, browser, src, edited)
				if err != nil {
					return domain.Position{}, false, err
				}
				f.lines = lines
			}
			files[p.File] = f
		}
		if !f.edited {
			return p, true, nil
		}
		line, ok := f.lines.Forward(p.Line)
		if !ok {
			return domain.Position{}, false, nil
		}
		p.Line = line
		return p, true, nil
	}
}
