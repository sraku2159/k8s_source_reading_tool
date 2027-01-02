package usecase

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ErrOutsideRepository は、フレームのファイルが、コンポーネントをビルドした参照先のリポジトリの外にあり、ライブラリのファイル
// （Go の標準ライブラリ、モジュールキャッシュの外部のモジュール）でもないので、開けないことを表す。
var ErrOutsideRepository = errors.New("file is neither in the repository the component was built from nor in a library")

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
// リポジトリの外のライブラリのファイルは、port.LibrarySource で読む（WithLibraries）。
//
// CodeNavigator は作業ツリーごとに1つ、最初の問い合わせで作る。どのコンポーネントのソースも指さなくなった
// 作業ツリー（Rebuild で参照先を変えたとき）の CodeNavigator は、使っている問い合わせが終わったあとに閉じる。
// 使い終わったら Close を呼ぶ。
type SourceView struct {
	sources SourceLister
	browser port.SourceBrowser
	// edits は書き換えのバージョンの保存先。nil ならバージョンを重ねない（WithEdits）。
	edits port.SourceEdits
	// libraries は、リポジトリの外のライブラリのソース。nil なら、リポジトリの外のファイルを開かない（WithLibraries）。
	libraries port.LibrarySource
	// pool は、At で作った SourceView と共有する。
	pool *navigatorPool
}

// navigatorPool は、作業ツリーごとの CodeNavigator。
type navigatorPool struct {
	navigators CodeNavigatorFactory
	// builds は、最後に成功したビルドのソース。どれも指さなくなった作業ツリーの CodeNavigator を閉じるのに使う。
	builds SourceLister

	mu     sync.Mutex
	open   map[string]*navigatorEntry
	closed bool
	// closeErrs は、問い合わせの途中で閉じた CodeNavigator の error。問い合わせの結果には混ぜず、Close で返す。
	closeErrs []error
}

// navigatorEntry は、作業ツリー1つの CodeNavigator と、それを使っている問い合わせの数。
type navigatorEntry struct {
	nav port.CodeNavigator
	// uses は使っている問い合わせの数、stale は map から外したこと（uses が 0 になったら閉じる）。navigatorPool.mu で守る。
	uses  int
	stale bool

	// overrider は、nav が port.BufferOverrider を満たすときの nav。nil なら、nav にバージョンの中身を読ませない。
	overrider port.BufferOverrider
	// contentMu は、nav にいま読ませているバージョンを守る。同じバージョンの問い合わせは読み込みで、バージョンを切り替える問い合わせは
	// 書き込みで、問い合わせが終わるまで持つ。同じ作業ツリーを違うバージョンでビルドしたコンポーネントの問い合わせが
	// 交互に来たときだけ、切り替えのたびに待つ。
	contentMu sync.RWMutex
	// edit は nav に読ませているバージョン（空なら作業ツリーのまま）、applied はそのとき渡しているファイル。
	// known は、edit と applied が nav の中身と合っていること。切り替えに失敗すると false にし、次の問い合わせで
	// 渡し直す。
	edit    domain.EditVersionID
	applied []string
	known   bool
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
	// Path はリポジトリからの相対パス。ライブラリのファイルなら絶対パス（Library.File）。Line と組にして、Definition と
	// Implementations の位置にそのまま使える（Edited のときも、バージョンの中身の行のまま渡せばよい）。
	Path string
	Line int
	// Library は、リポジトリの外のライブラリのファイルを開いたときの、そのファイル。リポジトリのファイルなら nil。nil でないとき、
	// Permalink はライブラリのリポジトリを指し、Commit はコンポーネントをビルドした参照先のコミットのままで、Dirty と Edited は false。
	Library *domain.LibraryFile
	// Content はファイルの中身。Edited が false なら参照先のコミット（Commit）の中身、true ならバージョンの中身。
	Content []byte
	Commit  string
	// Permalink は Line の行の permalink。参照先に permalink を作れるリモートがなければ空。
	Permalink string
	// Dirty は、ビルドした作業ツリーにコミットしていない変更があったこと。true のとき、ビルドしたソースの
	// 行番号（フレームの Line）は、Content と Permalink の行とずれうる。
	Dirty bool
	// Edit は、コンポーネントのビルドに重ねた書き換えのバージョン（BuildSource.Edit）。重ねていなければ空。
	// Edited は、このファイルをそのバージョンで書き換えたこと。true のとき、Content はバージョンの中身（ビルドしたソースと同じで、
	// フレームの Line と行が合う）で、Permalink は Line を書き換えの前の行に戻して作る（戻せない、足した行なら空）。
	// WithEdits を渡していない SourceView はバージョンを読めないので、Edit が空でなくても Edited は false で、Content は
	// コミットの中身のまま。そのとき、バージョンで書き換えたファイルでは、フレームの Line と Content の行がずれうる。
	Edit   domain.EditVersionID
	Edited bool
	// Original は、Edited のときだけ、バージョンを重ねない参照先のファイルの中身（Edited が false のときに Content に入る
	// ものと同じ）。バージョンで足したファイルなら空。Content と並べて、書き換えた行を示すのに使う。Edited が false なら nil。
	Original []byte
}

