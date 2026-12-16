package usecase

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ErrOutsideRepository は、フレームのファイルが、コンポーネントをビルドした参照先のリポジトリの外
// （Go の標準ライブラリ、モジュールのキャッシュなど）にあって、参照先から開けないことを表す。
var ErrOutsideRepository = errors.New("file is outside the repository the component was built from")

// SourceLister は、コンポーネントごとの最後に成功したビルドのソース。*Cluster が満たす。
type SourceLister interface {
	Sources() []ComponentSource
}

var _ SourceLister = (*Cluster)(nil)

// CodeNavigatorFactory は、参照先の作業ツリー（root、絶対パス）ごとに port.CodeNavigator を作る。
// 作った CodeNavigator が io.Closer を満たせば、SourceView は使い終わったときに Close を呼ぶ
// （gopls の実装は、Close で gopls のプロセスを止める）。
type CodeNavigatorFactory func(root string) (port.CodeNavigator, error)

// SourceView は、スタックのフレームが指すソースコードを、そのコンポーネントをビルドした参照先から開く
// （ソースコードの閲覧。Issue #373）。参照先は Cluster.Sources の最後に成功したビルドのもの、ファイルの中身と
// permalink は port.SourceBrowser、定義と実装は参照先の作業ツリー（BuildSource.Dir）ごとの port.CodeNavigator で返す。
//
// CodeNavigator は作業ツリーごとに1つ、最初の問い合わせで作る。どのコンポーネントのソースも指さなくなった
// 作業ツリー（Rebuild で参照先を変えたとき）の CodeNavigator は、使っている問い合わせが終わったあとに閉じる。
// 使い終わったら Close を呼ぶ。
type SourceView struct {
	sources    SourceLister
	browser    port.SourceBrowser
	navigators CodeNavigatorFactory
	// edits は書き換えた版の置き場。nil なら版を重ねない（WithEdits）。
	edits port.SourceEdits

	mu     sync.Mutex
	open   map[string]*navigatorEntry
	closed bool
	// closeErrs は、問い合わせの途中で閉じた CodeNavigator の error。問い合わせの結果には混ぜず、Close で返す。
	closeErrs []error
}

// navigatorEntry は、作業ツリー1つの CodeNavigator と、それを使っている問い合わせの数。
type navigatorEntry struct {
	nav port.CodeNavigator
	// uses は使っている問い合わせの数、stale は map から外したこと（uses が 0 になったら閉じる）。
	uses  int
	stale bool
}

// SourceRequest は、開くフレームの位置。File は domain.Frame.File のとおりで、リポジトリからの相対パスか、
// Box の中の絶対パス（ビルドしたディレクトリの下のファイル）。
type SourceRequest struct {
	Component domain.ComponentName
	File      string
	Line      int
}

// SourcePage は、開いたファイル。
type SourcePage struct {
	Component domain.ComponentName
	// Path はリポジトリからの相対パス。Line と組にして、Definition と Implementations の位置にそのまま使える
	// （Edited のときも、版の中身の行のまま渡せばよい）。
	Path string
	Line int
	// Content はファイルの中身。Edited が false なら参照先のコミット（Commit）の中身、true なら版の中身。
	Content []byte
	Commit  string
	// Permalink は Line の行の permalink。参照先に permalink を作れるリモートがなければ空。
	Permalink string
	// Dirty は、ビルドした作業ツリーにコミットしていない変更があったこと。true のとき、ビルドしたソースの
	// 行番号（フレームの Line）は、Content と Permalink の行とずれうる。
	Dirty bool
	// Edit は、コンポーネントのビルドに重ねた書き換えの版（BuildSource.Edit）。重ねていなければ空。
	// Edited は、このファイルをその版で書き換えたこと。true のとき、Content は版の中身（ビルドしたソースと同じで、
	// フレームの Line と行が合う）で、Permalink は Line を書き換えの前の行に戻して作る（戻せない、足した行なら空）。
	// WithEdits を渡していない SourceView は版を読めないので、Edit が空でなくても Edited は false で、Content は
	// コミットの中身のまま。そのとき、版で書き換えたファイルでは、フレームの Line と Content の行がずれうる。
	Edit   domain.EditVersionID
	Edited bool
}

// SourceLink は、定義や実装の位置と、その行の permalink（作れなければ空）。
type SourceLink struct {
	Position  domain.Position
	Permalink string
}

// SourceViewOption は、NewSourceView に渡す任意の設定。
type SourceViewOption func(*SourceView)

