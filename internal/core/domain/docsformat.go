package domain

import (
	"fmt"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// このファイルは、公式ドキュメント（kubernetes/website）の読み方のうち、サイトのバージョンで変わりうるもの（ブランチの名前、
// ページの置き場所、書き方の種類、ショートコードの名前、見出しの言葉）を値で表す。値は外側から渡し（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」、#834）、中心のパッケージは、名前で選ばれた直し方の実装（docmarkdown.go と docjekyll.go）だけを持つ。

// DocRender は、ショートコードの直し方の名前。
type DocRender string

const (
	// RenderCallout は、中身を引用にして、頭に DocShortcode.Label を付ける。
	RenderCallout DocRender = "callout"
	// RenderCodeBlock は、中身をコードブロックにする。言語は、引数、lang、DocShortcode.Language の順に使う。
	RenderCodeBlock DocRender = "code-block"
	// RenderCodeSample は、file の例のファイルを中に入れたコードブロックにする。
	RenderCodeSample DocRender = "code-sample"
	// RenderGlossary は、用語の文字（text か term_id）にする。
	RenderGlossary DocRender = "glossary"
	// RenderHeading は、引数の名前の見出し（DocsLayout.Headings）にする。
	RenderHeading DocRender = "heading"
	// RenderLink は、引数のページのリンク先にする。
	RenderLink DocRender = "link"
	// RenderFeatureState は、feature の段階の文字にする。
	RenderFeatureState DocRender = "feature-state"
	// RenderVersionSkew は、ページのバージョンか、その前後のバージョンの文字にする。
	RenderVersionSkew DocRender = "version-skew"
	// RenderSiteParam は、サイトの変数の値にする（version だけ）。
	RenderSiteParam DocRender = "site-param"
	// RenderTab は、タブの名前の強調にする。
	RenderTab DocRender = "tab"
	// RenderFigure は、図の説明の文字にする。
	RenderFigure DocRender = "figure"
	// RenderAPILink は、API リファレンスのページへのリンクにする。
	RenderAPILink DocRender = "api-link"
	// RenderGlossaryDefinition は、用語の説明の文（DocsLayout.GlossaryDir）にする。
	RenderGlossaryDefinition DocRender = "glossary-definition"
	// RenderPartial は、ほかのファイルの文を中に入れる。
	RenderPartial DocRender = "partial"
	// RenderNone は、何も出さない。ページの中身を並べるだけで、自分の文を持たないものに使う。
	RenderNone DocRender = "none"
)

// DocSyntax は、ページの書き方の種類。
type DocSyntax string

const (
	// SyntaxHugo は、Hugo のショートコード（{{< name >}}）を使う書き方。
	SyntaxHugo DocSyntax = "hugo"
	// SyntaxJekyll は、Jekyll の書き方（Liquid のタグ {% name %} と、kramdown の {: .note}）。
	SyntaxJekyll DocSyntax = "jekyll"
)

// docRenders は、書き方ごとの、使える直し方。
var docRenders = map[DocSyntax][]DocRender{
	SyntaxHugo: {
		RenderCallout, RenderCodeBlock, RenderCodeSample, RenderGlossary, RenderHeading, RenderLink, RenderFeatureState,
		RenderVersionSkew, RenderSiteParam, RenderTab, RenderFigure, RenderAPILink, RenderNone,
	},
	SyntaxJekyll: {
		RenderCallout, RenderCodeSample, RenderGlossary, RenderFeatureState, RenderGlossaryDefinition, RenderPartial, RenderNone,
	},
}

// DocShortcode は、1つのショートコードの直し方。SyntaxJekyll では、Liquid のタグ、include で入れるファイル、kramdown の
// クラスの直し方も表す。
type DocShortcode struct {
	// Name は、ショートコードの名前（例: code_sample）。SyntaxJekyll では、タグの名前（例: glossary_tooltip）、include の
	// ファイルの名前（例: code.html）、クラスの名前（例: note）。
	Name   string
	Render DocRender
	// Label は、RenderCallout の頭に付ける言葉か、RenderFeatureState で引数に段階がないときの段階。ほかの直し方では空。
	Label string
	// Language は、RenderCodeBlock で、ショートコードに言語がないときの言語。ほかの直し方では空。
	Language string
}

// DocHeading は、見出しのショートコードの引数の名前と、ページに出す見出し。
type DocHeading struct {
	Name, Text string
}

// DocVariable は、ページの中の変数（SyntaxJekyll の {{page.version}} など）と、その値。
type DocVariable struct {
	Name string
	// Value の docsVersionPlaceholder は、バージョンに置き換わる。
	Value string
}

// DocsLayout は、ページの置き場所と書き方の1組。
type DocsLayout struct {
	Syntax DocSyntax
	// PagesDir は、ページ（.md）を置くディレクトリ（リポジトリからの相対パス）。サイトの /docs/ にあたる。
	PagesDir string
	// ExamplesDir は、例のファイル（RenderCodeSample）を置くディレクトリ。SyntaxJekyll の例のファイルの名前は、ページの
	// ディレクトリからの相対パスで書いてある。
	ExamplesDir string
	// ExampleFiles は、例のファイルの名前の型（path.Match）。空なら ExamplesDir の下のすべてのファイル。
	ExampleFiles []string
	// IncludesDir は、ページに入れる文（RenderPartial）を置くディレクトリ。SyntaxJekyll だけで使う。
	IncludesDir string
	// GlossaryDir は、用語の定義（YAML）を置くディレクトリ。SyntaxJekyll だけで使う。
	GlossaryDir string
	// ExcludedDirs は、PagesDir と ExamplesDir の下で読まないディレクトリの名前。
	ExcludedDirs []string
	// FlagPages は、コンポーネントの起動オプションの一覧のページ（PagesDir からの相対パス）。先に並べる順。
	// docsComponentPlaceholder はコンポーネントの名前に置き換わる。
	FlagPages []string
	// FeatureGatePages は、feature gate を説明するページ（PagesDir からの相対パス）。docsNamePlaceholder は feature gate の
	// 名前に置き換わる。docsNamePlaceholder のないものは、すべての feature gate を並べたページ。
	FeatureGatePages []string
	// Shortcodes は、ショートコードの直し方。ここにないものは、SyntaxHugo では本文から外し、SyntaxJekyll では、省いたことを
	// 元のページへのリンクと一緒に出す。
	Shortcodes []DocShortcode
	// Headings は、見出しの名前（RenderHeading の引数、SyntaxJekyll の capture の名前）と見出し。
	Headings []DocHeading
	// Variables は、SyntaxJekyll のページの中の変数。
	Variables []DocVariable
}

// IsPage は、p がページのファイルを指す、正規化した相対パスかを返す。
func (l DocsLayout) IsPage(p string) bool {
	return isUnder(p, l.PagesDir) && strings.HasSuffix(p, ".md") && !l.excluded(p)
}

// IsExample は、p が例のファイルを指す、正規化した相対パスかを返す。
func (l DocsLayout) IsExample(p string) bool {
	return isUnder(p, l.ExamplesDir) && !l.IsPage(p) && !l.excluded(p) &&
		(len(l.ExampleFiles) == 0 || slices.ContainsFunc(l.ExampleFiles, func(pattern string) bool {
			ok, err := path.Match(pattern, path.Base(p))
			return err == nil && ok
		}))
}

// IsPartial は、p がページに入れる文か用語の定義のファイルを指す、正規化した相対パスかを返す。
func (l DocsLayout) IsPartial(p string) bool {
	return isUnder(p, l.IncludesDir) && strings.HasSuffix(p, ".md") ||
		isUnder(p, l.GlossaryDir) && (strings.HasSuffix(p, ".yaml") || strings.HasSuffix(p, ".yml"))
}

func (l DocsLayout) excluded(p string) bool {
	dirs := strings.Split(path.Dir(p), "/")
	return slices.ContainsFunc(l.ExcludedDirs, func(name string) bool { return slices.Contains(dirs, name) })
}

// DocsFormat は、公式ドキュメントのブランチの探し方と、ページの置き場所と書き方。
type DocsFormat struct {
	// Branches は、docs を探すブランチ。使う順。docsVersionPlaceholder はバージョンに置き換わる。
	Branches []string
	// Layouts は、ページの置き場所と書き方。ブランチの中を順に見て、ページがあった最初のものを使う（LayoutOf）。
	Layouts []DocsLayout
}

// Equal は、f と o が同じ読み方かを返す。
func (f DocsFormat) Equal(o DocsFormat) bool { return reflect.DeepEqual(f, o) }

// LayoutOf は、pages の置き場所と書き方を返す。バージョンの番号でなく、ページのパスから決める。Layouts を順に見て、
// ページが1つでもある最初のものを返し、どれにもなければ最初のものを返す。
func (f DocsFormat) LayoutOf(pages []DocFile) DocsLayout {
	for _, l := range f.Layouts {
		if slices.ContainsFunc(pages, func(p DocFile) bool { return l.IsPage(p.Path) }) {
			return l
		}
	}
	if len(f.Layouts) == 0 {
		return DocsLayout{}
	}
	return f.Layouts[0]
}

const (
	// docsComponentPlaceholder は、DocsLayout.FlagPages の中でコンポーネントの名前に置き換わる文字。
	docsComponentPlaceholder = "{component}"
	// docsNamePlaceholder は、DocsLayout.FeatureGatePages の中で feature gate の名前に置き換わる文字。
	docsNamePlaceholder = "{name}"
)

// docsVersionPlaceholder は、DocsFormat.Branches と DocVariable.Value の中で "1.36" の形のバージョンに置き換わる文字。
const docsVersionPlaceholder = "{version}"

// BranchesFor は、バージョン v の docs を探すブランチを、使う順に返す。
func (f DocsFormat) BranchesFor(v KubeVersion) []string {
	out := make([]string, len(f.Branches))
	for i, b := range f.Branches {
		out[i] = strings.ReplaceAll(b, docsVersionPlaceholder, v.String())
	}
	return out
}

var (
	// docsBranchPattern は、バージョンを入れたあとのブランチの名前。取り出し元はブランチの名前を git の引数とディレクトリの
	// 名前に使うので、オプションに見えるもの（先頭の -）と、ほかのディレクトリを指すもの（/ と先頭の .）を受け付けない。
	docsBranchPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	docsNamePattern   = regexp.MustCompile(`^[\w-]+(?:[./][\w-]+)*$`)
	// docsDirPattern と docsFilePattern は、取り出し元が sparse-checkout の型にも使うので、使える文字を絞る。
	docsDirPattern  = regexp.MustCompile(`^\w[\w.-]*(?:/\w[\w.-]*)*$`)
	docsFilePattern = regexp.MustCompile(`^[\w*][\w.*-]*$`)
)

// Validate は、f の形を確かめる。形が違えば ErrInvalidArgument を包んで返す。
func (f DocsFormat) Validate() error {
	if len(f.Branches) == 0 {
		return fmt.Errorf("docs format has no branch: %w", ErrInvalidArgument)
	}
	for i, b := range f.BranchesFor(KubeVersion{Major: 1}) {
		if !docsBranchPattern.MatchString(b) {
			return fmt.Errorf("branches[%d] %q is not a branch name of letters, digits, '.', '_' and '-': %w", i, f.Branches[i], ErrInvalidArgument)
		}
		if slices.Contains(f.Branches[:i], f.Branches[i]) {
			return fmt.Errorf("branches[%d]: duplicate branch %q: %w", i, f.Branches[i], ErrInvalidArgument)
		}
	}
	if len(f.Layouts) == 0 {
		return fmt.Errorf("docs format has no layout: %w", ErrInvalidArgument)
	}
	for i, l := range f.Layouts {
		if err := l.validate(); err != nil {
			return fmt.Errorf("layouts[%d]: %w", i, err)
		}
	}
	return nil
}

func (l DocsLayout) validate() error {
	renders, ok := docRenders[l.Syntax]
	if !ok {
		return fmt.Errorf("unknown syntax %q: %w", l.Syntax, ErrInvalidArgument)
	}
	if l.PagesDir == "" {
		return fmt.Errorf("pages_dir is required: %w", ErrInvalidArgument)
	}
	if l.Syntax != SyntaxJekyll && (l.IncludesDir != "" || l.GlossaryDir != "" || len(l.Variables) > 0) {
		return fmt.Errorf("write includes_dir, glossary_dir and variables only for %s: %w", SyntaxJekyll, ErrInvalidArgument)
	}
	for _, d := range []string{l.PagesDir, l.ExamplesDir, l.IncludesDir, l.GlossaryDir} {
		if d != "" && !docsDirPattern.MatchString(d) {
			return fmt.Errorf("%q is not a directory in the repository: %w", d, ErrInvalidArgument)
		}
	}
	for _, d := range l.ExcludedDirs {
		if !docsDirPattern.MatchString(d) || strings.Contains(d, "/") {
			return fmt.Errorf("excluded_dirs %q is not the name of one directory: %w", d, ErrInvalidArgument)
		}
	}
	for placeholder, pages := range map[string][]string{docsComponentPlaceholder: l.FlagPages, docsNamePlaceholder: l.FeatureGatePages} {
		for _, p := range pages {
			if file := strings.ReplaceAll(p, placeholder, "x"); !docsDirPattern.MatchString(file) || !strings.HasSuffix(file, ".md") {
				return fmt.Errorf("%q is not a page (.md) under pages_dir, with %s as the only placeholder: %w", p, placeholder, ErrInvalidArgument)
			}
		}
	}
	for _, p := range l.ExampleFiles {
		if !docsFilePattern.MatchString(p) {
			return fmt.Errorf("example_files %q is not a file name of letters, digits, '*', '.', '_' and '-': %w", p, ErrInvalidArgument)
		}
	}
	if err := validateNames("shortcodes", l.Shortcodes, func(sc DocShortcode) (string, error) { return sc.Name, sc.validate(renders) }); err != nil {
		return err
	}
	if err := validateNames("headings", l.Headings, func(h DocHeading) (string, error) { return h.Name, requireBoth(h.Name, h.Text) }); err != nil {
		return err
	}
	return validateNames("variables", l.Variables, func(v DocVariable) (string, error) {
		if strings.ContainsAny(strings.ReplaceAll(v.Value, docsVersionPlaceholder, ""), "{}") {
			return v.Name, fmt.Errorf("%q: %q has a placeholder other than %s: %w", v.Name, v.Value, docsVersionPlaceholder, ErrInvalidArgument)
		}
		return v.Name, requireBoth(v.Name, v.Value)
	})
}

// validateNames は、list の項目を1つずつ check で確かめ、同じ名前が2つあれば誤りにする。
func validateNames[T any](what string, list []T, check func(T) (string, error)) error {
	seen := make(map[string]bool, len(list))
	for i, v := range list {
		name, err := check(v)
		if err != nil {
			return fmt.Errorf("%s[%d]: %w", what, i, err)
		}
		if seen[name] {
			return fmt.Errorf("%s[%d]: duplicate name %q: %w", what, i, name, ErrInvalidArgument)
		}
		seen[name] = true
	}
	return nil
}

func requireBoth(name, value string) error {
	if name == "" || value == "" {
		return fmt.Errorf("%q: name and its text are required: %w", name, ErrInvalidArgument)
	}
	return nil
}

// validate は、sc の形と、直し方が renders のどれかであることを確かめる。
func (sc DocShortcode) validate(renders []DocRender) error {
	switch {
	case !docsNamePattern.MatchString(sc.Name):
		return fmt.Errorf("%q is not a shortcode name: %w", sc.Name, ErrInvalidArgument)
	case !slices.Contains(renders, sc.Render):
		return fmt.Errorf("%q: render %q is not one of %q: %w", sc.Name, sc.Render, renders, ErrInvalidArgument)
	case strings.Contains(sc.Name, "/") && sc.Render != RenderPartial && sc.Render != RenderNone:
		return fmt.Errorf("%q: a name with a directory is only for %s and %s: %w", sc.Name, RenderPartial, RenderNone, ErrInvalidArgument)
	case sc.Render == RenderCallout && sc.Label == "":
		return fmt.Errorf("%q: %s needs label: %w", sc.Name, RenderCallout, ErrInvalidArgument)
	case sc.Render != RenderCallout && sc.Render != RenderFeatureState && sc.Label != "":
		return fmt.Errorf("%q: write label only for %s and %s: %w", sc.Name, RenderCallout, RenderFeatureState, ErrInvalidArgument)
	case sc.Render != RenderCodeBlock && sc.Language != "":
		return fmt.Errorf("%q: write language only for %s: %w", sc.Name, RenderCodeBlock, ErrInvalidArgument)
	}
	return nil
}

// shortcodeTable は、ショートコードの名前から直し方を引く表。ない名前は、ゼロ値（直し方が空）になる。
func (l DocsLayout) shortcodeTable() map[string]DocShortcode {
	out := make(map[string]DocShortcode, len(l.Shortcodes))
	for _, sc := range l.Shortcodes {
		out[sc.Name] = sc
	}
	return out
}

// headingTable は、見出しの名前から見出しを引く表。
func (l DocsLayout) headingTable() map[string]string {
	out := make(map[string]string, len(l.Headings))
	for _, h := range l.Headings {
		out[h.Name] = h.Text
	}
	return out
}
