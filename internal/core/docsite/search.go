package docsite

import (
	"cmp"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 説明パネルの「使い方」のタブで、名前が出てくる docs のページを探して並べる（#773）。

// Page は、docs の1ページの front matter と本文。
type Page struct {
	// Path は、リポジトリからの相対パス（DocFile.Path）。
	Path string
	// Title は front matter の title。なければファイルの名前。
	Title string
	// ContentType は front matter の content_type（concept、api_reference、tool-reference、feature_gate など）。
	ContentType string
	// APIMetadata は front matter の api_metadata。そのページが説明する種類。
	APIMetadata []APIMetadata
	// Body は、front matter を除いた本文（Markdown と Hugo のショートコード）。
	Body string
}

// APIMetadata は、ページの front matter の api_metadata の1項目。
type APIMetadata struct {
	// APIVersion は "apps/v1" か "v1"（core の group）の形。
	APIVersion string
	Kind       string
}

// ParsePage は、docs の Markdown のファイルを読む。front matter は YAML の一部だけ（直下の title と
// content_type、api_metadata の並びの apiVersion と kind）を行ごとに読む。front matter がなければ全体を本文にする。
func ParsePage(f domain.DocFile) Page {
	text := strings.ReplaceAll(string(f.Content), "\r\n", "\n")
	p := Page{Path: f.Path, Body: text}
	front, body, ok := cutFrontMatter(text)
	if !ok {
		p.Title = fileTitle(f.Path)
		return p
	}
	p.Body = body
	inAPIMetadata := false
	for line := range strings.SplitSeq(front, "\n") {
		indented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "-")
		key, value, _ := strings.Cut(strings.TrimSpace(line), ":")
		value = unquote(strings.TrimSpace(value))
		if !indented {
			inAPIMetadata = key == "api_metadata"
			switch key {
			case "title":
				p.Title = value
			case "content_type":
				p.ContentType = value
			}
			continue
		}
		if !inAPIMetadata {
			continue
		}
		if item, ok := strings.CutPrefix(strings.TrimSpace(line), "-"); ok {
			p.APIMetadata = append(p.APIMetadata, APIMetadata{})
			key, value, _ = strings.Cut(strings.TrimSpace(item), ":")
			value = unquote(strings.TrimSpace(value))
		}
		if len(p.APIMetadata) == 0 {
			// 並びでなく1つの項目の形（api_metadata: の下に apiVersion: と kind:）。
			p.APIMetadata = append(p.APIMetadata, APIMetadata{})
		}
		last := &p.APIMetadata[len(p.APIMetadata)-1]
		switch key {
		case "apiVersion":
			last.APIVersion = value
		case "kind":
			last.Kind = value
		}
	}
	if p.Title == "" {
		p.Title = fileTitle(f.Path)
	}
	return p
}

// cutFrontMatter は、ページの文を front matter と本文に分ける。front matter がなければ false を返す。
func cutFrontMatter(text string) (front, body string, ok bool) {
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return "", text, false
	}
	if front, body, ok = strings.Cut(rest, "\n---\n"); ok {
		return front, body, true
	}
	if front, ok = strings.CutSuffix(rest, "\n---"); ok {
		return front, "", true
	}
	return "", text, false
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

func fileTitle(p string) string {
	name := p[strings.LastIndex(p, "/")+1:]
	if name == "_index.md" {
		dir := strings.TrimSuffix(p, "/_index.md")
		name = dir[strings.LastIndex(dir, "/")+1:]
	}
	return strings.TrimSuffix(name, ".md")
}

// Match は、名前が出てくる1ページ。
type Match struct {
	Path  string
	Title string
	// Snippet は、名前が最初に出てくる行の前後の文章。ショートコードと HTML のタグを外し、SnippetLength 文字まで。
	Snippet string
	// Count は、本文に名前が出てくる回数。
	Count int
	// Primary は、その名前そのものを説明するページ（API リファレンス、feature gate のページ、起動オプションの一覧）。
	Primary bool
}

// SnippetLength は、Match.Snippet の長さの上限（文字の数）。
const SnippetLength = 300

// Query は、docs のページで探す名前と、並べ方。KindQuery、FeatureGateQuery、FlagQuery で作る。
type Query struct {
	name string
	// literal は、名前が出てくるページなら必ず本文に含む文字列。正規表現を使う前に、関係のないページを外す。
	literal string
	pattern *regexp.Regexp
	// preferred は、本文の中で、文章の切り出しに先に使う出てくる位置の型（起動オプションの一覧の、その起動オプションの
	// 行）。なければ最初に出てくる位置を使う。
	preferred *regexp.Regexp
	// primary は、置き場所と書き方が domain.DocsLayout のページが、その名前そのものを説明するページなら、その中での順（小さいほど先）と
	// true を返す。
	primary func(Page, domain.DocsLayout) (int, bool)
}

