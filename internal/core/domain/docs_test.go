package domain_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestParseKubeVersion(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want domain.KubeVersion
		ok   bool
	}{
		{"1.36", domain.KubeVersion{Major: 1, Minor: 36}, true},
		{"1.0", domain.KubeVersion{Major: 1, Minor: 0}, true},
		{"v1.36", domain.KubeVersion{}, false},
		{"1.36.0", domain.KubeVersion{}, false},
		{"1.36+", domain.KubeVersion{}, false},
		{"1.036", domain.KubeVersion{}, false},
		{"", domain.KubeVersion{}, false},
	} {
		got, err := domain.ParseKubeVersion(tc.in)
		if tc.ok != (err == nil) || got != tc.want {
			t.Errorf("ParseKubeVersion(%q) = %v, %v; want %v, ok %v", tc.in, got, err, tc.want, tc.ok)
		}
		if !tc.ok && !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("ParseKubeVersion(%q) error = %v, want ErrInvalidArgument", tc.in, err)
		}
		if tc.ok && got.String() != tc.in {
			t.Errorf("ParseKubeVersion(%q).String() = %q", tc.in, got.String())
		}
	}
}

func TestIsDocsPagePath(t *testing.T) {
	for path, want := range map[string]bool{
		"content/en/docs/a.md": true, "docs/a.md": true,
		"docs/a.yaml": false, "docs/../docs/a.md": false, "/docs/a.md": false, "": false,
	} {
		if got := domain.IsDocsPagePath(path); got != want {
			t.Errorf("IsDocsPagePath(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestDocsLayoutPaths(t *testing.T) {
	hugo := domain.DocsLayout{PagesDir: "content/en/docs", ExamplesDir: "content/en/examples"}
	jekyll := domain.DocsLayout{
		PagesDir: "docs", ExamplesDir: "docs", ExampleFiles: []string{"*.yaml", "Dockerfile*"},
		IncludesDir: "_includes", GlossaryDir: "_data/glossary", ExcludedDirs: []string{"node_modules"},
	}
	for _, tc := range []struct {
		layout                 domain.DocsLayout
		path                   string
		page, example, partial bool
	}{
		{hugo, "content/en/docs/concepts/workloads/pods/_index.md", true, false, false},
		{hugo, "content/en/docs/images/a.svg", false, false, false},
		{hugo, "content/en/docs/../docs/a.md", false, false, false},
		{hugo, "content/en/docs.md", false, false, false},
		{hugo, "content/en/examples/pods/simple-pod.yaml", false, true, false},
		{hugo, "/content/en/examples/a.yaml", false, false, false},
		{hugo, "content/ja/docs/a.md", false, false, false},
		{jekyll, "docs/tasks/a.md", true, false, false},
		{jekyll, "docs/tasks/a.yaml", false, true, false},
		{jekyll, "docs/tasks/Dockerfile.v2", false, true, false},
		{jekyll, "docs/tasks/a.svg", false, false, false},
		{jekyll, "docs/node_modules/x/README.md", false, false, false},
		{jekyll, "docs/node_modules/x/a.yaml", false, false, false},
		{jekyll, "_includes/task-tutorial-prereqs.md", false, false, true},
		{jekyll, "_includes/head.html", false, false, false},
		{jekyll, "_data/glossary/pod.yaml", false, false, true},
	} {
		page, example, partial := tc.layout.IsPage(tc.path), tc.layout.IsExample(tc.path), tc.layout.IsPartial(tc.path)
		if page != tc.page || example != tc.example || partial != tc.partial {
			t.Errorf("%q: IsPage, IsExample, IsPartial = %v, %v, %v, want %v, %v, %v", tc.path, page, example, partial, tc.page, tc.example, tc.partial)
		}
	}
}
