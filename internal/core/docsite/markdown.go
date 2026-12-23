package docsite

import (
	"cmp"
	"fmt"
	"html"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 説明パネルの「使い方」のタブで、docs のページの本文を読めるようにする（#773）。Hugo のショートコードと HTML を、
// 画面が描ける Markdown の一部（見出し、文、リスト、コード、引用、表、リンク、強調）に直す。

// LinkScheme は、Site.Markdown が docs の中のページへのリンクに付ける URL のスキーム。docs:<ページのパス>#<見出し>
// の形で、画面はこのリンクをパネルの中で開く。
const LinkScheme = "docs:"

// SiteURL は、docs の中にないページへのリンクに付ける、公式のサイトの URL。
const SiteURL = "https://kubernetes.io"

// Site は、同じバージョンの docs の全体を、1つの読み方で読んだもの。
type Site struct {
	Version domain.KubeVersion
	// Layout は、ページの置き場所と書き方。
	Layout domain.DocsLayout
	// Pages は、docs のページ。domain.SyntaxJekyll の本文は、Hugo のショートコードと Markdown に直してある（jekyll.go）。
	Pages []Page
	// pages は、サイトの URL のパス（/docs/concepts/workloads/pods/）からページのパスへ。
	pages map[string]string
	// examples は、例のファイルの domain.DocsLayout.ExamplesDir からのパスから中身へ。
	examples map[string]string
	// shortcodes と headings は、domain.DocsLayout の名前から引く表。
	shortcodes map[string]domain.DocShortcode
	headings   map[string]string
}

// New は、docs の全体と読み方 format から Site を作る。format は Validate を通っている前提。
func New(docs domain.Docs, format domain.DocsFormat) Site {
	layout := format.LayoutOf(docs.Pages)
	s := Site{
		Version: docs.Version, Layout: layout, Pages: make([]Page, len(docs.Pages)),
		pages: map[string]string{}, examples: map[string]string{},
		shortcodes: shortcodeTable(layout), headings: headingTable(layout),
	}
	for _, f := range docs.Examples {
		s.examples[strings.TrimPrefix(f.Path, layout.ExamplesDir+"/")] = string(f.Content)
	}
	for i, f := range docs.Pages {
		s.pages[urlPath(layout, f.Path)] = f.Path
		s.Pages[i] = ParsePage(f)
	}
	if layout.Syntax == domain.SyntaxJekyll {
		jekyll := newJekyllSite(s, docs)
		for i, f := range docs.Pages {
			s.Pages[i].Body = jekyll.pageBody(f)
		}
	}
	return s
}

// urlPath は、ページのパスをサイトの URL のパスにする（content/en/docs/a/b.md → /docs/a/b/、
// content/en/docs/a/_index.md → /docs/a/。domain.SyntaxJekyll では docs/a/index.md → /docs/a/）。
func urlPath(l domain.DocsLayout, p string) string {
	p = "/docs" + strings.TrimSuffix(strings.TrimPrefix(p, l.PagesDir), ".md")
	if l.Syntax == domain.SyntaxJekyll {
		p = strings.TrimSuffix(p, "/index")
	} else {
		p = strings.TrimSuffix(p, "_index")
	}
	return strings.ToLower(strings.TrimSuffix(p, "/") + "/")
}

// resolveLink は、ページ from の中のリンク先 target を、docs の中のページなら LinkScheme の形に、サイトの
// ほかの場所なら SiteURL の URL に、そのほか（外のサイト、メールなど）はそのままにして返す。
func (s Site) resolveLink(from, target string) string {
	target = strings.TrimSpace(target)
	if target == "" || strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, LinkScheme) {
		return target
	}
	ref, fragment, _ := strings.Cut(target, "#")
	if ref == "" {
		return LinkScheme + from + "#" + fragment
	}
	if !strings.HasPrefix(ref, "/") {
		if strings.HasPrefix(ref, "docs/") {
			ref = "/" + ref
		} else {
			ref = path.Join(urlPath(s.Layout, from), ref)
		}
	}
	ref = strings.TrimSuffix(strings.TrimSuffix(ref, ".md"), "_index")
	ref = strings.TrimPrefix(ref, "/en")
	key := strings.ToLower(strings.TrimSuffix(path.Clean(ref), "/") + "/")
	suffix := ""
	if fragment != "" {
		suffix = "#" + fragment
	}
	if p, ok := s.pages[key]; ok {
		return LinkScheme + p + suffix
	}
	return SiteURL + key + suffix
}

