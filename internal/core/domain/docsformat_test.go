package domain_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// docsFormat は、組み込みとは違う名前の読み方。名前がコードに残っていれば、この読み方のテストが落ちる。
func docsFormat() domain.DocsFormat {
	return domain.DocsFormat{
		Branches: []string{"v{version}-docs", "latest"},
		Shortcodes: []domain.DocShortcode{
			{Name: "tip", Render: domain.RenderCallout, Label: "Tip"},
			{Name: "diagram", Render: domain.RenderCodeBlock, Language: "dot"},
			{Name: "include-example", Render: domain.RenderCodeSample},
			{Name: "term", Render: domain.RenderGlossary},
			{Name: "title", Render: domain.RenderHeading},
			{Name: "ver", Render: domain.RenderVersionSkew},
		},
		Headings: []domain.DocHeading{{Name: "next", Text: "Next steps"}},
	}
}

func TestDocsFormatBranchesFor(t *testing.T) {
	got := docsFormat().BranchesFor(domain.KubeVersion{Major: 1, Minor: 37})
	if want := []string{"v1.37-docs", "latest"}; !slices.Equal(got, want) {
		t.Errorf("BranchesFor = %q, want %q", got, want)
	}
}

// ショートコードは、読み方に書いた名前だけで直す。読み方にない名前（note、mermaid、skew など）は、コードブロックの外では
// 外し、中ではそのまま残す。
func TestDocMarkdownUsesTheNamesInTheFormat(t *testing.T) {
	site := domain.NewDocSite(domain.Docs{
		Version:  domain.KubeVersion{Major: 1, Minor: 36},
		Examples: []domain.DocFile{{Path: "content/en/examples/a.yaml", Content: []byte("kind: Pod\n")}},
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
			if got := site.DocMarkdown(domain.DocPage{Path: "content/en/docs/a.md", Body: tc.body}); got != tc.want {
				t.Errorf("DocMarkdown =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestDocsFormatValidate(t *testing.T) {
	if err := docsFormat().Validate(); err != nil {
		t.Fatalf("Validate = %v, want no error", err)
	}
	for name, change := range map[string]func(*domain.DocsFormat){
		"no branch":               func(f *domain.DocsFormat) { f.Branches = nil },
		"duplicate branch":        func(f *domain.DocsFormat) { f.Branches = []string{"main", "main"} },
		"branch like an option":   func(f *domain.DocsFormat) { f.Branches = []string{"--upload-pack=x"} },
		"branch with a directory": func(f *domain.DocsFormat) { f.Branches = []string{"../{version}"} },
		"unknown placeholder":     func(f *domain.DocsFormat) { f.Branches = []string{"release-{minor}"} },
		"shortcode without name":  func(f *domain.DocsFormat) { f.Shortcodes[0].Name = "" },
		"duplicate shortcode":     func(f *domain.DocsFormat) { f.Shortcodes[1].Name = "include-example" },
		"unknown render":          func(f *domain.DocsFormat) { f.Shortcodes[1].Render = "shell" },
		"callout without label":   func(f *domain.DocsFormat) { f.Shortcodes[0].Label = "" },
		"label of a glossary":     func(f *domain.DocsFormat) { f.Shortcodes[3].Label = "Note" },
		"language of a glossary":  func(f *domain.DocsFormat) { f.Shortcodes[3].Language = "go" },
		"heading without text":    func(f *domain.DocsFormat) { f.Headings[0].Text = "" },
		"duplicate heading":       func(f *domain.DocsFormat) { f.Headings = append(f.Headings, f.Headings[0]) },
	} {
		t.Run(name, func(t *testing.T) {
			f := docsFormat()
			change(&f)
			if err := f.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Validate = %v, want ErrInvalidArgument", err)
			}
		})
	}
}
