package docsite

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// このファイルは、Jekyll の書き方（domain.SyntaxJekyll）のページの本文を、Site.Markdown が読める Hugo のショートコードと Markdown に
// 直す（#913）。本文、見出し、コードの例、用語を直し、直せない書き方の所には、省いたことと元のページへのリンクを置く。

// jekyllIncludeDepth と jekyllIncludeTotal は、1ページで、ほかのファイルを中に入れる入れ子と回数の上限。自分を中に入れる
// ファイルで、終わらなくなるのを防ぐ。
const (
	jekyllIncludeDepth = 5
	jekyllIncludeTotal = 200
)

// jekyllSite は、ページを直すのに使う、docs の全体から作った表。
type jekyllSite struct {
	site Site
	// files は、ページと、ページに入れる文の、パスから中身へ。
	files map[string]string
	terms map[string]glossaryTerm
	// variables は、変数の名前（page.version など）から値へ。
	variables map[string]string
	// blobURL は、ファイルを開く URL の、パスの前まで。作れなければ空。
	blobURL string
}

func newJekyllSite(site Site, docs domain.Docs) jekyllSite {
	j := jekyllSite{site: site, files: map[string]string{}, terms: map[string]glossaryTerm{}, variables: map[string]string{}}
	for _, f := range slices.Concat(docs.Pages, docs.Partials) {
		text := strings.ReplaceAll(string(f.Content), "\r\n", "\n")
		if site.Layout.IsGlossary(f.Path) {
			id := strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
			j.terms[id] = glossaryTerm{path: f.Path, fields: parseGlossaryTerm(text)}
			continue
		}
		j.files[f.Path] = text
	}
	for _, v := range site.Layout.Variables {
		j.variables[v.Name] = strings.ReplaceAll(v.Value, domain.DocsVersionPlaceholder, site.Version.String())
	}
	if docs.RemoteURL != "" {
		j.blobURL = docs.RemoteURL + "/blob/" + docs.Commit + "/"
	}
	return j
}

// glossaryTerm は、用語の定義のファイル。
type glossaryTerm struct {
	path   string
	fields map[string]string
}

// parseGlossaryTerm は、用語の定義の YAML のうち、直下の「名前: 値」と、> か | のうしろに字下げして書いた文を読む。
func parseGlossaryTerm(text string) map[string]string {
	out := map[string]string{}
	block := ""
	for line := range strings.SplitSeq(text, "\n") {
		if line == "" || line[0] == ' ' {
			if block != "" {
				out[block] += strings.TrimSpace(line) + "\n"
			}
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if value = strings.TrimSpace(value); !ok {
			block = ""
		} else if strings.HasPrefix(value, ">") || strings.HasPrefix(value, "|") {
			block = key
		} else {
			block, out[key] = "", unquote(value)
		}
	}
	return out
}

// pageBody は、ページ f の本文を直す。
func (j jekyllSite) pageBody(f domain.DocFile) string {
	front, body, _ := cutFrontMatter(j.files[f.Path])
	vars := maps.Clone(j.variables)
	for line := range strings.SplitSeq(front, "\n") {
		if key, value, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, " ") {
			vars["page."+key] = cmp.Or(vars["page."+key], unquote(strings.TrimSpace(value)))
		}
	}
	p := jekyllPage{jekyllSite: j, path: f.Path, vars: vars, tabs: tabLabels(body)}
	p.expand(newJekyllText(f.Path, j.files[f.Path]))
	return j.site.kramdown(joinJekyll(p.out))
}

// jekyllText は、直す文と、その場所。
type jekyllText struct {
	path, text string
	// lines は、text の行ごとの、ファイルの中の行の番号。
	lines []int
}

// newJekyllText は、ファイル path の中身 content から、front matter を除いた文を作る。コードブロックは ``` の形にそろえる
// （fenceIndentedCode）。
func newJekyllText(path, content string) jekyllText {
	_, body, _ := cutFrontMatter(content)
	first := strings.Count(content[:len(content)-len(body)], "\n") + 1
	text, lines := fenceIndentedCode(body)
	for i := range lines {
		lines[i] += first
	}
	return jekyllText{path: path, text: text, lines: lines}
}

