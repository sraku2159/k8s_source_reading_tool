package domain_test

import (
	"errors"
	"slices"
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

func TestParseKubeBinaryVersion(t *testing.T) {
	// v1.36.0 の staging/src/k8s.io/component-base/version/base.go の該当する行。
	base := []byte("var (\n\t// DefaultKubeBinaryVersion is the hard coded k8 binary version based on the latest K8s release.\n" +
		"\t// It is supposed to be consistent with gitMajor and gitMinor, except for local tests, where gitMajor and gitMinor are \"\".\n" +
		"\t// Should update for each minor release!\n\tDefaultKubeBinaryVersion = \"1.36\"\n)\n")
	got, err := domain.ParseKubeBinaryVersion(base)
	if err != nil || got != (domain.KubeVersion{Major: 1, Minor: 36}) {
		t.Errorf("ParseKubeBinaryVersion = %v, %v; want 1.36", got, err)
	}
	for _, bad := range []string{"package version\n", "\tDefaultKubeBinaryVersion = \"1.36.0\"\n", "// DefaultKubeBinaryVersion = \"1.36\" in a comment\n"} {
		if _, err := domain.ParseKubeBinaryVersion([]byte(bad)); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("ParseKubeBinaryVersion(%q) error = %v, want ErrNotFound", bad, err)
		}
	}
}

func TestDocsBranches(t *testing.T) {
	got := domain.DocsBranches(domain.KubeVersion{Major: 1, Minor: 37})
	if want := []string{"release-1.37", "dev-1.37", "main"}; !slices.Equal(got, want) {
		t.Errorf("DocsBranches = %q, want %q", got, want)
	}
}

func TestDocsPaths(t *testing.T) {
	for _, tc := range []struct {
		path          string
		page, example bool
	}{
		{"content/en/docs/concepts/workloads/pods/_index.md", true, false},
		{"content/en/docs/images/a.svg", false, false},
		{"content/en/docs/../docs/a.md", false, false},
		{"content/en/docs.md", false, false},
		{"content/en/examples/pods/simple-pod.yaml", false, true},
		{"/content/en/examples/a.yaml", false, false},
		{"content/ja/docs/a.md", false, false},
	} {
		if got := domain.IsDocsPagePath(tc.path); got != tc.page {
			t.Errorf("IsDocsPagePath(%q) = %v, want %v", tc.path, got, tc.page)
		}
		if got := domain.IsDocsExamplePath(tc.path); got != tc.example {
			t.Errorf("IsDocsExamplePath(%q) = %v, want %v", tc.path, got, tc.example)
		}
	}
}