// Markdown は、ページ p の本文を、画面が描ける Markdown に直す。
//   - HTML のコメントを外す。
//   - ショートコードを、domain.DocsLayout.Shortcodes で名前ごとに選んだ直し方（domain.DocRender）で直す。そこにないものは外す。
//   - リンク先を、docs の中のページなら LinkScheme の形に、サイトのほかの場所なら SiteURL の URL にする。
//   - 起動オプションの一覧（content_type: tool-reference）の HTML の表を、起動オプションごとの見出しと説明にする。
//     そのほかの HTML のタグは外す。
//
// コードブロックの中は、バージョンの文字（RenderVersionSkew と RenderSiteParam）のほかは変えない。
func (s Site) Markdown(p Page) string {
	body := htmlComment.ReplaceAllString(p.Body, "")
	// 改行をまたぐショートコードのタグを1行にする（行ごとに直すため）。
	body = shortcode.ReplaceAllStringFunc(body, func(tag string) string { return strings.ReplaceAll(tag, "\n", " ") })
	if p.ContentType == "tool-reference" {
		body = toolReferenceTable(body)
	}
	var out []string
	fence, quote := "", false
	for line := range strings.SplitSeq(body, "\n") {
		if fence != "" {
			if strings.HasPrefix(strings.TrimSpace(line), fence) || s.closesCodeBlock(line) {
				// 字下げを残す。リストの項目の中のコードブロックは、終わりに字下げがないと、項目がそこで終わったことになり、
				// 続きの文がコードとして表示される。
				indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
				out = append(out, prefixQuote(quote, indent+fence))
				fence = ""
				continue
			}
			out = append(out, prefixQuote(quote, s.versionShortcodes(line)))
			continue
		}
		if f := fenceOf(line); f != "" {
			fence = f
			out = append(out, prefixQuote(quote, line))
			continue
		}
		// 1行の中で閉じている ``` は、画面がコードブロックの始まりと読むので、` に直す。
		line = inlineFence.ReplaceAllString(line, "`$1`")
		converted := s.convertLine(p, line, &quote, &fence)
		out = append(out, converted...)
	}
	return strings.TrimSpace(collapseBlankLines(strings.Join(out, "\n"))) + "\n"
}

// convertLine は、コードブロックの外の1行を直す。引用とコードブロックの始まりと終わりを quote と fence に返す。
func (s Site) convertLine(p Page, line string, quote *bool, fence *string) []string {
	wasQuote := *quote
	text := shortcode.ReplaceAllStringFunc(line, func(tag string) string {
		sc := parseShortcode(tag)
		def := s.shortcodes[sc.name]
		switch def.Render {
		case domain.RenderCallout:
			*quote = !sc.closing
			if sc.closing {
				return ""
			}
			return "**" + def.Label + ":** "
		case domain.RenderCodeBlock:
			if !sc.closing {
				*fence = "```"
				return "\n```" + cmp.Or(firstOf(sc.positional), sc.args["lang"], def.Language)
			}
			return ""
		case domain.RenderCodeSample:
			return "\n" + s.codeSample(sc) + "\n"
		}
		return s.inlineShortcode(p, sc)
	})
	text = mdLinkTarget.ReplaceAllStringFunc(text, func(m string) string {
		sub := mdLinkTarget.FindStringSubmatch(m)
		return "](" + s.resolveLink(p.Path, sub[1]) + ")"
	})
	text = outsideCodeSpans(text, cleanHTML)
	if strings.TrimSpace(text) == "" {
		// ショートコードのタグだけの行（引用の終わりなど）は空行にする。
		return []string{""}
	}
	var out []string
	for i, l := range strings.Split(text, "\n") {
		out = append(out, prefixQuote(*quote || i == 0 && wasQuote, l))
	}
	return out
}

// versionShortcodes は、コードブロックの中のバージョンの文字のショートコード（RenderVersionSkew と RenderSiteParam）だけを直す。
func (s Site) versionShortcodes(line string) string {
	return shortcode.ReplaceAllStringFunc(line, func(tag string) string {
		sc := parseShortcode(tag)
		switch s.shortcodes[sc.name].Render {
		case domain.RenderVersionSkew, domain.RenderSiteParam:
			return s.inlineShortcode(Page{}, sc)
		}
		return tag
	})
}