// jekyllPiece は、直した文の1つの部分。
type jekyllPiece struct {
	text string
	// omitted は、省いた所を表すタグ。空でなければ、text は省いた所の、書いてあるままの文字。
	omitted string
	// link は、省いた所を開く URL。作れなければ空。
	link string
}

// jekyllPage は、直している途中の1ページ。
type jekyllPage struct {
	jekyllSite
	path string
	// vars は、変数の名前から値へ。assign で増える。
	vars map[string]string
	// tabs は、タブの中身を入れた capture の名前から、タブの名前へ。
	tabs map[string]string
	out  []jekyllPiece
	// includes は、いま中に入れているファイルの入れ子の数。total は、これまでに中に入れた回数。
	includes, total int
}

func (p *jekyllPage) emit(s string) { p.out = append(p.out, jekyllPiece{text: s}) }

// omit は、tokens（1つのタグか、始まりのタグから終わりのタグまで）を省いたことを残す。
func (p *jekyllPage) omit(src jekyllText, tokens ...liquidToken) {
	first, last := tokens[0], tokens[len(tokens)-1]
	link := ""
	if p.blobURL != "" {
		link = fmt.Sprintf("%s%s?plain=1#L%d", p.blobURL, src.path, src.lines[strings.Count(src.text[:first.start], "\n")])
	}
	p.out = append(p.out, jekyllPiece{text: src.text[first.start:last.end], omitted: first.raw, link: link})
}

// expand は、src を直して p.out に足す。
func (p *jekyllPage) expand(src jekyllText) { p.expandTokens(src, scanLiquid(src.text)) }

// include は、ページの中に入れるファイルの文 src を直して p.out に足す。上限を超えたら、何もせずに false を返す。
func (p *jekyllPage) include(src jekyllText) bool {
	if p.includes >= jekyllIncludeDepth || p.total >= jekyllIncludeTotal {
		return false
	}
	p.total++
	p.includes++
	p.expand(src)
	p.includes--
	return true
}

func (p *jekyllPage) expandTokens(src jekyllText, tokens []liquidToken) {
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		switch {
		case t.kind == liquidText:
			p.emit(t.raw)
		case t.kind == liquidOutput:
			// 値の分からない式は、Go のテンプレートなどをそのまま書いたものなので、書いてあるまま残す。
			if v, ok := p.value(t.args); ok {
				p.emit(v)
			} else {
				p.emit(t.raw)
			}
		case t.name == "capture":
			p.emit(p.captureHeading(t.args))
		case t.name == "endcapture":
			p.emit("\n")
		case t.name == "assign":
			if !p.assign(t.args) {
				p.omit(src, t)
			}
		case t.name == "if" && matchLiquidEnd(tokens, i) > 0:
			end := matchLiquidEnd(tokens, i)
			if body, ok := p.choose(splitLiquidIf(tokens[i : end+1])); ok {
				p.expandTokens(src, body)
			} else {
				p.omit(src, tokens[i:end+1]...)
			}
			i = end
		default:
			if p.tag(t) {
				continue
			}
			if end := matchLiquidEnd(tokens, i); end > 0 {
				p.omit(src, tokens[i:end+1]...)
				i = end
			} else {
				p.omit(src, t)
			}
		}
	}
}

// captureHeading は、capture の始まりに出す見出しを返す。capture の中身は、サイトでは骨組みのファイル（templates/task.md
// など）が並べるが、ページに書いてある順のまま出す。
func (p *jekyllPage) captureHeading(name string) string {
	if text := p.site.headings[name]; text != "" {
		return "\n## " + text + "\n\n"
	}
	if label := p.tabs[name]; label != "" {
		return "\n**" + label + "**\n\n"
	}
	return ""
}

