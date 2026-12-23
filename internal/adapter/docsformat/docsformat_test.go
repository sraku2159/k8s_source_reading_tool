package docsformat_test

import (
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docsformat"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ブランチは、リリース、リリース前、最新の順に探す。
func TestBuiltinBranches(t *testing.T) {
	got := docsformat.Builtin().BranchesFor(domain.KubeVersion{Major: 1, Minor: 37})
	if want := []string{"release-1.37", "dev-1.37", "main"}; !slices.Equal(got, want) {
		t.Errorf("BranchesFor = %q, want %q", got, want)
	}
}

// 組み込みのショートコードと見出し（docs.yaml）。読み方にない名前は黙って外すので、消し忘れと誤字に気づけるよう、すべて比べる。
func TestBuiltinHugoNames(t *testing.T) {
	f := docsformat.Builtin().Layouts[0]
	if f.Syntax != domain.SyntaxHugo || f.PagesDir != "content/en/docs" || f.ExamplesDir != "content/en/examples" {
		t.Errorf("Layouts[0] = %s %s %s", f.Syntax, f.PagesDir, f.ExamplesDir)
	}
	wantShortcodes := []domain.DocShortcode{
		{Name: "note", Render: domain.RenderCallout, Label: "Note"},
		{Name: "caution", Render: domain.RenderCallout, Label: "Caution"},
		{Name: "warning", Render: domain.RenderCallout, Label: "Warning"},
		{Name: "alert", Render: domain.RenderCallout, Label: "Note"},
		{Name: "mermaid", Render: domain.RenderCodeBlock, Language: "mermaid"},
		{Name: "highlight", Render: domain.RenderCodeBlock},
		{Name: "code_sample", Render: domain.RenderCodeSample},
		{Name: "codenew", Render: domain.RenderCodeSample},
		{Name: "glossary_tooltip", Render: domain.RenderGlossary},
		{Name: "heading", Render: domain.RenderHeading},
		{Name: "ref", Render: domain.RenderLink},
		{Name: "relref", Render: domain.RenderLink},
		{Name: "feature-state", Render: domain.RenderFeatureState},
		{Name: "skew", Render: domain.RenderVersionSkew},
		{Name: "param", Render: domain.RenderSiteParam},
		{Name: "tab", Render: domain.RenderTab},
		{Name: "figure", Render: domain.RenderFigure},
		{Name: "api-reference", Render: domain.RenderAPILink},
	}
	if !slices.Equal(f.Shortcodes, wantShortcodes) {
		t.Errorf("Shortcodes =\n%+v\nwant\n%+v", f.Shortcodes, wantShortcodes)
	}
	wantHeadings := []domain.DocHeading{
		{Name: "prerequisites", Text: "Before you begin"},
		{Name: "whatsnext", Text: "What's next"},
		{Name: "objectives", Text: "Objectives"},
		{Name: "cleanup", Text: "Clean up"},
		{Name: "synopsis", Text: "Synopsis"},
		{Name: "options", Text: "Options"},
		{Name: "seealso", Text: "See Also"},
		{Name: "parentoptions", Text: "Options inherited from parent commands"},
		{Name: "examples", Text: "Examples"},
		{Name: "envvars", Text: "Environment variables"},
	}
	if !slices.Equal(f.Headings, wantHeadings) {
		t.Errorf("Headings =\n%+v\nwant\n%+v", f.Headings, wantHeadings)
	}
}

func TestLoadRejectsInvalidFiles(t *testing.T) {
	for name, b := range map[string]string{
		"unknown field":   "branches: [main]\nbranch: main\n",
		"duplicate field": "branches: [main]\nbranches: [dev]\n",
		"invalid format":  "branches: [main]\nlayouts:\n  - {syntax: hugo, pagesDir: docs, shortcodes: [{name: note, render: shell}]}\n",
		"no layout":       "branches: [main]\n",
		"empty":           "",
		"not yaml":        "branches: [",
	} {
		t.Run(name, func(t *testing.T) {
			if f, err := docsformat.Load([]byte(b)); err == nil {
				t.Errorf("Load = %+v, want an error", f)
			}
		})
	}
}