// Name は、探す名前（起動オプションは先頭に -- を付けた形）。
func (q Query) Name() string { return q.name }

// KindQuery は、種類 gvk を探す。本文に Kind が単語として（複数形も）出てくるページと、front matter の
// api_metadata にその種類があるページを返す。api_metadata にあるページを先に、そのうち同じ API バージョンの API リファレンス、
// ほかの API バージョンの API リファレンス、概念などのページの順に並べる。Kind が空なら ErrInvalidArgument を返す。
func KindQuery(gvk domain.GroupVersionKind) (Query, error) {
	if !isIdentifier(gvk.Kind) {
		return Query{}, fmt.Errorf("kind %q: %w", gvk.Kind, domain.ErrInvalidArgument)
	}
	forms := []string{regexp.QuoteMeta(gvk.Kind) + "(?:s|es)?"}
	if stem, ok := strings.CutSuffix(gvk.Kind, "y"); ok {
		forms = append(forms, regexp.QuoteMeta(stem)+"ies")
	}
	return Query{
		name:    gvk.Kind,
		literal: strings.TrimSuffix(gvk.Kind, "y"),
		pattern: regexp.MustCompile(`\b(?:` + strings.Join(forms, "|") + `)\b`),
		primary: func(p Page, _ domain.DocsLayout) (int, bool) {
			best, found := 0, false
			for _, m := range p.APIMetadata {
				group, version := splitAPIVersion(m.APIVersion)
				if m.Kind != gvk.Kind || group != gvk.Group {
					continue
				}
				order := 2
				if p.ContentType == "api_reference" {
					order = 1
					if version == gvk.Version {
						order = 0
					}
				}
				if !found || order < best {
					best, found = order, true
				}
			}
			return best, found
		},
	}, nil
}

// FeatureGateQuery は、feature gate name を探す。feature gate のページ（domain.DocsLayout.FeatureGatePages）を先に並べる。
// name が識別子の形でなければ ErrInvalidArgument を返す。
func FeatureGateQuery(name string) (Query, error) {
	if !isIdentifier(name) {
		return Query{}, fmt.Errorf("feature gate %q: %w", name, domain.ErrInvalidArgument)
	}
	pattern := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
	return Query{
		name:    name,
		literal: name,
		pattern: pattern,
		primary: func(p Page, l domain.DocsLayout) (int, bool) {
			i := pageIndex(l, l.FeatureGatePages, domain.DocsNamePlaceholder, name, p.Path)
			// すべての feature gate を並べたページは、その名前があるときだけ、その名前を説明するページになる。
			return i, i >= 0 && (strings.Contains(l.FeatureGatePages[i], domain.DocsNamePlaceholder) || pattern.MatchString(p.Body))
		},
	}, nil
}

// FlagQuery は、component の起動オプション name（先頭の -- を付けない）を探す。--name のうしろに英数字と - が
// 続かないものを数える。コンポーネントの起動オプションの一覧（domain.DocsLayout.FlagPages）を先に並べる。name が空か、英数字、-、. と _ のほかの文字を含むなら ErrInvalidArgument を返す。
func FlagQuery(component domain.ComponentName, name string) (Query, error) {
	if name == "" || strings.TrimLeft(strings.ToLower(name), "abcdefghijklmnopqrstuvwxyz0123456789-._") != "" || strings.HasPrefix(name, "-") {
		return Query{}, fmt.Errorf("flag %q: %w", name, domain.ErrInvalidArgument)
	}
	return Query{
		name:      "--" + name,
		literal:   "--" + name,
		preferred: regexp.MustCompile(`<td colspan="2">(--` + regexp.QuoteMeta(name) + `)(?:[^A-Za-z0-9-]|$)`),
		pattern:   regexp.MustCompile(`(?:^|[^A-Za-z0-9-])(--` + regexp.QuoteMeta(name) + `)(?:[^A-Za-z0-9-]|$)`),
		primary: func(p Page, l domain.DocsLayout) (int, bool) {
			i := pageIndex(l, l.FlagPages, domain.DocsComponentPlaceholder, string(component), p.Path)
			return i, i >= 0
		},
	}, nil
}