func firstOf(ss []string) string {
	if len(ss) == 0 {
		return ""
	}
	return ss[0]
}

// inlineShortcode は、文の中に置くショートコードを文字にする。
func (s Site) inlineShortcode(p Page, sc shortcodeTag) string {
	if sc.closing {
		return ""
	}
	switch s.shortcodes[sc.name].Render {
	case domain.RenderGlossary:
		return sc.glossaryText()
	case domain.RenderHeading:
		return s.headings[firstOf(sc.positional)]
	case domain.RenderLink:
		return s.resolveLink(p.Path, firstOf(sc.positional))
	case domain.RenderFeatureState:
		state := cmp.Or(sc.args["state"], s.shortcodes[sc.name].Label)
		if v := sc.args["for_k8s_version"]; v != "" {
			return fmt.Sprintf("*FEATURE STATE: `Kubernetes %s [%s]`*", v, state)
		}
		if g := sc.args["feature_gate_name"]; g != "" {
			return fmt.Sprintf("*FEATURE STATE: `%s`*", g)
		}
		return ""
	case domain.RenderVersionSkew:
		return s.skew(sc.positional)
	case domain.RenderSiteParam:
		if firstOf(sc.positional) == "version" {
			return "v" + s.Version.String()
		}
		return ""
	case domain.RenderTab:
		if name := sc.args["name"]; name != "" {
			return "\n**" + name + "**\n"
		}
		return ""
	case domain.RenderFigure:
		if c := cmp.Or(sc.args["caption"], sc.args["alt"], sc.args["title"]); c != "" {
			return "*(Figure: " + c + ")*"
		}
		return ""
	case domain.RenderAPILink:
		page := sc.args["page"]
		if page == "" {
			return ""
		}
		anchor := ""
		if a := sc.args["anchor"]; a != "" {
			anchor = "#" + a
		}
		return "[" + cmp.Or(sc.args["text"], path.Base(page)) + "](" +
			s.resolveLink(p.Path, "/docs/reference/kubernetes-api/"+page+"/"+anchor) + ")"
	}
	return ""
}

// skew は、RenderVersionSkew のバージョンの文字を、ページのバージョンから作る。分からない引数には空を返す。
func (s Site) skew(args []string) string {
	minor := func(d int) string { return fmt.Sprintf("%d.%d", s.Version.Major, s.Version.Minor+d) }
	switch firstOf(args) {
	case "currentVersion", "latestVersion":
		return s.Version.String()
	case "prevMinorVersion":
		return minor(-1)
	case "nextMinorVersion":
		return minor(1)
	case "currentVersionAddMinor":
		if len(args) < 2 {
			return ""
		}
		d, err := strconv.Atoi(args[1])
		if err != nil {
			return ""
		}
		return minor(d)
	}
	return ""
}

// codeSample は、RenderCodeSample のショートコードを、例のファイルを中に入れたコードブロックにする。ファイルがなければ
// ファイルの名前だけを書く。
func (s Site) codeSample(sc shortcodeTag) string {
	file := sc.args["file"]
	if file == "" {
		return ""
	}
	content, ok := s.examples[strings.TrimPrefix(file, "/")]
	if !ok {
		return "*(Example file: `" + file + "`)*"
	}
	lang := cmp.Or(sc.args["language"], strings.TrimPrefix(path.Ext(file), "."))
	return "`" + file + "`\n\n```" + lang + "\n" + strings.TrimRight(content, "\n") + "\n```"
}

// closesCodeBlock は、line に RenderCodeBlock のショートコードの終わりのタグがあるかを返す。
func (s Site) closesCodeBlock(line string) bool {
	for _, tag := range shortcode.FindAllString(line, -1) {
		if sc := parseShortcode(tag); sc.closing && s.shortcodes[sc.name].Render == domain.RenderCodeBlock {
			return true
		}
	}
	return false
}

// fenceOf は、line がコードブロックの始まり（``` か ~~~）なら、その囲みの記号を返す。1行の中で閉じている ```...``` は、
// 文の中のコードなので、始まりと数えない。
func fenceOf(line string) string {
	t := strings.TrimSpace(line)
	for _, f := range []string{"```", "~~~"} {
		if strings.HasPrefix(t, f) && !inlineFence.MatchString(t) {
			return f
		}
	}
	return ""
}