// assign は、「名前 = 値」を覚える。タブの組み立て（tabLabels で読む）は覚えることがない。値が文字列でなければ false を返す。
func (p *jekyllPage) assign(args string) bool {
	name, value, _ := strings.Cut(args, "=")
	name = strings.TrimSpace(name)
	if v, ok := liquidString(strings.TrimSpace(value)); ok {
		p.vars[name] = v
		return true
	}
	return tabAssign.MatchString(name)
}

// value は、式の値を返す。文字列と、値の分かる変数だけを読む。
func (p *jekyllPage) value(expr string) (string, bool) {
	if s, ok := liquidString(expr); ok {
		return s, true
	}
	v, ok := p.vars[expr]
	return v, ok
}

// choose は、arms のうち、条件の合う最初の枝の中身を返す。合う枝がなければ空を返す。それまでに読めない条件があれば false を返す。
func (p *jekyllPage) choose(arms []liquidArm) ([]liquidToken, bool) {
	for _, arm := range arms {
		if arm.isElse {
			return arm.body, true
		}
		matched, ok := p.condition(arm.condition)
		if !ok {
			return nil, false
		}
		if matched {
			return arm.body, true
		}
	}
	return nil, true
}

var (
	liquidCondition = regexp.MustCompile(`^("[^"]*"|'[^']*'|page\.[\w-]+)(?:\s*==\s*("[^"]*"|'[^']*'|page\.[\w-]+))?$`)
	tabAssign       = regexp.MustCompile(`^tab_(?:names|contents|set_name)$`)
	tabNames        = regexp.MustCompile(`\{%\s*assign\s+tab_names\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	tabContents     = regexp.MustCompile(`\{%\s*assign\s+tab_contents\s*=([^%]*)%\}`)
	tabPush         = regexp.MustCompile(`push:\s*([\w-]+)`)
)

// condition は、条件「値」か「値 == 値」を調べる。ページにない page. の変数は空とみなす。ほかの形なら ok が false になる。
func (p *jekyllPage) condition(expr string) (result, ok bool) {
	m := liquidCondition.FindStringSubmatch(expr)
	if m == nil {
		return false, false
	}
	left, _ := p.value(m[1])
	if m[2] == "" {
		return left != "", true
	}
	right, _ := p.value(m[2])
	return left == right, true
}

// tabLabels は、ページのタブの組み立て（tab_names と tab_contents の assign の組）から、中身を入れた capture の名前とタブの
// 名前の対応を読む。
func tabLabels(body string) map[string]string {
	out := map[string]string{}
	contents := tabContents.FindAllStringSubmatch(body, -1)
	for i, m := range tabNames.FindAllStringSubmatch(body, -1) {
		if i >= len(contents) {
			break
		}
		names := strings.Split(m[1]+m[2], ",")
		for k, push := range tabPush.FindAllStringSubmatch(contents[i][1], -1) {
			if k < len(names) {
				out[push[1]] = strings.TrimSpace(names[k])
			}
		}
	}
	return out
}

// tag は、domain.DocsLayout.Shortcodes に直し方のあるタグを直す。include は、入れるファイルの名前で直し方を引く。直せなければ
// false を返す。
func (p *jekyllPage) tag(t liquidToken) bool {
	name, args := t.name, liquidArgs(t.args)
	file := ""
	if name == "include" || name == "include_relative" {
		file, _, _ = strings.Cut(t.args, " ")
	}
	if name == "include" {
		name = file
	}
	switch p.site.shortcodes[name].Render {
	case domain.RenderNone:
		return true
	case domain.RenderPartial:
		dir := p.site.Layout.IncludesDir
		if t.name == "include_relative" {
			dir = path.Dir(p.path)
		}
		return p.partial(path.Join(dir, file))
	case domain.RenderGlossary:
		text := cmp.Or(args["text"], p.terms[args["term_id"]].fields["name"], args["term_id"])
		if text == "" {
			return false
		}
		p.emit(text)
		return true
	case domain.RenderGlossaryDefinition:
		return p.definition(args)
	case domain.RenderCodeSample:
		// 例のファイルの名前は、ページのディレクトリからの相対パス。ExamplesDir からのパスに直す。
		rel, ok := strings.CutPrefix(path.Join(path.Dir(p.path), args["file"]), p.site.Layout.ExamplesDir+"/")
		if _, found := p.site.examples[rel]; !ok || !found {
			return false
		}
		args = map[string]string{"file": rel, "language": args["language"]}
	case domain.RenderFeatureState:
		args = map[string]string{"for_k8s_version": cmp.Or(p.vars["for_k8s_version"], "v"+p.site.Version.String())}
	default:
		// 直し方のないタグと、タグでは使えない直し方（注意書きのクラスの RenderCallout）。
		return false
	}
	p.emit(hugoShortcode(name, args))
	return true
}

// hugoShortcode は、Hugo のショートコードのタグを作る。
func hugoShortcode(name string, args map[string]string) string {
	var b strings.Builder
	b.WriteString("{{< " + name)
	for _, k := range slices.Sorted(maps.Keys(args)) {
		if args[k] != "" {
			b.WriteString(" " + k + `="` + args[k] + `"`)
		}
	}
	b.WriteString(" >}}")
	return b.String()
}

// partial は、ファイル file の文を中に入れる。ファイルがなければ false を返す。
func (p *jekyllPage) partial(file string) bool {
	text, ok := p.files[file]
	return ok && p.include(newJekyllText(file, text))
}

// definition は、用語の説明の文を中に入れる。用語がなければ false を返す。length が short か long なら、その長さの説明だけにする。
func (p *jekyllPage) definition(args map[string]string) bool {
	term := p.terms[args["term_id"]]
	length := cmp.Or(args["length"], "short")
	var texts []string
	for _, l := range []string{"short", "long"} {
		if text := strings.TrimSpace(term.fields[l+"-description"]); text != "" && (length == l || length == "all") {
			texts = append(texts, text)
		}
	}
	if len(texts) == 0 {
		return false
	}
	text := strings.Join(texts, "\n\n")
	if prepend := strings.TrimSpace(args["prepend"]); prepend != "" {
		first, size := utf8.DecodeRuneInString(text)
		text = prepend + " " + string(unicode.ToLower(first)) + text[size:]
	}
	// 説明の文の行は、ファイルの行と合わないので、どの行もファイルの始まりを指す。
	return p.include(jekyllText{path: term.path, text: text, lines: slices.Repeat([]int{1}, strings.Count(text, "\n")+1)})
}

// joinJekyll は、直した部分をつなぐ。続けて省いた所は1つにまとめる。コードブロックの中では、省かずに書いてあるまま残す。
func joinJekyll(pieces []jekyllPiece) string {
	var out strings.Builder
	fence := fenceTracker{}
	write := func(s string) { out.WriteString(s); fence.add(s) }
	for i := 0; i < len(pieces); i++ {
		p := pieces[i]
		if p.omitted == "" || fence.open() {
			write(p.text)
			continue
		}
		tags, blank := []string{omittedTag(p.omitted)}, ""
		for ; i+1 < len(pieces); i++ {
			next := pieces[i+1]
			if next.omitted != "" {
				tags, blank = append(tags, omittedTag(next.omitted)), ""
			} else if strings.TrimSpace(next.text) == "" {
				blank += next.text
			} else {
				break
			}
		}
		write("\n\n" + omittedMark + strings.Join(tags, "、") + " は、このツールでは表示できない書き方なので、省きました。" + omittedLink(p.link) + "\n\n" + blank)
	}
	return out.String()
}

// omittedMark は、省いた所の表示の頭。検索の結果に出す文章では、この行を外す（docPlainText）。
const omittedMark = "> **省いた所:** "

// omittedTagLength は、省いた所に出すタグの長さの上限（文字の数）。
const omittedTagLength = 80

func omittedTag(raw string) string {
	return "`" + truncateRunes(strings.ReplaceAll(strings.Join(strings.Fields(raw), " "), "`", "'"), 0, omittedTagLength) + "`"
}

func omittedLink(link string) string {
	if link == "" {
		return ""
	}
	return "[元のページ](" + link + ")で読めます。"
}

// fenceTracker は、足していった文の終わりが、コードブロック（``` か ~~~）の中かを調べる。
type fenceTracker struct {
	mark, line string
}

func (f *fenceTracker) add(s string) {
	lines := strings.Split(f.line+s, "\n")
	f.line = lines[len(lines)-1]
	for _, l := range lines[:len(lines)-1] {
		f.mark = nextFence(f.mark, l)
	}
}

func (f *fenceTracker) open() bool { return nextFence(f.mark, f.line) != "" }

// nextFence は、囲みの記号が mark（コードブロックの外なら空）のときに line を読んだあとの、囲みの記号を返す。
func nextFence(mark, line string) string {
	if mark == "" {
		return fenceOf(line)
	}
	if strings.HasPrefix(strings.TrimSpace(line), mark) {
		return ""
	}
	return mark
}

var (
	// inlineFence は、1行の中で閉じている ```...```。コードブロックでなく、文の中のコードを表す。
	inlineFence = regexp.MustCompile("```([^`]+)```")
	listMarker  = regexp.MustCompile(`^( *)(?:[*+-]|\d+\.)( +)\S`)
	htmlLine    = regexp.MustCompile(`^\s*</?[A-Za-z!]`)
)

// codeIndent は、字下げでコードを表すときの、まわりの文からの字下げの幅。
const codeIndent = 4

// fenceIndentedCode は、字下げで表したコードブロック（空行のあとの、まわりの文より codeIndent 以上字下げした行）を ``` で囲んだ
// 形に直し、1行の中で閉じている ``` を ` に直す。画面とほかの直し方は、``` の形のコードブロックだけを読む。返す lines は、
// 直した文の行ごとの、元の行の番号（0 から）。
func fenceIndentedCode(text string) (fenced string, lines []int) {
	in := strings.Split(text, "\n")
	var out []string
	add := func(line string, from int) { out, lines = append(out, line), append(lines, from) }
	mark, blank := "", true
	// items は、いまの行を含むリストの項目の、文の始まる字下げの幅。外側から順に並べる。
	var items []int
	for i := 0; i < len(in); i++ {
		line := in[i]
		if mark == "" {
			line = inlineFence.ReplaceAllString(line, "`$1`")
		}
		inCode := mark != ""
		mark = nextFence(mark, line)
		if inCode || mark != "" || strings.TrimSpace(line) == "" {
			add(line, i)
			blank = !inCode && mark == "" && strings.TrimSpace(line) == ""
			continue
		}
		indent := indentWidth(line)
		item := listMarker.FindStringSubmatchIndex(line)
		if blank || item != nil {
			for len(items) > 0 && indent < items[len(items)-1] {
				items = items[:len(items)-1]
			}
		}
		base := 0
		if len(items) > 0 {
			base = items[len(items)-1]
		}
		// 深く字下げしたリストの項目は、入れ子のリストにする。
		nested := item != nil && len(items) > 0
		if blank && indent >= base+codeIndent && !nested && !htmlLine.MatchString(line) {
			end := indentedCodeEnd(in, i, base+codeIndent)
			fence := strings.Repeat(" ", base) + "```"
			if slices.ContainsFunc(in[i:end], func(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), "```") }) {
				fence = strings.Repeat(" ", base) + "~~~"
			}
			add(fence, i)
			for k := i; k < end; k++ {
				add(dropIndent(in[k], codeIndent), k)
			}
			add(fence, end-1)
			i, blank = end-1, false
			continue
		}
		if item != nil {
			items = append(items, item[5])
		}
		add(line, i)
		blank = false
	}
	return strings.Join(out, "\n"), lines
}

