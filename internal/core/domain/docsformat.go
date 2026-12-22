package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// このファイルは、公式ドキュメント（kubernetes/website）の読み方のうち、サイトのバージョンで変わりうるもの（ブランチの名前、
// ショートコードの名前、見出しの言葉）を値で表す。値は外側から渡し（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」、#834）、中心のパッケージは、名前で選ばれた直し方の実装（docmarkdown.go）だけを持つ。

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
	// RenderHeading は、引数の名前の見出し（DocsFormat.Headings）にする。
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
)

var docRenders = []DocRender{
	RenderCallout, RenderCodeBlock, RenderCodeSample, RenderGlossary, RenderHeading, RenderLink, RenderFeatureState,
	RenderVersionSkew, RenderSiteParam, RenderTab, RenderFigure, RenderAPILink,
}

// DocShortcode は、1つの Hugo のショートコードの直し方。
type DocShortcode struct {
	// Name は、ショートコードの名前（例: code_sample）。
	Name   string
	Render DocRender
	// Label は、RenderCallout の頭に付ける言葉。ほかの直し方では空。
	Label string
	// Language は、RenderCodeBlock で、ショートコードに言語がないときの言語。ほかの直し方では空。
	Language string
}

// DocHeading は、見出しのショートコードの引数の名前と、ページに出す見出し。
type DocHeading struct {
	Name, Text string
}

// DocsFormat は、公式ドキュメントのブランチの探し方と、ページの書き方の読み方。
type DocsFormat struct {
	// Branches は、docs を探すブランチ。使う順。docsVersionPlaceholder はバージョンに置き換わる。
	Branches []string
	// Shortcodes は、ショートコードの直し方。ここにないショートコードは本文から外す。
	Shortcodes []DocShortcode
	// Headings は、RenderHeading の見出し。
	Headings []DocHeading
}

// Equal は、f と o が同じ読み方かを返す。
func (f DocsFormat) Equal(o DocsFormat) bool {
	return slices.Equal(f.Branches, o.Branches) && slices.Equal(f.Shortcodes, o.Shortcodes) && slices.Equal(f.Headings, o.Headings)
}

// docsVersionPlaceholder は、DocsFormat.Branches の中で "1.36" の形のバージョンに置き換わる文字。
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
	docsNamePattern   = regexp.MustCompile(`^[\w-]+$`)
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
	shortcodes := make(map[string]bool, len(f.Shortcodes))
	for i, sc := range f.Shortcodes {
		if err := sc.validate(); err != nil {
			return fmt.Errorf("shortcodes[%d]: %w", i, err)
		}
		if shortcodes[sc.Name] {
			return fmt.Errorf("shortcodes[%d]: duplicate shortcode %q: %w", i, sc.Name, ErrInvalidArgument)
		}
		shortcodes[sc.Name] = true
	}
	headings := make(map[string]bool, len(f.Headings))
	for i, h := range f.Headings {
		if h.Name == "" || h.Text == "" {
			return fmt.Errorf("headings[%d] %q: name and text are required: %w", i, h.Name, ErrInvalidArgument)
		}
		if headings[h.Name] {
			return fmt.Errorf("headings[%d]: duplicate heading %q: %w", i, h.Name, ErrInvalidArgument)
		}
		headings[h.Name] = true
	}
	return nil
}

func (sc DocShortcode) validate() error {
	switch {
	case !docsNamePattern.MatchString(sc.Name):
		return fmt.Errorf("%q is not a shortcode name: %w", sc.Name, ErrInvalidArgument)
	case !slices.Contains(docRenders, sc.Render):
		return fmt.Errorf("%q: unknown render %q: %w", sc.Name, sc.Render, ErrInvalidArgument)
	case (sc.Render == RenderCallout) != (sc.Label != ""):
		return fmt.Errorf("%q: write label for %s, and only for it: %w", sc.Name, RenderCallout, ErrInvalidArgument)
	case sc.Render != RenderCodeBlock && sc.Language != "":
		return fmt.Errorf("%q: write language only for %s: %w", sc.Name, RenderCodeBlock, ErrInvalidArgument)
	}
	return nil
}

// shortcodeTable は、ショートコードの名前から直し方を引く表。ない名前は、ゼロ値（直し方が空）になる。
func (f DocsFormat) shortcodeTable() map[string]DocShortcode {
	out := make(map[string]DocShortcode, len(f.Shortcodes))
	for _, sc := range f.Shortcodes {
		out[sc.Name] = sc
	}
	return out
}

// headingTable は、見出しの名前から見出しを引く表。
func (f DocsFormat) headingTable() map[string]string {
	out := make(map[string]string, len(f.Headings))
	for _, h := range f.Headings {
		out[h.Name] = h.Text
	}
	return out
}
