package docsite_test

import (
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/docsite"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// jekyllLayout は、組み込みとは違う名前の、Jekyll の読み方。名前がコードに残っていれば、この読み方のテストが落ちる。
func jekyllLayout() domain.DocsLayout {
	return domain.DocsLayout{
		Syntax: domain.SyntaxJekyll, PagesDir: "pages", ExamplesDir: "pages", ExampleFiles: []string{"*.yaml"},
		IncludesDir: "parts", GlossaryDir: "terms",
		Shortcodes: []domain.DocShortcode{
			{Name: "tip", Render: domain.RenderCallout, Label: "Tip"},
			{Name: "term", Render: domain.RenderGlossary},
			{Name: "meaning", Render: domain.RenderGlossaryDefinition},
			{Name: "sample.html", Render: domain.RenderCodeSample},
			{Name: "stage-beta.md", Render: domain.RenderFeatureState, Label: "beta"},
			{Name: "include_relative", Render: domain.RenderPartial},
			{Name: "needs.md", Render: domain.RenderPartial},
			{Name: "loop.md", Render: domain.RenderPartial},
			{Name: "missing.md", Render: domain.RenderPartial},
			{Name: "frame/task.md", Render: domain.RenderNone},
			{Name: "tabs.md", Render: domain.RenderNone},
		},
		Headings:  []domain.DocHeading{{Name: "before", Text: "Before you start"}},
		Variables: []domain.DocVariable{{Name: "page.version", Value: "v{version}"}},
	}
}

// omitted は、省いた所の表示。path は元のページ、line はその行。
func omitted(tags, path, line string) string {
	return "> **省いた所:** " + tags + " は、このツールでは表示できない書き方なので、省きました。[元のページ](https://example.com/docs/blob/c0/" +
		path + "?plain=1#L" + line + ")で読めます。"
}

func TestMarkdownOfJekyll(t *testing.T) {
	const front = "---\ntitle: A\nmin-version: v1.9\n---\n"
	for _, tc := range []struct{ name, body, want string }{
		{"captures", "{% capture intro %}\nHello.\n{% endcapture %}\n\n{% capture before %}\nRead.\n{% endcapture %}\n\n{% include frame/task.md %}\n",
			"Hello.\n\n## Before you start\n\nRead.\n"},
		{"variables", "In {{page.version}} and {{ page.min-version }}, run `{{.status.podIP}}`.\n\n```\n{{page.version}} {{range .items}}\n```\n",
			"In v1.9 and v1.9, run `{{.status.podIP}}`.\n\n```\nv1.9 {{range .items}}\n```\n"},
		{"raw, comment and string", "{% comment %}note{% endcomment %}a{% raw %} {% if x %}{{ y }} {% endraw %}{{ \"{% include x \" }}%}\n", "a {% if x %}{{ y }} {% include x %}\n"},
		{"example next to the page", "{% include sample.html language=\"yaml\" file=\"pod.yaml\" ghlink=\"/pages/a/pod.yaml\" %}\n", "`a/pod.yaml`\n\n```yaml\nkind: Pod\n```\n"},
		{"missing example", "{% include sample.html file=\"none.yaml\" %}\n", omitted("`{% include sample.html file=\"none.yaml\" %}`", "pages/a/a.md", "5") + "\n"},
		{"glossary", "A {% term text=\"Pods\" term_id=\"pod\" %} and a {% term term_id=\"pod\" %}.\n\n{% meaning term_id=\"pod\" length=\"all\" prepend=\"A Pod is\" %}\n",
			"A Pods and a Pod.\n\nA Pod is the smallest\nobject of Node.\n\nIt runs containers.\n"},
		{"feature state", "{% assign for_k8s_version=\"v1.7\" %}{% include stage-beta.md %}\n", "*FEATURE STATE: `Kubernetes v1.7 [beta]`*\n"},
		{"partial with a condition", "{% include needs.md %}\n", "You need a cluster.\n\nYour server must be v1.9.\n"},
		{"relative partial", "{% include_relative part.md %}\n", "Generated.\n"},
		{"partial of itself", "{% include loop.md %}\n",
			"in in in in in \n\n" + omitted("`{% include loop.md %}`", "parts/loop.md", "1") + "\n"},
		{"tabs", "{% capture mac %}\nbrew\n{% endcapture %}\n{% capture win %}\nchoco\n{% endcapture %}\n" +
			"{% assign tab_names = \"macOS,Windows\" | split: ',' | compact %}\n{% assign tab_contents = site.emptyArray | push: mac | push: win %}\n{% include tabs.md %}\nAfter.\n",
			"**macOS**\n\nbrew\n\n**Windows**\n\nchoco\n\nAfter.\n"},
		{"omitted ones are merged", "One.\n\n{% assign x = site.data.x | sort %}\n{% for t in x %}\n- {{ t.id }}{% for u in t %}{% endfor %}\n{% endfor %}\nTwo.\n\n{% include missing.md %}\n",
			"One.\n\n" + omitted("`{% assign x = site.data.x | sort %}`、`{% for t in x %}`", "pages/a/a.md", "7") + "\n\nTwo.\n\n" +
				omitted("`{% include missing.md %}`", "pages/a/a.md", "13") + "\n"},
		{"unknown condition", "{% if site.x %}a{% else %}b{% endif %}\n", omitted("`{% if site.x %}`", "pages/a/a.md", "5") + "\n"},
		{"unknown tags in a code block stay", "```\n{% for p in params %}\n{{ p }}\n{% endfor %}\n```\n", "```\n{% for p in params %}\n{{ p }}\n{% endfor %}\n```\n"},
		{"attributes", "* TOC\n{:toc}\n\nRead this\ntwice.\n{: .tip}\n\n  **Tip:** Once.\n  {: .tip}\n\n[Go](https://go.dev/){:target=\"_blank\"} `{: .x}`\n",
			"> **Tip:** Read this\n> twice.\n\n  > **Tip:** Once.\n\n[Go](https://go.dev/) `{: .x}`\n"},
		{"code closed in the line", "```kubectl get``` lists.\n\nAfter {{page.version}}.\n", "`kubectl get` lists.\n\nAfter v1.9.\n"},
		{"code closed after text", "Run ```gem install``` now.\n", "Run `gem install` now.\n"},
		{"indented code", "Run:\n\n    $ a {{page.version}}\n\n      b\n    {: .tip}\n\nThen:\n\n1. Do.\n\n    More.\n    {: .tip}\n\n       $ c\n\n2. Next.\n\n        - x\n",
			"Run:\n\n```\n$ a v1.9\n\n  b\n{: .tip}\n```\n\nThen:\n\n1. Do.\n\n    > **Tip:** More.\n\n   ```\n   $ c\n   ```\n\n2. Next.\n\n        - x\n"},
		{"indented code with a fence in it", "A:\n\n\t```yaml\n\ta: b\n\t```\n", "A:\n\n\t```yaml\n\ta: b\n\t```\n"},
		{"unknown tags in indented code stay", "A:\n\n    {% x %}\n\n{% y %}\n", "A:\n\n```\n{% x %}\n```\n\n" + omitted("`{% y %}`", "pages/a/a.md", "9") + "\n"},
		{"callout with breaks", "- **Tip:** One. <br/> ```two```<br>Three.\n  {: .tip}\n\nAfter.\n", "- > **Tip:** One.\n  > `two`\n  > Three.\n\nAfter.\n"},
		{"callout of the last item", "1. One.\n1. Two\nlines.\n{: .tip}\n", "1. One.\n1. > **Tip:** Two\n   > lines.\n"},
		{"attribute of a code block", "```\na\n\nb\n```\n{: .tip}\n\nAfter.\n", "```\na\n\nb\n```\n\nAfter.\n"},
		{"raw with a brace", "{% raw %}{%}{% endraw %}.\n", "{%}.\n"},
		{"comment without an end", "One.\n\n{% comment %}\n\nTwo.\n", "One.\n\n" + omitted("`{% comment %}`", "pages/a/a.md", "7") + "\n\nTwo.\n"},
		{"class name as a tag", "{% tip %}\n\nTwo.\n", omitted("`{% tip %}`", "pages/a/a.md", "5") + "\n\nTwo.\n"},
		{"links", "[b](/docs/b/) [part](../part/) [other](/images/x)\n", "[b](docs:pages/b/index.md) [part](docs:pages/a/part.md) [other](https://kubernetes.io/images/x/)\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			site := docsite.New(domain.Docs{
				Version: domain.KubeVersion{Major: 1, Minor: 9}, Commit: "c0", RemoteURL: "https://example.com/docs",
				Pages: []domain.DocFile{
					{Path: "pages/a/a.md", Content: []byte(front + tc.body)},
					{Path: "pages/a/part.md", Content: []byte("Generated.\n")},
					{Path: "pages/b/index.md"},
				},
				Examples: []domain.DocFile{{Path: "pages/a/pod.yaml", Content: []byte("kind: Pod\n")}},
				Partials: []domain.DocFile{
					{Path: "parts/loop.md", Content: []byte("in {% include loop.md %}")},
					{Path: "parts/needs.md", Content: []byte("You need a cluster.\n\n{% if page.min-version == page.version %}\nYour server must be {{page.min-version}}.\n" +
						"{% elsif page.min-version %}\nYour server must be {{page.min-version}} or later.\n{% else %}\nAny.\n{% endif %}\n")},
					{Path: "terms/pod.yaml", Content: []byte("id: pod\nname: Pod\ntags:\n- core\nshort-description: >\n  The smallest\n  object of {% term text=\"Node\" term_id=\"node\" %}.\nlong-description: |\n  It runs containers.\n")},
				},
			}, domain.DocsFormat{Layouts: []domain.DocsLayout{jekyllLayout()}})
			if got := site.Markdown(site.Pages[0]); got != tc.want {
				t.Errorf("Markdown =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// リポジトリの URL がなければ、リンクを付けずに、省いたことだけを出す。
func TestMarkdownOfJekyllWithoutURL(t *testing.T) {
	site := docsite.New(domain.Docs{Pages: []domain.DocFile{{Path: "pages/a.md", Content: []byte("{% x %}\n")}}},
		domain.DocsFormat{Layouts: []domain.DocsLayout{jekyllLayout()}})
	got := site.Markdown(site.Pages[0])
	if !strings.Contains(got, "`{% x %}`") || strings.Contains(got, "](") {
		t.Errorf("Markdown = %q, want the omitted tag without a link", got)
	}
}