// SourceLink は、定義や実装の位置と、その行の permalink（作れなければ空）。
type SourceLink struct {
	Position  domain.Position
	Permalink string
	// Library は、リポジトリの外のライブラリのファイルの位置のときの、そのファイル。リポジトリのファイルなら nil。
	Library *domain.LibraryFile
}

// SourceViewOption は、NewSourceView に渡す任意の設定。
type SourceViewOption func(*SourceView)

// WithEdits は、書き換えのバージョンの保存先を渡す。渡すと、書き換えのバージョンを重ねてビルドしたコンポーネントのファイルを、
// バージョンの中身で開く（docs/decisions/0029-source-edit-versions.md）。
func WithEdits(edits port.SourceEdits) SourceViewOption {
	return func(v *SourceView) { v.edits = edits }
}

// WithLibraries は、リポジトリの外のライブラリのソースの読み方を渡す。渡すと、標準ライブラリと外部のモジュールのファイルを開き、
// その中からも定義などをたどれる。
func WithLibraries(libraries port.LibrarySource) SourceViewOption {
	return func(v *SourceView) { v.libraries = libraries }
}

// NewSourceView は SourceView を返す。入力に欠けがあれば error を返す。
func NewSourceView(sources SourceLister, browser port.SourceBrowser, navigators CodeNavigatorFactory, opts ...SourceViewOption) (*SourceView, error) {
	if sources == nil || browser == nil || navigators == nil {
		return nil, errors.New("source view: sources, browser and navigators are required")
	}
	pool := &navigatorPool{navigators: navigators, builds: sources, open: map[string]*navigatorEntry{}}
	v := &SourceView{sources: sources, browser: browser, pool: pool}
	for _, o := range opts {
		o(v)
	}
	return v, nil
}

// At は、sources のソースで開く SourceView を返す（トレースを取ったときのソースなど）。CodeNavigator は v と共有し、最後の
// ビルドも sources も指さない作業ツリーのものは、次の問い合わせで閉じる。Close は v だけで呼ぶ。
func (v *SourceView) At(sources SourceLister) *SourceView {
	at := *v
	at.sources = sources
	return &at
}

