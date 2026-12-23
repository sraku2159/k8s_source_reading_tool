package docsite_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/docsite"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// docsFormat は、組み込みとは違う名前の、Hugo の読み方。名前がコードに残っていれば、この読み方のテストが落ちる。
func docsFormat() domain.DocsFormat {
	return domain.DocsFormat{
		Layouts: []domain.DocsLayout{{
			Syntax: domain.SyntaxHugo, PagesDir: "site/pages", ExamplesDir: "site/samples",
			Shortcodes: []domain.DocShortcode{
				{Name: "tip", Render: domain.RenderCallout, Label: "Tip"},
				{Name: "diagram", Render: domain.RenderCodeBlock, Language: "dot"},
				{Name: "include-example", Render: domain.RenderCodeSample},
				{Name: "term", Render: domain.RenderGlossary},
				{Name: "title", Render: domain.RenderHeading},
				{Name: "ver", Render: domain.RenderVersionSkew},
			},
			Headings: []domain.DocHeading{{Name: "next", Text: "Next steps"}},
		}},
	}
}

// ショートコードは、読み方に書いた名前だけで直す。読み方にない名前（note、mermaid、skew など）は、コードブロックの外では
// 外し、中ではそのまま残す。
func TestMarkdownUsesTheNamesInTheFormat(t *testing.T) {
	site := docsite.New(domain.Docs{
		Version:  domain.KubeVersion{Major: 1, Minor: 36},
		Examples: []domain.DocFile{{Path: "site/samples/a.yaml", Content: []byte("kind: Pod\n")}},
	}, docsFormat())
	for _, tc := range []struct{ name, body, want string }{
		{"callout", "{{< tip >}}\nRead.\n{{< /tip >}}\nAfter.\n", "> **Tip:**\n> Read.\n\nAfter.\n"},
		{"code block", "{{< diagram >}}\na -> b\n{{< /mermaid >}}\n{{< /diagram >}}\n", "```dot\na -> b\n{{< /mermaid >}}\n```\n"},
		{"code sample", "{{< include-example file=\"a.yaml\" >}}\n", "`a.yaml`\n\n```yaml\nkind: Pod\n```\n"},
		{"glossary, heading and version", "## {{% title \"next\" %}}\n\nA {{< term text=\"Pod\" >}} in {{< ver currentVersion >}}.\n", "## Next steps\n\nA Pod in 1.36.\n"},
		{"names not in the format", "{{< note >}}Read {{< skew currentVersion >}}.{{< /note >}}\n\n```\n{{< skew currentVersion >}} {{< ver currentVersion >}}\n```\n",
			"Read .\n\n```\n{{< skew currentVersion >}} 1.36\n```\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := site.Markdown(docsite.Page{Path: "site/pages/a.md", Body: tc.body}); got != tc.want {
				t.Errorf("Markdown =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