// WithEdits は、書き換えた版の置き場を渡す。渡すと、書き換えた版を重ねてビルドしたコンポーネントのファイルを、
// 版の中身で開く（docs/decisions/0029-source-edit-versions.md）。
func WithEdits(edits port.SourceEdits) SourceViewOption {
	return func(v *SourceView) { v.edits = edits }
}

// NewSourceView は SourceView を返す。入力に欠けがあれば error を返す。
func NewSourceView(sources SourceLister, browser port.SourceBrowser, navigators CodeNavigatorFactory, opts ...SourceViewOption) (*SourceView, error) {
	if sources == nil || browser == nil || navigators == nil {
		return nil, errors.New("source view: sources, browser and navigators are required")
	}
	v := &SourceView{sources: sources, browser: browser, navigators: navigators, open: map[string]*navigatorEntry{}}
	for _, o := range opts {
		o(v)
	}
	return v, nil
}

// Open は、req のファイルを、コンポーネントをビルドした参照先から開く。コンポーネントのビルドに書き換えた版を
// 重ねていて、版がそのファイルを書き換えていれば、版の中身で開く（WithEdits を渡したときだけ）。
// まだビルドしていないコンポーネントは domain.ErrNotFound、リポジトリの外のファイルは ErrOutsideRepository、
// パスの形が正しくなければ domain.ErrInvalidPath を返す。重ねた版が置き場にもうなければ domain.ErrNotFound を返す。
func (v *SourceView) Open(ctx context.Context, req SourceRequest) (SourcePage, error) {
	if req.Line < 1 {
		return SourcePage{}, fmt.Errorf("source view: line %d: %w", req.Line, domain.ErrInvalidArgument)
	}
	build, err := v.build(req.Component)
	if err != nil {
		return SourcePage{}, err
	}
	p, err := RepoRelativePath(build.Dir, req.File)
	if err != nil {
		return SourcePage{}, fmt.Errorf("source view: %s: %w", req.Component, err)
	}
	ver, err := v.editVersion(ctx, build)
	if err != nil {
		return SourcePage{}, fmt.Errorf("source view: %s: %w", req.Component, err)
	}
	var content []byte
	line, hasLine := req.Line, true
	edited, ok := ver.File(p)
	if ok {
		// フレームの Line は版の中身の行。permalink は元のコミットの行で作るので、書き換えの前の行に戻す。
		var lines domain.LineMap
		if lines, err = v.editedLines(ctx, build.Resolved, edited); err != nil {
			return SourcePage{}, fmt.Errorf("source view: %s: %w", req.Component, err)
		}
		line, hasLine = lines.Backward(req.Line)
		content = edited.Content
	} else if content, err = v.browser.ReadFile(ctx, build.Resolved, p); err != nil {
		return SourcePage{}, fmt.Errorf("source view: %s: %w", req.Component, err)
	}
	link := ""
	if hasLine {
		if link, err = v.permalink(build.Resolved, p, line); err != nil {
			return SourcePage{}, err
		}
	}
	return SourcePage{
		Component: req.Component,
		Path:      p,
		Line:      req.Line,
		Content:   content,
		Commit:    build.Resolved.Commit,
		Permalink: link,
		Dirty:     build.Resolved.Dirty,
		Edit:      build.Edit,
		Edited:    ok,
	}, nil
}

// editVersion は、build に重ねた版を返す。重ねていない、または WithEdits を渡していなければ、どのファイルも
// 書き換えていないゼロ値を返す。重ねた版が置き場にもうなければ domain.ErrNotFound を返す。
func (v *SourceView) editVersion(ctx context.Context, build domain.BuildSource) (domain.EditVersion, error) {
	if build.Edit == "" || v.edits == nil {
		return domain.EditVersion{}, nil
	}
	ver, err := v.edits.Get(ctx, build.Edit)
	if err != nil {
		return domain.EditVersion{}, fmt.Errorf("edit %s: %w", build.Edit, err)
	}
	return ver, nil
}

// editedLines は、版で書き換えたファイル f の、参照先のコミットの中身から版の中身への LineMap を返す。
// 版で足したファイル（コミットにない）は、元の行がないので、どの行も対応しない。
func (v *SourceView) editedLines(ctx context.Context, src domain.ResolvedSource, f domain.EditedFile) (domain.LineMap, error) {
	before, err := v.browser.ReadFile(ctx, src, f.Path)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.LineMap{}, err
	}
	return domain.NewLineMap(before, f.Content), nil
}