// Open は、req のファイルを、コンポーネントをビルドした参照先から開く。コンポーネントのビルドに書き換えのバージョンを
// 重ねていて、バージョンがそのファイルを書き換えていれば、バージョンの中身で開く（WithEdits を渡したときだけ）。
// 相対パスのファイルが参照先になければ、go.work のモジュールからの相対パスとしても探す（inModule）。
// リポジトリの外のファイルは、ライブラリのファイルなら開き（WithLibraries を渡したときだけ）、そうでなければ ErrOutsideRepository を返す。
// まだビルドしていないコンポーネントは domain.ErrNotFound、
// パスの形が正しくなければ domain.ErrInvalidPath を返す。重ねたバージョンが保存先にもうなければ domain.ErrNotFound を返す。
func (v *SourceView) Open(ctx context.Context, req SourceRequest) (SourcePage, error) {
	if req.Line < 1 {
		return SourcePage{}, fmt.Errorf("source view: line %d: %w", req.Line, domain.ErrInvalidArgument)
	}
	build, err := v.build(req.Component)
	if err != nil {
		return SourcePage{}, err
	}
	p, err := RepoRelativePath(build.Dir, req.File)
	if errors.Is(err, ErrOutsideRepository) && v.libraries != nil {
		return v.openLibrary(ctx, req, build, req.File)
	}
	if err != nil {
		return SourcePage{}, fmt.Errorf("source view: %s: %w", req.Component, err)
	}
	ver, err := editVersionOf(ctx, v.edits, build)
	if err != nil {
		return SourcePage{}, fmt.Errorf("source view: %s: %w", req.Component, err)
	}
	page, err := v.open(ctx, req.Component, build, ver, p, req.Line)
	if errors.Is(err, domain.ErrNotFound) && !path.IsAbs(req.File) {
		found, ok, moduleErr := v.inModule(ctx, build.Resolved, p)
		if moduleErr != nil {
			return SourcePage{}, fmt.Errorf("source view: %s: %w", req.Component, moduleErr)
		}
		if ok {
			page, err = v.open(ctx, req.Component, build, ver, found, req.Line)
		}
	}
	if errors.Is(err, domain.ErrNotFound) && v.libraries != nil && build.Dir != "" {
		// Go 1.9 以前のビルドは、ソースのディレクトリの中に専用の GOROOT を作る（中身は共有の Go へのシンボリックリンク）。
		if lib, libErr := v.openLibrary(ctx, req, build, path.Join(build.Dir, p)); libErr == nil {
			return lib, nil
		}
	}
	return page, err
}

// openLibrary は、リポジトリの外のファイル file（絶対パス）を開く。ライブラリのファイルでなければ ErrOutsideRepository を返す。
func (v *SourceView) openLibrary(ctx context.Context, req SourceRequest, build domain.BuildSource, file string) (SourcePage, error) {
	f, err := v.libraries.Locate(ctx, file)
	if errors.Is(err, domain.ErrInvalidPath) {
		return SourcePage{}, fmt.Errorf("source view: %s: %w: %q", req.Component, ErrOutsideRepository, file)
	}
	if err != nil {
		return SourcePage{}, fmt.Errorf("source view: %s: %w", req.Component, err)
	}
	content, err := v.libraries.ReadFile(ctx, f)
	if err != nil {
		return SourcePage{}, fmt.Errorf("source view: %s: %w", req.Component, err)
	}
	link, err := v.libraryPermalink(ctx, f, req.Line)
	if err != nil {
		return SourcePage{}, err
	}
	return SourcePage{
		Component: req.Component,
		Path:      f.File,
		Line:      req.Line,
		Library:   &f,
		Content:   content,
		Commit:    build.Resolved.Commit,
		Permalink: link,
		Edit:      build.Edit,
	}, nil
}

// libraryPermalink は、ライブラリのファイル f の permalink を返す。ライブラリのリポジトリが分からなければ空を返す。
func (v *SourceView) libraryPermalink(ctx context.Context, f domain.LibraryFile, line int) (string, error) {
	link, err := v.libraries.Permalink(ctx, f, line)
	if errors.Is(err, domain.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("source view: permalink %s:%d: %w", f.File, line, err)
	}
	return link, nil
}

// navigablePath は、CodeNavigator に聞くファイル file のパスを確かめて返す。リポジトリからの相対パスは正規化し、絶対パスは
// ライブラリのファイルだけを通す。
func (v *SourceView) navigablePath(ctx context.Context, file string) (string, error) {
	if v.libraries == nil || !path.IsAbs(file) {
		return domain.CleanRepoPath(file)
	}
	f, err := v.libraries.Locate(ctx, file)
	return f.File, err
}

