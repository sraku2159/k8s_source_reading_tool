package usecase

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// SourceEditor は、読む画面やエージェントがソースを書き換えたバージョンを残し、返す（docs/decisions/0029-source-edit-versions.md）。
// バージョンは、コンポーネントを最後にビルドした参照先とそのコミットに対して作る。残したバージョンをビルドに重ねるのは
// Cluster.RebuildEdited で、SourceEditor はビルドに触らない。
type SourceEditor struct {
	sources SourceLister
	browser port.SourceBrowser
	edits   port.SourceEdits
}

// NewSourceEditor は SourceEditor を作る。どの引数も要る。
func NewSourceEditor(sources SourceLister, browser port.SourceBrowser, edits port.SourceEdits) (*SourceEditor, error) {
	if sources == nil || browser == nil || edits == nil {
		return nil, errors.New("source editor: sources, browser and edits are required")
	}
	return &SourceEditor{sources: sources, browser: browser, edits: edits}, nil
}

// EditRequest は、ファイル1つを書き換えて新しいバージョンを残す依頼。
type EditRequest struct {
	Component domain.ComponentName
	// Base は書き換えのもとにするバージョン。空なら、コンポーネントをビルドした参照先のコミットのまま（書き換えなし）から始める。
	// 新しいバージョンの Parent になる。
	Base domain.EditVersionID
	// Path はリポジトリからの相対パス（SourcePage.Path）、Content は書き換えたあとのファイルの中身すべて。
	Path    string
	Content []byte
	// Author は書き換えたのが人かエージェントか、Note はその一言（任意）。
	Author domain.EditAuthorKind
	Note   string
}

// Save は、Base のバージョンのファイルに req のファイルを重ねた新しいバージョンを残し、その ID を返す。Content がコミットの中身と
// 同じなら、そのファイルをバージョンから外す（元に戻す）。外した結果どのファイルも書き換えていなければ、バージョンを残さずに
// 空の ID を返す（コミットのまま。Cluster.Rebuild でビルドし直せばよい）。ただし、コミットしていない変更のある作業ツリー
// （ResolvedSource.Dirty）からビルドしたコンポーネントでは外さない。外すと、コミットではなく作業ツリーの中身でビルドする
// ことになり、画面で見た中身とずれるため。
//
// 同じ中身のバージョンがすでにあれば、新しく残さずにその ID を返す（port.SourceEdits.Save のとおり、Parent、Author、Note は
// 前のバージョンのまま）。Base と同じ中身になったときは Base の ID を返す。
//
// まだビルドしていないコンポーネントには domain.ErrNotFound を、Path の形が正しくなければ domain.ErrInvalidPath を、
// Author が人でもエージェントでもなければ domain.ErrInvalidArgument を返す。Base が知らないバージョンなら domain.ErrNotFound を、
// コンポーネントの参照先かコミットと違うバージョンなら domain.ErrInvalidArgument を返す。
func (e *SourceEditor) Save(ctx context.Context, req EditRequest) (domain.EditVersionID, error) {
	p, err := domain.CleanRepoPath(req.Path)
	if err != nil {
		return "", fmt.Errorf("source editor: %s: %w", req.Component, err)
	}
	if req.Author != domain.EditByHuman && req.Author != domain.EditByAgent {
		return "", fmt.Errorf("source editor: %s: author %q: %w", req.Component, req.Author, domain.ErrInvalidArgument)
	}
	ps, err := lastPrepared(e.sources, req.Component)
	if err != nil {
		return "", fmt.Errorf("source editor: %w", err)
	}
	base, err := e.base(ctx, ps, req.Base)
	if err != nil {
		return "", err
	}
	original, err := e.browser.ReadFile(ctx, ps.Build.Resolved, p)
	inCommit := err == nil
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return "", fmt.Errorf("source editor: read %s: %w", p, err)
	}
	files := slices.DeleteFunc(slices.Clone(base.Files), func(f domain.EditedFile) bool { return f.Path == p })
	if !inCommit || !bytes.Equal(original, req.Content) || ps.Build.Resolved.Dirty {
		files = append(files, domain.EditedFile{Path: p, Content: slices.Clone(req.Content)})
	}
	if len(files) == 0 {
		return "", nil
	}
	id, err := e.edits.Save(ctx, domain.EditVersion{
		Source: ps.Name,
		Commit: ps.Build.Resolved.Commit,
		Parent: req.Base,
		Files:  files,
		Author: req.Author,
		Note:   req.Note,
	})
	if err != nil {
		return "", fmt.Errorf("source editor: save: %w", err)
	}
	return id, nil
}

// List は、コンポーネントをビルドした参照先のバージョンを、新しいものから順に返す（port.SourceEdits.List）。ほかのコミットに
// 対して作ったバージョンも含む（EditVersion.Commit で分かる）。ファイルは Path だけを持つ。まだビルドしていないコンポーネントには
// domain.ErrNotFound を返す。読めないバージョンがあれば、読めたバージョンを *domain.UnreadableError と一緒に返す。
func (e *SourceEditor) List(ctx context.Context, component domain.ComponentName) ([]domain.EditVersion, error) {
	ps, err := lastPrepared(e.sources, component)
	if err != nil {
		return nil, fmt.Errorf("source editor: %w", err)
	}
	vs, err := e.edits.List(ctx, ps.Name)
	if err != nil {
		return vs, fmt.Errorf("source editor: list %s: %w", ps.Name, err)
	}
	return vs, nil
}

// Get はバージョンを、ファイルの中身を含めて返す。知らない ID には domain.ErrNotFound を返す。
func (e *SourceEditor) Get(ctx context.Context, id domain.EditVersionID) (domain.EditVersion, error) {
	v, err := e.edits.Get(ctx, id)
	if err != nil {
		return domain.EditVersion{}, fmt.Errorf("source editor: edit %s: %w", id, err)
	}
	return v, nil
}

// base は、書き換えのもとにするバージョンを返す。id が空なら、どのファイルも書き換えていないゼロ値を返す。
func (e *SourceEditor) base(ctx context.Context, ps domain.PreparedSource, id domain.EditVersionID) (domain.EditVersion, error) {
	if id == "" {
		return domain.EditVersion{}, nil
	}
	v, err := e.edits.Get(ctx, id)
	if err != nil {
		return domain.EditVersion{}, fmt.Errorf("source editor: base %s: %w", id, err)
	}
	if v.Source != ps.Name || v.Commit != ps.Build.Resolved.Commit {
		return domain.EditVersion{}, fmt.Errorf("source editor: base %s is for %s at %s, not %s at %s: %w",
			id, v.Source, v.Commit, ps.Name, ps.Build.Resolved.Commit, domain.ErrInvalidArgument)
	}
	return v, nil
}