// ListDir は、component の参照先のコミットのディレクトリ dir（リポジトリからの相対パス。空ならリポジトリの直下）の
// 中身を、名前の順に返す（要件の「コンポーネントのソースコードを一覧から開く」）。返した項目のファイルは、
// dir と名前をつないだパスを SourceRequest.File にして Open で開ける。まだビルドしていないコンポーネントと、
// 存在しないディレクトリには domain.ErrNotFound を返す。
func (v *SourceView) ListDir(ctx context.Context, component domain.ComponentName, dir string) ([]domain.DirEntry, error) {
	build, err := v.build(component)
	if err != nil {
		return nil, err
	}
	entries, err := v.browser.ListDir(ctx, build.Resolved, dir)
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	return entries, nil
}

// Definition は、component の参照先で pos（SourcePage.Path と行と列）の識別子の定義の位置を返す。
// リポジトリの外の定義は含めない。ビルドに書き換えた版を重ねていれば（WithEdits を渡したときだけ）、pos と返す位置の
// 行は Open で開く中身（版の中身）の行で、版で書き換えた行や足した行の pos には何も返さず、版で消した行の位置は
// 返さない。Implementations と Callers も同じ。
func (v *SourceView) Definition(ctx context.Context, component domain.ComponentName, pos domain.Position) ([]SourceLink, error) {
	return v.navigate(ctx, component, pos, port.CodeNavigator.Definition)
}

// Implementations は、component の参照先で pos の interface の実装（具象型なら、それが満たす interface）の
// 位置を返す。リポジトリの外の位置は含めない。
func (v *SourceView) Implementations(ctx context.Context, component domain.ComponentName, pos domain.Position) ([]SourceLink, error) {
	return v.navigate(ctx, component, pos, port.CodeNavigator.Implementations)
}

// Callers は、component の参照先で pos の関数を呼んでいる箇所を返す。リポジトリの外の位置は含めない。
func (v *SourceView) Callers(ctx context.Context, component domain.ComponentName, pos domain.Position) ([]SourceLink, error) {
	return v.navigate(ctx, component, pos, port.CodeNavigator.Callers)
}

// Close は、作ったすべての CodeNavigator を閉じる。Close のあとの問い合わせは error を返す。
func (v *SourceView) Close() error {
	v.mu.Lock()
	v.closed = true
	var idle []port.CodeNavigator
	for root, e := range v.open {
		delete(v.open, root)
		e.stale = true
		if e.uses == 0 {
			idle = append(idle, e.nav)
		}
	}
	errs := v.closeErrs
	v.closeErrs = nil
	v.mu.Unlock()
	return errors.Join(append(errs, closeNavigators(idle))...)
}

// RepoRelativePath は、フレームのファイル（domain.Frame.File）を、buildDir（BuildSource.Dir）でビルドした
// 参照先のリポジトリからの相対パスに直す。相対パスはリポジトリからの相対パスとみなし、形だけを確かめる。
// 絶対パスは buildDir の下なら buildDir からの相対パスにし、外なら ErrOutsideRepository を返す。
// パスは Box の中（Linux）のパスなので、区切りは / とする。
func RepoRelativePath(buildDir, file string) (string, error) {
	if path.IsAbs(file) {
		root := strings.TrimSuffix(path.Clean(buildDir), "/")
		rel, ok := strings.CutPrefix(path.Clean(file), root+"/")
		if buildDir == "" || !ok {
			return "", fmt.Errorf("%w: %q", ErrOutsideRepository, file)
		}
		file = rel
	}
	return domain.CleanRepoPath(file)
}

// build は component の最後に成功したビルドのソースを返す。
func (v *SourceView) build(component domain.ComponentName) (domain.BuildSource, error) {
	b, err := lastBuild(v.sources, component)
	if err != nil {
		return domain.BuildSource{}, fmt.Errorf("source view: %w", err)
	}
	return b, nil
}

// lastBuild は、sources の中の component の最後に成功したビルドのソースを返す。
func lastBuild(sources SourceLister, component domain.ComponentName) (domain.BuildSource, error) {
	for _, s := range sources.Sources() {
		if s.Component == component {
			return s.Source.Build, nil
		}
	}
	return domain.BuildSource{}, fmt.Errorf("component %q has no successful build: %w", component, domain.ErrNotFound)
}

// permalink は Permalink を返す。参照先に permalink を作れるリモートがなければ（domain.ErrNotFound）空を返す。
func (v *SourceView) permalink(src domain.ResolvedSource, p string, line int) (string, error) {
	link, err := v.browser.Permalink(src, p, line)
	if errors.Is(err, domain.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("source view: permalink %s:%d: %w", p, line, err)
	}
	return link, nil
}