// open は、リポジトリからの相対パス p のファイルを、build のソースに書き換えのバージョン ver を重ねた中身で開く。
func (v *SourceView) open(ctx context.Context, component domain.ComponentName, build domain.BuildSource, ver domain.EditVersion, p string, line int) (SourcePage, error) {
	var (
		content, original []byte
		err               error
	)
	committed, hasLine := line, true
	edited, ok := ver.File(p)
	if ok {
		// フレームの行はバージョンの中身の行。permalink は元のコミットの行で作るので、書き換えの前の行に戻す。
		if original, err = originalContent(ctx, v.browser, build.Resolved, p); err != nil {
			return SourcePage{}, fmt.Errorf("source view: %s: %w", component, err)
		}
		committed, hasLine = domain.NewLineMap(original, edited.Content).Backward(line)
		content = edited.Content
	} else if content, err = v.browser.ReadFile(ctx, build.Resolved, p); err != nil {
		return SourcePage{}, fmt.Errorf("source view: %s: %w", component, err)
	}
	link := ""
	if hasLine {
		if link, err = v.permalink(build.Resolved, p, committed); err != nil {
			return SourcePage{}, err
		}
	}
	return SourcePage{
		Component: component,
		Path:      p,
		Line:      line,
		Content:   content,
		Commit:    build.Resolved.Commit,
		Permalink: link,
		Dirty:     build.Resolved.Dirty,
		Edit:      build.Edit,
		Edited:    ok,
		Original:  original,
	}, nil
}