// indentedCodeEnd は、lines[from] から始まる、width 以上字下げしたコードの、終わりの次の行の番号を返す。間の空行は含める。
func indentedCodeEnd(lines []string, from, width int) int {
	end := from + 1
	for i := from; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if indentWidth(lines[i]) < width {
			break
		}
		end = i + 1
	}
	return end
}

// indentWidth は、line の字下げの幅を返す。タブは、次の codeIndent の倍数まで進める。
func indentWidth(line string) int {
	width := 0
	for _, r := range line {
		switch r {
		case ' ':
			width++
		case '\t':
			width += codeIndent - width%codeIndent
		default:
			return width
		}
	}
	return width
}

// dropIndent は、line の字下げを width だけ減らす。
func dropIndent(line string, width int) string {
	rest := strings.TrimLeft(line, " \t")
	return strings.Repeat(" ", max(0, indentWidth(line)-width)) + rest
}

var (
	kramdownAttribute = regexp.MustCompile(`\{:[:/]?[^{}]*\}`)
	kramdownLine      = regexp.MustCompile(`^\s*\{:([^{}]*)\}\s*$`)
	kramdownClass     = regexp.MustCompile(`\.([\w-]+)`)
	kramdownTOC       = regexp.MustCompile(`(?m)^[ \t]*[*-][ \t]+TOC[ \t]*\n[ \t]*\{:\s*toc\s*\}[ \t]*$`)
)