func (v *SourceView) navigate(ctx context.Context, component domain.ComponentName, pos domain.Position,
	query func(port.CodeNavigator, context.Context, domain.Position) ([]domain.Position, error)) ([]SourceLink, error) {
	build, err := v.build(component)
	if err != nil {
		return nil, err
	}
	p, err := domain.CleanRepoPath(pos.File)
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	pos.File = p
	ver, err := v.editVersion(ctx, build)
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	lines := editedLineMaps{view: v, src: build.Resolved, ver: ver}
	// 問い合わせはコミットの作業ツリーで答えるので、版の中身の行をコミットの行に戻して聞く。
	// 戻せない行（版で書き換えた行、足した行）は、元のソースに対応する識別子がないので、何も返さない。
	line, ok, err := lines.backward(ctx, p, pos.Line)
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	if !ok {
		return []SourceLink{}, nil
	}
	nav, release, err := v.acquire(build.Dir)
	if err != nil {
		return nil, err
	}
	found, err := query(nav, ctx, domain.Position{File: p, Line: line, Column: pos.Column})
	release()
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	links := make([]SourceLink, 0, len(found))
	for _, f := range found {
		// 返す位置は、Open で開く中身（版で書き換えたファイルなら版の中身）の行にする。版で消した行は落とす。
		// permalink はコミットの行で作る。
		moved, ok, err := lines.forward(ctx, f.File, f.Line)
		if err != nil {
			return nil, fmt.Errorf("source view: %s: %w", component, err)
		}
		if !ok {
			continue
		}
		link, err := v.permalink(build.Resolved, f.File, f.Line)
		if err != nil {
			return nil, err
		}
		f.Line = moved
		links = append(links, SourceLink{Position: f, Permalink: link})
	}
	return links, nil
}

// editedLineMaps は、1回の問い合わせのあいだ、版で書き換えたファイルの LineMap を作って覚えておく。
// 版で書き換えていないファイルの行は、そのまま返す。列（Column）は移さない（書き換えた行は対応させないので、
// 対応する行の中身は前と後で同じ）。
type editedLineMaps struct {
	view *SourceView
	src  domain.ResolvedSource
	ver  domain.EditVersion
	maps map[string]domain.LineMap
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
		if lm, err = m.view.editedLines(ctx, m.src, f); err != nil {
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

// acquire は root の CodeNavigator を返す（なければ作る）。返した release を、問い合わせが終わったら1回呼ぶ。
// ついでに、どのコンポーネントのソースも指さなくなった作業ツリーの CodeNavigator を map から外し、
// 使っている問い合わせがなければ閉じる。
func (v *SourceView) acquire(root string) (port.CodeNavigator, func(), error) {
	if root == "" {
		return nil, nil, fmt.Errorf("source view: the build has no source directory: %w", domain.ErrNotFound)
	}
	live := map[string]bool{}
	for _, s := range v.sources.Sources() {
		live[s.Source.Build.Dir] = true
	}
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return nil, nil, errors.New("source view: closed")
	}
	var idle []port.CodeNavigator
	for r, e := range v.open {
		if !live[r] && r != root {
			delete(v.open, r)
			e.stale = true
			if e.uses == 0 {
				idle = append(idle, e.nav)
			}
		}
	}
	e, ok := v.open[root]
	if !ok {
		nav, err := v.navigators(root)
		if err != nil {
			v.mu.Unlock()
			v.closeQuietly(idle)
			return nil, nil, fmt.Errorf("source view: code navigator for %s: %w", root, err)
		}
		e = &navigatorEntry{nav: nav}
		v.open[root] = e
	}
	e.uses++
	v.mu.Unlock()
	v.closeQuietly(idle)
	return e.nav, sync.OnceFunc(func() { v.release(e) }), nil
}

// release は e を使い終わったことを記録し、map から外してあって誰も使っていなければ閉じる。
func (v *SourceView) release(e *navigatorEntry) {
	v.mu.Lock()
	e.uses--
	done := e.stale && e.uses == 0
	v.mu.Unlock()
	if done {
		v.closeQuietly([]port.CodeNavigator{e.nav})
	}
}

// closeQuietly は navs を閉じ、error は問い合わせに返さずに closeErrs に残す（Close で返す）。
func (v *SourceView) closeQuietly(navs []port.CodeNavigator) {
	if err := closeNavigators(navs); err != nil {
		v.mu.Lock()
		v.closeErrs = append(v.closeErrs, err)
		v.mu.Unlock()
	}
}

// closeNavigators は、navs のうち io.Closer を満たすものを閉じる。
func closeNavigators(navs []port.CodeNavigator) error {
	var errs []error
	for _, n := range navs {
		if c, ok := n.(io.Closer); ok {
			if err := c.Close(); err != nil {
				errs = append(errs, fmt.Errorf("source view: close code navigator: %w", err))
			}
		}
	}
	return errors.Join(errs...)
}
