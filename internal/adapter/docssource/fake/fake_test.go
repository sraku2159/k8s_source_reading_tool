package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docsformat"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docssource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunDocsSource(t, func(t *testing.T) contract.DocsSourceFixture {
		s := fake.New()
		v := domain.KubeVersion{Major: 1, Minor: 36}
		s.Add(domain.Docs{
			Version: v,
			Branch:  "release-1.36",
			Commit:  "4808519c4b6f2a1e0d6d2a5e3f1b9c7d8e0a1b2c",
			Pages: []domain.DocFile{
				{Path: "content/en/docs/reference/command-line-tools-reference/feature-gates/SidecarContainers.md", Content: []byte("---\ntitle: SidecarContainers\n---\n")},
				{Path: "content/en/docs/concepts/workloads/pods/_index.md", Content: []byte("---\ntitle: Pods\n---\n")},
			},
			Examples: []domain.DocFile{{Path: "content/en/examples/pods/simple-pod.yaml", Content: []byte("kind: Pod\n")}},
		})
		return contract.DocsSourceFixture{Source: s, Format: docsformat.Builtin(), Version: v}
	})
}

func TestContractOfTheJekyllLayout(t *testing.T) {
	contract.RunDocsSource(t, func(t *testing.T) contract.DocsSourceFixture {
		s := fake.New()
		v := domain.KubeVersion{Major: 1, Minor: 9}
		s.Add(domain.Docs{
			Version:  v,
			Branch:   "release-1.9",
			Commit:   "4808519c4b6f2a1e0d6d2a5e3f1b9c7d8e0a1b2c",
			Pages:    []domain.DocFile{{Path: "docs/tasks/run.md"}, {Path: "docs/concepts/pod.md"}},
			Examples: []domain.DocFile{{Path: "docs/tasks/pod.yaml"}},
			Partials: []domain.DocFile{{Path: "_includes/task-tutorial-prereqs.md"}, {Path: "_data/glossary/pod.yaml"}},
		})
		return contract.DocsSourceFixture{Source: s, Format: docsformat.Builtin(), Version: v}
	})
}
