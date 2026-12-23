package contract

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// DocsSourceFixture は DocsSource の契約テストの入力。
type DocsSourceFixture struct {
	Source port.DocsSource
	// Format は、Source がブランチとページの置き場所を探すのに使う読み方。
	Format domain.DocsFormat
	// Version は、docs を取れるバージョン。
	Version domain.KubeVersion
}

// RunDocsSource は DocsSource の契約テスト。
func RunDocsSource(t *testing.T, newFixture func(t *testing.T) DocsSourceFixture) {
	t.Run("Known", func(t *testing.T) {
		f := newFixture(t)
		docs, err := f.Source.Docs(testContext(t), f.Version)
		must(t, err, "Docs")
		if err := checkDocs(docs, f.Version, f.Format); err != nil {
			t.Error(err)
		}
	})

	t.Run("Again", func(t *testing.T) {
		f := newFixture(t)
		first, err := f.Source.Docs(testContext(t), f.Version)
		must(t, err, "Docs")
		second, err := f.Source.Docs(testContext(t), f.Version)
		must(t, err, "Docs the second time")
		if first.Branch != second.Branch || first.Commit != second.Commit || len(first.Pages) != len(second.Pages) {
			t.Errorf("Docs the second time = branch %q commit %q %d pages, want branch %q commit %q %d pages",
				second.Branch, second.Commit, len(second.Pages), first.Branch, first.Commit, len(first.Pages))
		}
	})

	t.Run("InvalidVersion", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Source.Docs(testContext(t), domain.KubeVersion{Major: 0, Minor: 36})
		expectErrorIs(t, err, domain.ErrInvalidArgument, "Docs of major version 0")
	})
}

func checkDocs(docs domain.Docs, want domain.KubeVersion, format domain.DocsFormat) error {
	branches := format.BranchesFor(want)
	if docs.Version != want {
		return fmt.Errorf("Docs(%s).Version = %s", want, docs.Version)
	}
	if !slices.Contains(branches, docs.Branch) {
		return fmt.Errorf("Docs(%s).Branch = %q, want one of %q", want, docs.Branch, branches)
	}
	if docs.Commit == "" {
		return fmt.Errorf("Docs(%s).Commit is empty", want)
	}
	if len(docs.Pages) == 0 {
		return fmt.Errorf("Docs(%s) returned no page", want)
	}
	check := func(what string, files []domain.DocFile, valid func(string) bool) error {
		for i, f := range files {
			if !valid(f.Path) {
				return fmt.Errorf("Docs(%s).%s[%d].Path = %q is not under the directory", want, what, i, f.Path)
			}
			if i > 0 && files[i-1].Path >= f.Path {
				return fmt.Errorf("Docs(%s).%s is not sorted by path: %q before %q", want, what, files[i-1].Path, f.Path)
			}
		}
		return nil
	}
	layout := format.LayoutOf(docs.Pages)
	return errors.Join(
		check("Pages", docs.Pages, layout.IsPage),
		check("Examples", docs.Examples, layout.IsExample),
		check("Partials", docs.Partials, layout.IsPartial),
	)
}
