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
