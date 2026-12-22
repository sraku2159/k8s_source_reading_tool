package domain

import (
	"cmp"
	"fmt"
	"html"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// 説明パネルの「使い方」のタブで、docs のページの本文を読めるようにする（#773）。Hugo のショートコードと HTML を、
// 画面が描ける Markdown の一部（見出し、文、リスト、コード、引用、表、リンク、強調）に直す。

// DocLinkScheme は、DocMarkdown が docs の中のページへのリンクに付ける URL のスキーム。docs:<ページのパス>#<見出し>
// の形で、画面はこのリンクをパネルの中で開く。
const DocLinkScheme = "docs:"

// DocsSiteURL は、docs の中にないページへのリンクに付ける、公式のサイトの URL。
const DocsSiteURL = "https://kubernetes.io"

// DocSite は、DocMarkdown がページを直すのに使う、同じバージョンの docs の全体。
type DocSite struct {
	Version KubeVersion
	// pages は、サイトの URL のパス（/docs/concepts/workloads/pods/）からページのパスへ。
	pages map[string]string
	// examples は、例のファイルの DocsExamplesDir からのパスから中身へ。
	examples map[string]string
	// shortcodes と headings は、DocsFormat の名前から引く表。
	shortcodes map[string]DocShortcode
	headings   map[string]string
}

// NewDocSite は、docs の全体と読み方 format から DocSite を作る。format は Validate を通っている前提。
func NewDocSite(docs Docs, format DocsFormat) DocSite {
	s := DocSite{
		Version: docs.Version, pages: map[string]string{}, examples: map[string]string{},
		shortcodes: format.shortcodeTable(), headings: format.headingTable(),
	}
	for _, f := range docs.Pages {
		s.pages[docURLPath(f.Path)] = f.Path
	}
	for _, f := range docs.Examples {
		s.examples[strings.TrimPrefix(f.Path, DocsExamplesDir+"/")] = string(f.Content)
	}
	return s
}

// docURLPath は、ページのパスをサイトの URL のパスにする（content/en/docs/a/b.md → /docs/a/b/、
// content/en/docs/a/_index.md → /docs/a/）。
func docURLPath(p string) string {
	p = strings.TrimSuffix(strings.TrimPrefix(p, "content/en"), ".md")
	p = strings.TrimSuffix(p, "_index")
	return strings.ToLower(strings.TrimSuffix(p, "/") + "/")
}

// resolveLink は、ページ from の中のリンク先 target を、docs の中のページなら DocLinkScheme の形に、サイトの
// ほかの場所なら DocsSiteURL の URL に、そのほか（外のサイト、メールなど）はそのままにして返す。
func (s DocSite) resolveLink(from, target string) string {
	target = strings.TrimSpace(target)
	if target == "" || strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, DocLinkScheme) {
		return target
	}
	ref, fragment, _ := strings.Cut(target, "#")
	if ref == "" {
		return DocLinkScheme + from + "#" + fragment
	}
	if !strings.HasPrefix(ref, "/") {
		if strings.HasPrefix(ref, "docs/") {
			ref = "/" + ref
		} else {
			ref = path.Join(docURLPath(from), ref)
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
		return DocLinkScheme + p + suffix
	}
	return DocsSiteURL + key + suffix
}

// DocMarkdown は、ページ p の本文を、画面が描ける Markdown に直す。
//   - HTML のコメントを外す。
//   - ショートコードを、DocsFormat.Shortcodes で名前ごとに選んだ直し方（DocRender）で直す。そこにないものは外す。
//   - リンク先を、docs の中のページなら DocLinkScheme の形に、サイトのほかの場所なら DocsSiteURL の URL にする。
//   - 起動オプションの一覧（content_type: tool-reference）の HTML の表を、起動オプションごとの見出しと説明にする。
//     そのほかの HTML のタグは外す。
//
// コードブロックの中は、バージョンの文字（RenderVersionSkew と RenderSiteParam）のほかは変えない。
func (s DocSite) DocMarkdown(p DocPage) string {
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
				out = append(out, prefixQuote(quote, fence))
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
		converted := s.convertLine(p, line, &quote, &fence)
		out = append(out, converted...)
	}
	return strings.TrimSpace(collapseBlankLines(strings.Join(out, "\n"))) + "\n"
}

// convertLine は、コードブロックの外の1行を直す。引用とコードブロックの始まりと終わりを quote と fence に返す。
func (s DocSite) convertLine(p DocPage, line string, quote *bool, fence *string) []string {
	wasQuote := *quote
	text := shortcode.ReplaceAllStringFunc(line, func(tag string) string {
		sc := parseShortcode(tag)
		def := s.shortcodes[sc.name]
		switch def.Render {
		case RenderCallout:
			*quote = !sc.closing
			if sc.closing {
				return ""
			}
			return "**" + def.Label + ":** "
		case RenderCodeBlock:
			if !sc.closing {
				*fence = "```"
				return "\n```" + cmp.Or(firstOf(sc.positional), sc.args["lang"], def.Language)
			}
			return ""
		case RenderCodeSample:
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
func (s DocSite) versionShortcodes(line string) string {
	return shortcode.ReplaceAllStringFunc(line, func(tag string) string {
		sc := parseShortcode(tag)
		switch s.shortcodes[sc.name].Render {
		case RenderVersionSkew, RenderSiteParam:
			return s.inlineShortcode(DocPage{}, sc)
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
func (s DocSite) inlineShortcode(p DocPage, sc shortcodeTag) string {
	if sc.closing {
		return ""
	}
	switch s.shortcodes[sc.name].Render {
	case RenderGlossary:
		return sc.glossaryText()
	case RenderHeading:
		return s.headings[firstOf(sc.positional)]
	case RenderLink:
		return s.resolveLink(p.Path, firstOf(sc.positional))
	case RenderFeatureState:
		state := cmp.Or(sc.args["state"], "")
		if v := sc.args["for_k8s_version"]; v != "" {
			return fmt.Sprintf("*FEATURE STATE: `Kubernetes %s [%s]`*", v, state)
		}
		if g := sc.args["feature_gate_name"]; g != "" {
			return fmt.Sprintf("*FEATURE STATE: `%s`*", g)
		}
		return ""
	case RenderVersionSkew:
		return s.skew(sc.positional)
	case RenderSiteParam:
		if firstOf(sc.positional) == "version" {
			return "v" + s.Version.String()
		}
		return ""
	case RenderTab:
		if name := sc.args["name"]; name != "" {
			return "\n**" + name + "**\n"
		}
		return ""
	case RenderFigure:
		if c := cmp.Or(sc.args["caption"], sc.args["alt"], sc.args["title"]); c != "" {
			return "*(Figure: " + c + ")*"
		}
		return ""
	case RenderAPILink:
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
func (s DocSite) skew(args []string) string {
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
func (s DocSite) codeSample(sc shortcodeTag) string {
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
func (s DocSite) closesCodeBlock(line string) bool {
	for _, tag := range shortcode.FindAllString(line, -1) {
		if sc := parseShortcode(tag); sc.closing && s.shortcodes[sc.name].Render == RenderCodeBlock {
			return true
		}
	}
	return false
}

// fenceOf は、line がコードブロックの始まり（``` か ~~~）なら、その囲みの記号を返す。
func fenceOf(line string) string {
	t := strings.TrimSpace(line)
	for _, f := range []string{"```", "~~~"} {
		if strings.HasPrefix(t, f) {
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