// inModule は p を、go.work に書かれたモジュールのディレクトリからの相対パスとみなして、リポジトリからの相対パスに直す。
// p のファイルを持つモジュールが1つに決まらないとき（2つ以上にあるときも、どこにもないときも）と、go.work がないときは
// false を返す。
//
// Issue #1073 を直す前に記録した etcd v3.7 のトレースには、リポジトリではなく server のモジュールからの相対パス
// （server/etcdserver/v3_server.go なら etcdserver/v3_server.go）が残っている。記録し直さなくても、ここで直して開く。
func (v *SourceView) inModule(ctx context.Context, src domain.ResolvedSource, p string) (string, bool, error) {
	work, err := v.browser.ReadFile(ctx, src, "go.work")
	if errors.Is(err, domain.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	var found []string
	for _, dir := range domain.WorkspaceModules(work) {
		file := path.Join(dir, p)
		switch _, err := v.browser.ReadFile(ctx, src, file); {
		case err == nil:
			found = append(found, file)
		case !errors.Is(err, domain.ErrNotFound):
			return "", false, err
		}
	}
	if len(found) != 1 {
		return "", false, nil
	}
	return found[0], true, nil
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
// リポジトリの外の定義は、ライブラリのファイルにあるものだけを、リポジトリの中のもののあとに返す（WithLibraries を渡したときだけ）。
// ビルドに書き換えのバージョンを重ねていれば（WithEdits を渡したときだけ）、pos と返す位置の
// 行は Open で開く中身（バージョンの中身）の行。CodeNavigator が port.BufferOverrider を満たせば、バージョンの中身を読ませて
// そのまま聞くので、バージョンで書き換えた行や足した行、足したファイルからも辿れ、その中の位置も返す。そのとき、
// コミットの行に戻せない位置の permalink は空。満たさなければ、バージョンの中身の行をコミットの行に戻して聞くので、
// バージョンで書き換えた行や足した行の pos には何も返さず、バージョンで消した行の位置は返さない。Implementations と Callers も同じ。
func (v *SourceView) Definition(ctx context.Context, component domain.ComponentName, pos domain.Position) ([]SourceLink, error) {
	return v.navigate(ctx, component, pos, port.CodeNavigator.Definition)
}

// Implementations は、component の参照先で pos の interface の実装（具象型なら、それが満たす interface）の
// 位置を返す。リポジトリの外の位置の扱いは Definition と同じ。
func (v *SourceView) Implementations(ctx context.Context, component domain.ComponentName, pos domain.Position) ([]SourceLink, error) {
	return v.navigate(ctx, component, pos, port.CodeNavigator.Implementations)
}

// Callers は、component の参照先で pos の関数を呼んでいる箇所を返す。リポジトリの外の位置の扱いは Definition と同じ。
func (v *SourceView) Callers(ctx context.Context, component domain.ComponentName, pos domain.Position) ([]SourceLink, error) {
	return v.navigate(ctx, component, pos, port.CodeNavigator.Callers)
}

// Tokens は、component の参照先のファイル file（SourcePage.Path）の語を、種類ごとに分けて返す。画面で語ごとに
// 色を変えるのに使う（docs/decisions/0034-source-token-colors.md）。行は Open で開く中身（バージョンで書き換えたファイルなら
// バージョンの中身）の行。CodeNavigator が port.TokenClassifier を満たさなければ、空を返す（画面は色分けをしない）。
// CodeNavigator が port.BufferOverrider も満たせば、バージョンの中身を読ませてそのまま聞く。満たさなければコミットの中身で
// 聞き、語の行をバージョンの中身の行に移す（バージョンで書き換えた行と足した行の語は返さない）。
func (v *SourceView) Tokens(ctx context.Context, component domain.ComponentName, file string) ([]domain.SourceToken, error) {
	build, err := v.build(component)
	if err != nil {
		return nil, err
	}
	p, err := v.navigablePath(ctx, file)
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	ver, err := editVersionOf(ctx, v.edits, build)
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	e, release, err := v.pool.acquire(build.Dir, v.sources)
	if err != nil {
		return nil, err
	}
	defer release()
	classifier, ok := e.nav.(port.TokenClassifier)
	if !ok {
		return []domain.SourceToken{}, nil
	}
	if e.overrider != nil {
		done, err := e.use(ctx, ver)
		if err != nil {
			return nil, fmt.Errorf("source view: %s: %w", component, err)
		}
		tokens, err := classifier.Tokens(ctx, p)
		done()
		if err != nil {
			return nil, fmt.Errorf("source view: %s: %w", component, err)
		}
		return tokens, nil
	}
	f, edited := ver.File(p)
	tokens, err := classifier.Tokens(ctx, p)
	switch {
	case edited && errors.Is(err, domain.ErrNotFound):
		// バージョンで足したファイルは、コミットの作業ツリーにないので、色分けをしない。
		return []domain.SourceToken{}, nil
	case err != nil:
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	case !edited:
		return tokens, nil
	}
	lm, err := editedLineMap(ctx, v.browser, build.Resolved, f)
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	return forwardTokens(lm, tokens), nil
}

// forwardTokens は、コミットの中身の語 tokens を、バージョンの中身の行に移す。バージョンで書き換えた行と消した行の語は落とす。
// LineMap.Forward は行の順を変えないので、結果も位置の順に並ぶ。
func forwardTokens(lm domain.LineMap, tokens []domain.SourceToken) []domain.SourceToken {
	out := make([]domain.SourceToken, 0, len(tokens))
	for _, t := range tokens {
		if line, ok := lm.Forward(t.Line); ok {
			t.Line = line
			out = append(out, t)
		}
	}
	return out
}

// References は、component の参照先で pos の識別子を参照している箇所を返す。リポジトリの外の位置の扱いは Definition と同じ。
func (v *SourceView) References(ctx context.Context, component domain.ComponentName, pos domain.Position) ([]SourceLink, error) {
	return v.navigate(ctx, component, pos, port.CodeNavigator.References)
}

// Close は、作ったすべての CodeNavigator を閉じる。Close のあとの問い合わせは error を返す。
func (v *SourceView) Close() error { return v.pool.close() }

func (p *navigatorPool) close() error {
	p.mu.Lock()
	p.closed = true
	var idle []port.CodeNavigator
	for root, e := range p.open {
		delete(p.open, root)
		e.stale = true
		if e.uses == 0 {
			idle = append(idle, e.nav)
		}
	}
	errs := p.closeErrs
	p.closeErrs = nil
	p.mu.Unlock()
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
	ps, err := lastPrepared(sources, component)
	return ps.Build, err
}

// lastPrepared は、sources の中の component の最後に成功したビルドの参照先（名前とビルドのソース）を返す。
func lastPrepared(sources SourceLister, component domain.ComponentName) (domain.PreparedSource, error) {
	for _, s := range sources.Sources() {
		if s.Component == component {
			return s.Source, nil
		}
	}
	return domain.PreparedSource{}, fmt.Errorf("component %q has no successful build: %w", component, domain.ErrNotFound)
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
	p, err := v.navigablePath(ctx, pos.File)
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	pos.File = p
	ver, err := editVersionOf(ctx, v.edits, build)
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	lines := editedLineMaps{browser: v.browser, src: build.Resolved, ver: ver}
	e, release, err := v.pool.acquire(build.Dir, v.sources)
	if err != nil {
		return nil, err
	}
	defer release()
	if e.overrider != nil {
		return v.navigateVersion(ctx, component, e, ver, &lines, build.Resolved, pos, query)
	}
	// 問い合わせはコミットの作業ツリーで答えるので、バージョンの中身の行をコミットの行に戻して聞く。
	// 戻せない行（バージョンで書き換えた行、足した行）は、元のソースに対応する識別子がないので、何も返さない。
	line, ok, err := lines.backward(ctx, p, pos.Line)
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	if !ok {
		return []SourceLink{}, nil
	}
	found, err := query(e.nav, ctx, domain.Position{File: p, Line: line, Column: pos.Column})
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	found, links, err := v.splitLibraries(ctx, found)
	if err != nil {
		return nil, err
	}
	out := make([]SourceLink, 0, len(found)+len(links))
	for _, f := range found {
		// 返す位置は、Open で開く中身（バージョンで書き換えたファイルならバージョンの中身）の行にする。バージョンで消した行は落とす。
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
		out = append(out, SourceLink{Position: f, Permalink: link})
	}
	return append(out, links...), nil
}

// splitLibraries は、CodeNavigator が返した位置 found を、リポジトリの中の位置と、ライブラリのファイルの位置に分ける。どちらも
// found の順に並べる。ライブラリのファイルでも開けないもの（gopls のキャッシュに作られたファイルなど）は除く。
func (v *SourceView) splitLibraries(ctx context.Context, found []domain.Position) ([]domain.Position, []SourceLink, error) {
	var (
		inside    []domain.Position
		libraries []SourceLink
	)
	for _, p := range found {
		if !path.IsAbs(p.File) {
			inside = append(inside, p)
			continue
		}
		if v.libraries == nil {
			continue
		}
		f, err := v.libraries.Locate(ctx, p.File)
		if errors.Is(err, domain.ErrInvalidPath) || errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("source view: %w", err)
		}
		link, err := v.libraryPermalink(ctx, f, p.Line)
		if err != nil {
			return nil, nil, err
		}
		p.File = f.File
		libraries = append(libraries, SourceLink{Position: p, Permalink: link, Library: &f})
	}
	return inside, libraries, nil
}

// navigateVersion は、e の CodeNavigator に ver の中身を読ませ、pos（バージョンの中身の行）のまま聞く。返る位置もバージョンの
// 中身の行。permalink はコミットの行で作るので、コミットの行に戻せない位置（バージョンで書き換えた行、足した行、
// 足したファイル）では空にする。
func (v *SourceView) navigateVersion(ctx context.Context, component domain.ComponentName, e *navigatorEntry,
	ver domain.EditVersion, lines *editedLineMaps, src domain.ResolvedSource, pos domain.Position,
	query func(port.CodeNavigator, context.Context, domain.Position) ([]domain.Position, error)) ([]SourceLink, error) {
	done, err := e.use(ctx, ver)
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	found, err := query(e.nav, ctx, pos)
	done()
	if err != nil {
		return nil, fmt.Errorf("source view: %s: %w", component, err)
	}
	found, links, err := v.splitLibraries(ctx, found)
	if err != nil {
		return nil, err
	}
	out := make([]SourceLink, 0, len(found)+len(links))
	for _, f := range found {
		line, ok, err := lines.backward(ctx, f.File, f.Line)
		if err != nil {
			return nil, fmt.Errorf("source view: %s: %w", component, err)
		}
		link := ""
		if ok {
			if link, err = v.permalink(src, f.File, line); err != nil {
				return nil, err
			}
		}
		out = append(out, SourceLink{Position: f, Permalink: link})
	}
	return append(out, links...), nil
}

// use は、e の CodeNavigator に ver の中身を読ませた状態にし、問い合わせが終わったら呼ぶ関数を返す。
// 読ませているバージョンが ver と同じなら読み込みのロックだけを持つ。違えば書き込みのロックを持って切り替える。
func (e *navigatorEntry) use(ctx context.Context, ver domain.EditVersion) (func(), error) {
	e.contentMu.RLock()
	if e.known && e.edit == ver.ID {
		return e.contentMu.RUnlock, nil
	}
	e.contentMu.RUnlock()
	e.contentMu.Lock()
	// 待っているあいだに取り消された問い合わせで、読ませている中身を替えない。
	if err := ctx.Err(); err != nil {
		e.contentMu.Unlock()
		return nil, err
	}
	if !e.known || e.edit != ver.ID {
		if err := e.switchTo(ctx, ver); err != nil {
			e.contentMu.Unlock()
			return nil, err
		}
	}
	return e.contentMu.Unlock, nil
}

// switchTo は、e の CodeNavigator に読ませる中身を ver のファイルに替える。ver に含まれないファイルは
// ディスクの中身に戻す。contentMu を書き込みで持って呼ぶ。
func (e *navigatorEntry) switchTo(ctx context.Context, ver domain.EditVersion) error {
	next := make([]string, 0, len(ver.Files))
	for _, f := range ver.Files {
		next = append(next, f.Path)
	}
	clear, pending := overridePlan(e.applied, next)
	// 途中で失敗しても、次の切り替えで戻せるように、渡したかもしれないファイルを全部覚えておく。
	e.known, e.applied = false, pending
	for _, p := range clear {
		if err := e.overrider.ClearContent(ctx, p); err != nil {
			return fmt.Errorf("clear %s: %w", p, err)
		}
	}
	for _, f := range ver.Files {
		if err := e.overrider.SetContent(ctx, f.Path, f.Content); err != nil {
			return fmt.Errorf("edit %s: set %s: %w", ver.ID, f.Path, err)
		}
	}
	e.edit, e.applied, e.known = ver.ID, next, true
	return nil
}

// overridePlan は、いま渡しているファイル applied から next に切り替えるときに、ディスクの中身に戻すファイル
// （applied にあって next にないもの）と、切り替えのあいだ渡しているかもしれないファイル（applied と next の和、
// applied の順のあとに next で新しいもの）を返す。
func overridePlan(applied, next []string) (clear, pending []string) {
	pending = slices.Clone(applied)
	for _, p := range next {
		if !slices.Contains(pending, p) {
			pending = append(pending, p)
		}
	}
	for _, p := range applied {
		if !slices.Contains(next, p) {
			clear = append(clear, p)
		}
	}
	return clear, pending
}

// acquire は root の CodeNavigator の navigatorEntry を返す（なければ作る）。返した release を、問い合わせが
// 終わったら1回呼ぶ。
// ついでに、最後のビルドのソースも、いま読んでいる reading のソースも指さない作業ツリーの CodeNavigator を map から外し、
// 使っている問い合わせがなければ閉じる。
func (p *navigatorPool) acquire(root string, reading SourceLister) (*navigatorEntry, func(), error) {
	if root == "" {
		return nil, nil, fmt.Errorf("source view: the build has no source directory: %w", domain.ErrNotFound)
	}
	live := map[string]bool{}
	for _, s := range slices.Concat(p.builds.Sources(), reading.Sources()) {
		live[s.Source.Build.Dir] = true
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, nil, errors.New("source view: closed")
	}
	var idle []port.CodeNavigator
	for r, e := range p.open {
		if !live[r] && r != root {
			delete(p.open, r)
			e.stale = true
			if e.uses == 0 {
				idle = append(idle, e.nav)
			}
		}
	}
	e, ok := p.open[root]
	if !ok {
		nav, err := p.navigators(root)
		if err != nil {
			p.mu.Unlock()
			p.closeQuietly(idle)
			return nil, nil, fmt.Errorf("source view: code navigator for %s: %w", root, err)
		}
		e = &navigatorEntry{nav: nav, known: true}
		e.overrider, _ = nav.(port.BufferOverrider)
		p.open[root] = e
	}
	e.uses++
	p.mu.Unlock()
	p.closeQuietly(idle)
	return e, sync.OnceFunc(func() { p.release(e) }), nil
}

// release は e を使い終わったことを記録し、map から外してあって誰も使っていなければ閉じる。
func (p *navigatorPool) release(e *navigatorEntry) {
	p.mu.Lock()
	e.uses--
	done := e.stale && e.uses == 0
	p.mu.Unlock()
	if done {
		p.closeQuietly([]port.CodeNavigator{e.nav})
	}
}

// closeQuietly は navs を閉じ、error は問い合わせに返さずに closeErrs に残す（Close で返す）。
func (p *navigatorPool) closeQuietly(navs []port.CodeNavigator) {
	if err := closeNavigators(navs); err != nil {
		p.mu.Lock()
		p.closeErrs = append(p.closeErrs, err)
		p.mu.Unlock()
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