// kramdown は、kramdown の属性（{: ...}）を直す。注意書きのクラス（RenderCallout）は、前の段落を引用にする。目次（{:toc}）は
// 見出しから作るもので、リンクの開き方や大きさなどの見た目の属性は本文を持たないので、どちらも外す。
func (s Site) kramdown(text string) string {
	var out []string
	fence, afterCode := "", false
	for line := range strings.SplitSeq(kramdownTOC.ReplaceAllString(text, ""), "\n") {
		inCode := fence != ""
		fence = nextFence(fence, line)
		if inCode || fence != "" {
			out, afterCode = append(out, line), true
			continue
		}
		m := kramdownLine.FindStringSubmatch(line)
		if m != nil && afterCode {
			// コードブロックに付けた属性。引用にするとコードブロックの囲みが分かれるので、コードのまま出す。
			continue
		}
		afterCode = false
		if m == nil {
			out = append(out, outsideCodeSpans(line, func(s string) string { return kramdownAttribute.ReplaceAllString(s, "") }))
			continue
		}
		for _, class := range kramdownClass.FindAllStringSubmatch(m[1], -1) {
			if def := s.shortcodes[class[1]]; def.Render == domain.RenderCallout {
				out = quoteLastParagraph(out, def.Label)
			}
		}
	}
	return strings.Join(out, "\n")
}

