package usecase

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// UsageDocs は、説明パネルの「使い方」のタブのために、kind、feature gate、起動オプションの名前が出てくる公式
// ドキュメントのページを探して並べ、ページの本文を返す（docs/decisions/0023-goal-driven-reading.md の「3. 説明
// パネル」と「A. 公式ドキュメントの取り方」、#773）。docs のバージョンは、そのコンポーネントを最後にビルドした参照先の
// ファイルから決める（domain.KubeVersionRules）。
type UsageDocs struct {
	sources SourceLister
	browser port.SourceBrowser
	docs    port.DocsSource
	// format は、いまの読み方を返す。
	format func() domain.DocsFormat
	// versions は、参照先の Kubernetes のバージョンの、いまの読み方を返す。
	versions func() domain.KubeVersionRules

	mu sync.Mutex
	// site は、最後に読んだバージョンの docs を読んだもの。バージョン、コミット、読み方のどれかが変わったら読み直す。
	site *usageSite
}

// usageSite は、1つのバージョンの docs を読んだもの。
type usageSite struct {
	source UsageSource
	format domain.DocsFormat
	pages  []domain.DocPage
	byPath map[string]domain.DocPage
	site   domain.DocSite
}

// UsageSource は、ページを取ってきた docs のバージョンとブランチ。
type UsageSource struct {
	Version domain.KubeVersion
	// Branch は、取り出したブランチ（release-1.36 など。なければ dev-1.36、main）。
	Branch string
	Commit string
	// RemoteURL は、docs のリポジトリの URL。ファイルへのリンクを作れなければ空。
	RemoteURL string
}

// UsagePages は、名前が出てくるページの一覧。
type UsagePages struct {
	Source UsageSource
	// Name は、探した名前（起動オプションは先頭に -- を付けた形）。
	Name  string
	Pages []domain.DocMatch
}

// UsagePage は、1ページの本文。
type UsagePage struct {
	Source UsageSource
	Path   string
	Title  string
	// Markdown は、ショートコードと HTML を直した本文（domain.DocSite.DocMarkdown）。
	Markdown string
	// Link は、docs のリポジトリでそのファイルを開く URL。作れなければ空。
	Link string
}

// NewUsageDocs は、参照先のバージョンを versions の返す読み方で決め、docs のページを format の返す読み方で直す UsageDocs を
// 返す。どちらも docs を読むたびに呼ぶので、読み方が変わったら、次から新しい読み方を使う。入力に欠けか誤りがあれば error を返す。
func NewUsageDocs(sources SourceLister, browser port.SourceBrowser, docs port.DocsSource, format func() domain.DocsFormat, versions func() domain.KubeVersionRules) (*UsageDocs, error) {
	if sources == nil || browser == nil || docs == nil || format == nil || versions == nil {
		return nil, errors.New("usage docs: sources, browser, docs, format and versions are required")
	}
	if err := format().Validate(); err != nil {
		return nil, fmt.Errorf("usage docs: %w", err)
	}
	if err := versions().Validate(); err != nil {
		return nil, fmt.Errorf("usage docs: %w", err)
	}
	return &UsageDocs{sources: sources, browser: browser, docs: docs, format: format, versions: versions}, nil
}

// Kind は、種類 gvk が出てくるページを、KindComponent の参照先のバージョンの docs から探す。KindComponent をまだ
// ビルドしていなければ domain.ErrNotFound、Kind が空なら domain.ErrInvalidArgument を返す。
func (u *UsageDocs) Kind(ctx context.Context, gvk domain.GroupVersionKind) (UsagePages, error) {
	q, err := domain.KindDocQuery(gvk)
	if err != nil {
		return UsagePages{}, fmt.Errorf("usage docs: %w", err)
	}
	return u.search(ctx, KindComponent, q)
}

// FeatureGate は、feature gate name が出てくるページを、KindComponent の参照先のバージョンの docs から探す（feature gate の
// ページはバージョンごとに1つで、コンポーネントによらない）。
func (u *UsageDocs) FeatureGate(ctx context.Context, name string) (UsagePages, error) {
	q, err := domain.FeatureGateDocQuery(name)
	if err != nil {
		return UsagePages{}, fmt.Errorf("usage docs: %w", err)
	}
	return u.search(ctx, KindComponent, q)
}