func prefixQuote(quote bool, line string) string {
	if !quote {
		return line
	}
	return strings.TrimRight("> "+line, " ")
}

var (
	mdLinkTarget = regexp.MustCompile(`\]\(([^)\s]*)\)`)
	blankLines   = regexp.MustCompile(`\n{3,}`)
	toolFlagRow  = regexp.MustCompile(`<td colspan="2">(.*?)</td>`)
	toolDescRow  = regexp.MustCompile(`<td></td><td[^>]*>(.*?)</td>`)
	knownTag     = regexp.MustCompile(`(?i)</?(?:a|abbr|b|blockquote|br|button|caption|center|code|col|colgroup|dd|del|details|div|dl|dt|em|figcaption|figure|h[1-6]|hr|i|iframe|img|input|ins|kbd|label|li|nav|ol|p|path|pre|s|script|section|small|source|span|strong|style|sub|summary|sup|svg|table|tbody|td|tfoot|th|thead|tr|u|ul|video)(?:\s[^<>]*)?/?>`)
	codeSpan     = regexp.MustCompile("`[^`]*`")
	htmlBreak    = regexp.MustCompile(`(?i)<br\s*/?>`)
	htmlCode     = regexp.MustCompile(`(?i)</?code>`)
	htmlBold     = regexp.MustCompile(`(?i)</?(?:b|strong)>`)
	htmlPara     = regexp.MustCompile(`(?i)</?p>`)
)

// toolReferenceTable は、起動オプションの一覧の表の行を、起動オプションごとの見出しと説明にする。
func toolReferenceTable(body string) string {
	body = toolFlagRow.ReplaceAllStringFunc(body, func(m string) string {
		inner := toolFlagRow.FindStringSubmatch(m)[1]
		return "\n#### `" + strings.Join(strings.Fields(html.UnescapeString(htmlTag.ReplaceAllString(inner, " "))), " ") + "`\n"
	})
	return toolDescRow.ReplaceAllStringFunc(body, func(m string) string {
		inner := toolDescRow.FindStringSubmatch(m)[1]
		return "\n" + htmlPara.ReplaceAllString(inner, "\n") + "\n"
	})
}

// cleanHTML は、HTML のタグを Markdown にするか外す。<br> は改行、<code> は `、<b> と <strong> は ** にし、
// そのほかの HTML のタグ（knownTag）は外す。<pod-name> のような、HTML のタグでない山かっこは残す。文字の参照
// （&nbsp; など）は文字に戻す。
func cleanHTML(s string) string {
	if !strings.Contains(s, "<") && !strings.Contains(s, "&") {
		return s
	}
	s = htmlBreak.ReplaceAllString(s, "\n")
	s = htmlCode.ReplaceAllString(s, "`")
	s = htmlBold.ReplaceAllString(s, "**")
	s = knownTag.ReplaceAllString(s, "")
	return html.UnescapeString(s)
}

// outsideCodeSpans は、行の中のコード（`...`）の外にだけ f をかける。
func outsideCodeSpans(s string, f func(string) string) string {
	var b strings.Builder
	last := 0
	for _, loc := range codeSpan.FindAllStringIndex(s, -1) {
		b.WriteString(f(s[last:loc[0]]))
		b.WriteString(s[loc[0]:loc[1]])
		last = loc[1]
	}
	b.WriteString(f(s[last:]))
	return b.String()
}

func collapseBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			lines[i] = ""
		}
	}
	return blankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
}

// shortcodeTable は、ショートコードの名前から直し方を引く表。ない名前は、ゼロ値（直し方が空）になる。
func shortcodeTable(l domain.DocsLayout) map[string]domain.DocShortcode {
	out := make(map[string]domain.DocShortcode, len(l.Shortcodes))
	for _, sc := range l.Shortcodes {
		out[sc.Name] = sc
	}
	return out
}

// headingTable は、見出しの名前から見出しを引く表。
func headingTable(l domain.DocsLayout) map[string]string {
	out := make(map[string]string, len(l.Headings))
	for _, h := range l.Headings {
		out[h.Name] = h.Text
	}
	return out
}