// pageIndex は、pages（PagesDir からの相対パス）の placeholder を value に置き換えたもののうち、p を指すものの番号を返す。
// なければ -1。
func pageIndex(l domain.DocsLayout, pages []string, placeholder, value, p string) int {
	return slices.IndexFunc(pages, func(rel string) bool {
		return p == l.PagesDir+"/"+strings.ReplaceAll(rel, placeholder, value)
	})
}

var identifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

func isIdentifier(s string) bool { return identifier.MatchString(s) }

// splitAPIVersion は "apps/v1" を apps と v1 に、"v1" を "" と v1 に分ける。
func splitAPIVersion(apiVersion string) (group, version string) {
	if g, v, ok := strings.Cut(apiVersion, "/"); ok {
		return g, v
	}
	return "", apiVersion
}

// Search は、pages のうち名前が出てくるページを、次の順に並べて返す。
//  1. その名前そのものを説明するページ（Match.Primary。出てくる回数が 0 でも返す）
//  2. 題名に名前が出てくるページ（Pod のようによく出る名前で、関係の薄いページが上に来ないように）
//  3. そのほか。出てくる回数の多い順
//
// 同じ順のものはパスの順にする。layout は、pages の置き場所と書き方。
func (q Query) Search(pages []Page, layout domain.DocsLayout) []Match {
	shortcodes := shortcodeTable(layout)
	type ranked struct {
		m           Match
		tier, order int
	}
	var found []ranked
	for _, p := range pages {
		var locs []int
		if strings.Contains(p.Body, q.literal) {
			locs = q.locations(p.Body)
		}
		order, primary := q.primary(p, layout)
		inTitle := q.pattern.MatchString(p.Title)
		if len(locs) == 0 && !primary && !inTitle {
			continue
		}
		tier := 2
		switch {
		case primary:
			tier = 0
		case inTitle:
			tier = 1
		}
		m := Match{Path: p.Path, Title: p.Title, Count: len(locs), Primary: primary}
		if len(locs) > 0 {
			m.Snippet = q.snippet(p.Body, q.snippetAt(p.Body, locs[0]), shortcodes)
		} else {
			m.Snippet = truncateRunes(docPlainText(p.Body, shortcodes), 0, SnippetLength)
		}
		found = append(found, ranked{m: m, tier: tier, order: order})
	}
	slices.SortFunc(found, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(a.tier, b.tier), cmp.Compare(a.order, b.order),
			cmp.Compare(b.m.Count, a.m.Count), cmp.Compare(a.m.Path, b.m.Path))
	})
	out := make([]Match, len(found))
	for i, r := range found {
		out[i] = r.m
	}
	return out
}

// locations は、本文で名前が出てくる位置（バイトの位置）を返す。HTML のコメントの中は数えない。
func (q Query) locations(body string) []int {
	body = blankComments(body)
	var out []int
	for _, m := range q.pattern.FindAllStringSubmatchIndex(body, -1) {
		start := m[0]
		if len(m) >= 4 && m[2] >= 0 {
			start = m[2]
		}
		out = append(out, start)
	}
	return out
}

// blankComments は、HTML のコメント（<!-- ... -->）を同じ長さの空白にする（位置を変えずに数えないため）。
func blankComments(s string) string {
	return htmlComment.ReplaceAllStringFunc(s, func(c string) string {
		return strings.Map(func(r rune) rune {
			if r == '\n' {
				return r
			}
			return ' '
		}, c)
	})
}

var htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

// snippetAt は、文章を切り出す位置を返す。preferred に合う位置があればそこ、なければ first。
func (q Query) snippetAt(body string, first int) int {
	if q.preferred == nil {
		return first
	}
	if m := q.preferred.FindStringSubmatchIndex(body); m != nil {
		return m[2]
	}
	return first
}

// snippet は、本文の at の位置を含む文のまとまり（空行で区切った範囲）の文章を返す。ショートコードの中にしか名前が
// ないなど、外したあとに文章がほとんど残らなければ、次のまとまりを足す。長ければ名前のまわりを切り出す。
func (q Query) snippet(body string, at int, shortcodes map[string]domain.DocShortcode) string {
	lines := strings.Split(body, "\n")
	first, last := paragraph(lines, strings.Count(body[:at], "\n"))
	text := docPlainText(strings.Join(lines[first:last+1], "\n"), shortcodes)
	for extra := 0; len([]rune(text)) < snippetMinimum && extra < 2; extra++ {
		next := last + 1
		for next < len(lines) && strings.TrimSpace(lines[next]) == "" {
			next++
		}
		if next >= len(lines) {
			break
		}
		_, last = paragraph(lines, next)
		text = docPlainText(strings.Join(lines[first:last+1], "\n"), shortcodes)
	}
	center := 0
	if loc := q.pattern.FindStringIndex(text); loc != nil {
		center = len([]rune(text[:loc[0]]))
	}
	return truncateRunes(text, center, SnippetLength)
}