// Flag は、component の起動オプション name（先頭の -- を付けない）が出てくるページを、component の参照先のバージョンの
// docs から探す。
func (u *UsageDocs) Flag(ctx context.Context, component domain.ComponentName, name string) (UsagePages, error) {
	q, err := domain.FlagDocQuery(component, name)
	if err != nil {
		return UsagePages{}, fmt.Errorf("usage docs: %w", err)
	}
	return u.search(ctx, component, q)
}

// Page は、バージョン version の docs のページ path の本文を返す。path は UsagePages.Pages の Path か、本文の中の
// domain.DocLinkScheme のリンク先。docs にないページには domain.ErrNotFound を返す。
func (u *UsageDocs) Page(ctx context.Context, version domain.KubeVersion, path string) (UsagePage, error) {
	s, err := u.load(ctx, version)
	if err != nil {
		return UsagePage{}, err
	}
	p, ok := s.byPath[path]
	if !ok {
		return UsagePage{}, fmt.Errorf("usage docs: page %q in %s: %w", path, s.source.Branch, domain.ErrNotFound)
	}
	out := UsagePage{Source: s.source, Path: p.Path, Title: p.Title, Markdown: s.site.DocMarkdown(p)}
	if s.source.RemoteURL != "" {
		out.Link = s.source.RemoteURL + "/blob/" + s.source.Commit + "/" + p.Path
	}
	return out, nil
}

func (u *UsageDocs) search(ctx context.Context, component domain.ComponentName, q domain.DocQuery) (UsagePages, error) {
	version, err := u.version(ctx, component)
	if err != nil {
		return UsagePages{}, err
	}
	s, err := u.load(ctx, version)
	if err != nil {
		return UsagePages{}, err
	}
	return UsagePages{Source: s.source, Name: q.Name(), Pages: q.Search(s.pages, s.format)}, nil
}

// version は、component を最後にビルドした参照先のバージョンを返す。
func (u *UsageDocs) version(ctx context.Context, component domain.ComponentName) (domain.KubeVersion, error) {
	build, err := lastBuild(u.sources, component)
	if err != nil {
		return domain.KubeVersion{}, fmt.Errorf("usage docs: %w", err)
	}
	v, err := u.versions().Read(
		func(path string) ([]byte, error) { return u.browser.ReadFile(ctx, build.Resolved, path) },
		func(dir string) ([]domain.DirEntry, error) { return u.browser.ListDir(ctx, build.Resolved, dir) },
	)
	if err != nil {
		return domain.KubeVersion{}, fmt.Errorf("usage docs: version of %s: %w", component, err)
	}
	return v, nil
}

// load は、バージョン version の docs を読む。前に読んだものと、バージョンもコミットも読み方も同じなら使い回す。
func (u *UsageDocs) load(ctx context.Context, version domain.KubeVersion) (*usageSite, error) {
	docs, err := u.docs.Docs(ctx, version)
	if err != nil {
		return nil, fmt.Errorf("usage docs: docs of %s: %w", version, err)
	}
	format := u.format()
	u.mu.Lock()
	defer u.mu.Unlock()
	if s := u.site; s != nil && s.source.Version == docs.Version && s.source.Commit == docs.Commit && s.format.Equal(format) {
		return s, nil
	}
	s := &usageSite{
		source: UsageSource{Version: docs.Version, Branch: docs.Branch, Commit: docs.Commit, RemoteURL: docs.RemoteURL},
		format: format,
		pages:  make([]domain.DocPage, len(docs.Pages)),
		byPath: make(map[string]domain.DocPage, len(docs.Pages)),
		site:   domain.NewDocSite(docs, format),
	}
	for i, f := range docs.Pages {
		s.pages[i] = domain.ParseDocPage(f)
		s.byPath[f.Path] = s.pages[i]
	}
	u.site = s
	return s, nil
}