// quoteLastParagraph は、lines の終わりの段落（空行、コードブロック、リストの項目の始まりまでの行）を引用にした、新しい並びを返す。
// リストの項目の段落なら、項目の中の引用にする。段落の頭に label がなければ付ける。段落の中の <br> は、あとで改行になって引用の
// 外に出ないよう、先に行に分ける。
func quoteLastParagraph(lines []string, label string) []string {
	first := len(lines)
	for first > 0 && strings.TrimSpace(lines[first-1]) != "" && fenceOf(lines[first-1]) == "" {
		first--
		if listMarker.MatchString(lines[first]) {
			break
		}
	}
	out := slices.Clone(lines[:first])
	if first == len(lines) {
		return out
	}
	width := indentWidth(lines[first])
	if m := listMarker.FindStringSubmatchIndex(lines[first]); m != nil {
		width = m[5]
	}
	// prefix は、行の > の前に置く字下げかリストの記号。
	prefix := lines[first][:min(width, len(lines[first]))]
	for i, line := range lines[first:] {
		text := strings.TrimSpace(line)
		if i == 0 {
			text = strings.TrimSpace(line[len(prefix):])
			if !strings.HasPrefix(strings.ToLower(strings.TrimLeft(text, "*_")), strings.ToLower(label)) {
				text = "**" + label + ":** " + text
			}
		}
		for part := range strings.SplitSeq(htmlBreak.ReplaceAllString(text, "\n"), "\n") {
			out = append(out, prefix+strings.TrimRight("> "+strings.TrimSpace(part), " "))
			prefix = strings.Repeat(" ", width)
		}
	}
	return out
}