// snippetMinimum は、snippet が次のまとまりを足す長さ（文字の数）。
const snippetMinimum = 60

// paragraphLines は、paragraph が line から前とうしろに見る行の数の上限。
const paragraphLines = 12

// paragraph は、line を含む、空行とコードの囲みで区切った行の範囲を返す（前とうしろに paragraphLines 行まで）。
func paragraph(lines []string, line int) (first, last int) {
	boundary := func(i int) bool {
		t := strings.TrimSpace(lines[i])
		return t == "" || strings.HasPrefix(t, "```")
	}
	first, last = line, line
	for first > 0 && line-first < paragraphLines && !boundary(first-1) {
		first--
	}
	for last+1 < len(lines) && last-line < paragraphLines && !boundary(last+1) {
		last++
	}
	return first, last
}

// truncateRunes は、s が n 文字を超えるなら、center の文字が入るように n 文字を切り出し、切ったほうに … を付ける。
func truncateRunes(s string, center, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	start := max(0, min(center-n/3, len(r)-n))
	out := string(r[start : start+n])
	if start > 0 {
		out = "…" + out
	}
	if start+n < len(r) {
		out += "…"
	}
	return out
}

// docPlainText は、Markdown とショートコードと HTML を外した、一続きの文章を返す。用語（RenderGlossary）は文字を残す。
func docPlainText(s string, shortcodes map[string]domain.DocShortcode) string {
	s = htmlComment.ReplaceAllString(s, " ")
	s = omittedLine.ReplaceAllString(s, " ")
	s = shortcode.ReplaceAllStringFunc(s, func(m string) string {
		sc := parseShortcode(m)
		if shortcodes[sc.name].Render == domain.RenderGlossary && !sc.closing {
			return sc.glossaryText()
		}
		return " "
	})
	s = mdLink.ReplaceAllString(s, "$1")
	s = htmlTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.NewReplacer("**", "", "\\", "").Replace(s)
	s = headingMark.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(s), " ")
}

var (
	// shortcode は、Hugo のショートコードの1つのタグ（{{< name args >}}、{{% name args %}}、{{< /name >}}）。
	shortcode    = regexp.MustCompile(`\{\{[<%]\s*/?\s*[\w.-]+(?:\s[^}]*?)?\s*/?[>%]\}\}`)
	omittedLine  = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(omittedMark) + `.*$`)
	mdLink       = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	htmlTag      = regexp.MustCompile(`</?[A-Za-z][A-Za-z0-9-]*(?:\s[^<>]*)?/?>`)
	headingMark  = regexp.MustCompile(`(?m)^\s*#{1,6}\s+`)
	scName       = regexp.MustCompile(`^\{\{[<%]\s*(/?)\s*([\w.-]+)`)
	scKeyValue   = regexp.MustCompile(`([\w-]+)\s*=\s*"([^"]*)"`)
	scPositional = regexp.MustCompile(`"([^"]*)"|([^\s"]+)`)
)

// shortcodeTag は、1つのショートコードのタグを読んだもの。
type shortcodeTag struct {
	name       string
	closing    bool
	args       map[string]string
	positional []string
}

// glossaryText は、RenderGlossary のショートコードの、文の中に出す文字を返す。
func (sc shortcodeTag) glossaryText() string {
	return cmp.Or(sc.args["text"], sc.args["term_id"])
}

func parseShortcode(tag string) shortcodeTag {
	m := scName.FindStringSubmatch(tag)
	if m == nil {
		return shortcodeTag{}
	}
	sc := shortcodeTag{name: m[2], closing: m[1] == "/", args: map[string]string{}}
	rest := strings.TrimSpace(tag[len(m[0]):])
	rest = strings.TrimSpace(strings.TrimRight(rest, "<>%}/ "))
	for _, kv := range scKeyValue.FindAllStringSubmatch(rest, -1) {
		sc.args[kv[1]] = kv[2]
	}
	for _, p := range scPositional.FindAllStringSubmatch(scKeyValue.ReplaceAllString(rest, " "), -1) {
		sc.positional = append(sc.positional, cmp.Or(p[1], p[2]))
	}
	return sc
}
