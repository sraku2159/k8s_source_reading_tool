package git_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docsformat"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docssource/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepotest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestMain(m *testing.M) {
	gitrepotest.IsolateGlobalConfig()
	os.Exit(m.Run())
}

var v136 = domain.KubeVersion{Major: 1, Minor: 36}

// website は、kubernetes/website の形の小さなリポジトリを作り、file:// の URL を返す。main に1コミットを置き、
// branches のブランチを main から作る。
func website(t *testing.T, branches ...string) (*gitrepotest.Repo, string) {
	t.Helper()
	r := gitrepotest.New(t)
	r.Git("config", "uploadpack.allowFilter", "true")
	r.Commit("docs", map[string]string{
		"content/en/docs/concepts/workloads/pods/_index.md":                               "---\ntitle: Pods\n---\n",
		"content/en/docs/concepts/workloads/pods-a.md":                                    "---\ntitle: A\n---\n",
		"content/en/docs/reference/command-line-tools-reference/feature-gates/Sidecar.md": "---\ntitle: Sidecar\n---\n",
		"content/en/docs/images/diagram.svg":                                              "<svg/>\n",
		"content/en/examples/pods/simple-pod.yaml":                                        "kind: Pod\n",
		"content/ja/docs/concepts/_index.md":                                              "---\ntitle: 概念\n---\n",
		"README.md":                                                                       "website\n",
	})
	for _, b := range branches {
		r.Git("branch", b)
	}
	return r, "file://" + r.Dir
}

func newSource(t *testing.T, cacheDir, location string) *git.Source {
	t.Helper()
	s, err := git.New(cacheDir, location, docsformat.Builtin)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContract(t *testing.T) {
	contract.RunDocsSource(t, func(t *testing.T) contract.DocsSourceFixture {
		_, loc := website(t, "release-1.36")
		return contract.DocsSourceFixture{Source: newSource(t, t.TempDir(), loc), Format: docsformat.Builtin(), Version: v136}
	})
}

func TestDocsReadsOnlyTheEnglishPagesAndExamples(t *testing.T) {
	_, loc := website(t, "release-1.36")
	d, err := newSource(t, t.TempDir(), loc).Docs(t.Context(), v136)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range append(d.Pages, d.Examples...) {
		paths = append(paths, f.Path)
	}
	want := []string{
		"content/en/docs/concepts/workloads/pods-a.md",
		"content/en/docs/concepts/workloads/pods/_index.md",
		"content/en/docs/reference/command-line-tools-reference/feature-gates/Sidecar.md",
		"content/en/examples/pods/simple-pod.yaml",
	}
	if !slices.Equal(paths, want) {
		t.Errorf("paths = %q, want %q", paths, want)
	}
	if d.Branch != "release-1.36" || d.Version != v136 || len(d.Commit) != 40 {
		t.Errorf("Docs = branch %q version %s commit %q", d.Branch, d.Version, d.Commit)
	}
}

var v19 = domain.KubeVersion{Major: 1, Minor: 9}

// oldWebsite は、release-1.9 までの形（直下の docs/ に Jekyll の形のページがある）の小さなリポジトリを作り、file:// の URL を返す。
func oldWebsite(t *testing.T) (*gitrepotest.Repo, string) {
	t.Helper()
	r := gitrepotest.New(t)
	r.Git("config", "uploadpack.allowFilter", "true")
	r.Commit("docs", map[string]string{
		"docs/tasks/run.md":                      "---\ntitle: Run\n---\n",
		"docs/tasks/run.yaml":                    "kind: Pod\n",
		"docs/images/a.svg":                      "<svg/>\n",
		"docs/api/node_modules/jquery/README.md": "jQuery\n",
		"docs/api/node_modules/jquery/jquery.js": "x\n",
		"_includes/task-tutorial-prereqs.md":     "You need a cluster.\n",
		"_includes/head.html":                    "<head/>\n",
		"_data/glossary/pod.yaml":                "id: pod\n",
		"_data/concepts.yml":                     "toc: []\n",
		"cn/docs/tasks/run.md":                   "---\ntitle: Run\n---\n",
	})
	r.Git("branch", "release-1.9")
	return r, "file://" + r.Dir
}

func TestContractOfTheJekyllLayout(t *testing.T) {
	contract.RunDocsSource(t, func(t *testing.T) contract.DocsSourceFixture {
		_, loc := oldWebsite(t)
		return contract.DocsSourceFixture{Source: newSource(t, t.TempDir(), loc), Format: docsformat.Builtin(), Version: v19}
	})
}

// content/en/docs のないブランチ（release-1.9 以前の形）では、直下の docs/ のページと、中に入れるファイルを取り出す。
func TestDocsReadsTheJekyllLayout(t *testing.T) {
	_, loc := oldWebsite(t)
	cache := t.TempDir()
	d, err := newSource(t, cache, loc).Docs(t.Context(), v19)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range slices.Concat(d.Pages, d.Examples, d.Partials) {
		paths = append(paths, f.Path)
	}
	want := []string{"docs/tasks/run.md", "docs/tasks/run.yaml", "_data/glossary/pod.yaml", "_includes/task-tutorial-prereqs.md"}
	if !slices.Equal(paths, want) {
		t.Errorf("paths = %q, want %q", paths, want)
	}
	// 使わないファイルは、作業ツリーにも取り出さない。
	for _, name := range []string{"node_modules", "a.svg", "head.html"} {
		for _, depth := range []string{"*", "*/*", "*/*/*", "*/*/*/*"} {
			if left, _ := filepath.Glob(filepath.Join(cache, "docs", "*", "release-1.9", depth, name)); len(left) != 0 {
				t.Errorf("checked out %q", left)
			}
		}
	}
}

// 前の読み方で取ったクローンがあっても、いまの読み方のファイルを取り出し直す。どの置き場所にもページがなければエラーにする。
func TestDocsFollowsTheCurrentLayouts(t *testing.T) {
	_, loc := website(t, "release-1.36")
	format, cache := docsformat.Builtin(), t.TempDir()
	open := func() (domain.Docs, error) {
		s, err := git.New(cache, loc, func() domain.DocsFormat { return format })
		if err != nil {
			t.Fatal(err)
		}
		return s.Docs(t.Context(), v136)
	}
	builtin := format.Layouts
	format.Layouts = []domain.DocsLayout{{Syntax: domain.SyntaxHugo, PagesDir: "nowhere"}}
	if d, err := open(); err == nil {
		t.Errorf("Docs without a page = %d pages, want an error", len(d.Pages))
	}
	format.Layouts = builtin
	if d, err := open(); err != nil || len(d.Pages) != 3 || len(d.Examples) != 1 {
		t.Errorf("Docs with the new layouts = %d pages, %d examples, %v; want 3 and 1", len(d.Pages), len(d.Examples), err)
	}
}

// 前の読み方で取ったクローンしかなく、取り直せないときは、取り直せなかった理由を返す。足りないファイルのある結果は覚えず、
// つながったら取り直す。
func TestDocsWithNewLayoutsWhileOffline(t *testing.T) {
	r, loc := oldWebsite(t)
	format, cache := docsformat.Builtin(), t.TempDir()
	builtin := format.Layouts
	pagesOnly := []domain.DocsLayout{{Syntax: domain.SyntaxJekyll, PagesDir: "docs"}}
	for _, tc := range []struct {
		name  string
		first []domain.DocsLayout
		pages int
	}{{"no page in the old clone", builtin[:1], 0}, {"no example in the old clone", pagesOnly, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			format.Layouts = tc.first
			s, err := git.New(filepath.Join(cache, tc.name), loc, func() domain.DocsFormat { return format })
			if err != nil {
				t.Fatal(err)
			}
			_, _ = s.Docs(t.Context(), v19)
			format.Layouts = builtin
			if err := os.Rename(r.Dir, r.Dir+"-gone"); err != nil {
				t.Fatal(err)
			}
			d, err := s.Docs(t.Context(), v19)
			if tc.pages == 0 && (err == nil || !strings.Contains(err.Error(), "fetch release-1.9")) {
				t.Errorf("Docs while offline: %v, want the reason of the failed fetch", err)
			}
			if len(d.Pages) != tc.pages || len(d.Examples) != 0 {
				t.Errorf("Docs while offline = %d pages, %d examples, want %d and 0", len(d.Pages), len(d.Examples), tc.pages)
			}
			if err := os.Rename(r.Dir+"-gone", r.Dir); err != nil {
				t.Fatal(err)
			}
			if d, err := s.Docs(t.Context(), v19); err != nil || len(d.Pages) != 1 || len(d.Examples) != 1 {
				t.Errorf("Docs while online again = %d pages, %d examples, %v; want 1 and 1", len(d.Pages), len(d.Examples), err)
			}
		})
	}
}

func TestDocsFallsBackToDevAndMain(t *testing.T) {
	_, loc := website(t, "dev-1.37")
	s := newSource(t, t.TempDir(), loc)
	for _, tc := range []struct {
		v    domain.KubeVersion
		want string
	}{{domain.KubeVersion{Major: 1, Minor: 37}, "dev-1.37"}, {domain.KubeVersion{Major: 1, Minor: 99}, "main"}} {
		d, err := s.Docs(t.Context(), tc.v)
		if err != nil {
			t.Fatalf("Docs(%s): %v", tc.v, err)
		}
		if d.Branch != tc.want {
			t.Errorf("Docs(%s).Branch = %q, want %q", tc.v, d.Branch, tc.want)
		}
	}
}

func TestDocsUsesTheOldCloneWhenTheRemoteIsGone(t *testing.T) {
	r, loc := website(t, "release-1.36")
	cache := t.TempDir()
	first, err := newSource(t, cache, loc).Docs(t.Context(), v136)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(r.Dir); err != nil {
		t.Fatal(err)
	}
	// 新しいプロセス（Source）では取り直そうとして失敗し、前のクローンを使う。
	again, err := newSource(t, cache, loc).Docs(t.Context(), v136)
	if err != nil {
		t.Fatalf("Docs without the remote: %v", err)
	}
	if again.Commit != first.Commit || len(again.Pages) != len(first.Pages) {
		t.Errorf("Docs without the remote = commit %q %d pages, want %q %d pages", again.Commit, len(again.Pages), first.Commit, len(first.Pages))
	}
	// クローンのないブランチは取れない。
	if _, err := newSource(t, t.TempDir(), loc).Docs(t.Context(), v136); err == nil {
		t.Error("Docs without the remote and without a clone succeeded")
	}
}

func TestDocsTakesNewCommitsInANewProcess(t *testing.T) {
	r, loc := website(t, "release-1.36")
	cache := t.TempDir()
	first, err := newSource(t, cache, loc).Docs(t.Context(), v136)
	if err != nil {
		t.Fatal(err)
	}
	r.Git("checkout", "--quiet", "release-1.36")
	c := r.Commit("new page", map[string]string{"content/en/docs/tasks/new.md": "---\ntitle: New\n---\n"})
	s := newSource(t, cache, loc)
	d, err := s.Docs(t.Context(), v136)
	if err != nil {
		t.Fatal(err)
	}
	if d.Commit != c || len(d.Pages) != len(first.Pages)+1 {
		t.Errorf("Docs after a new commit = commit %q %d pages, want %q %d pages", d.Commit, len(d.Pages), c, len(first.Pages)+1)
	}
	// 同じプロセスでは取り直さない。
	r.Commit("another page", map[string]string{"content/en/docs/tasks/another.md": "---\ntitle: Another\n---\n"})
	if again, err := s.Docs(t.Context(), v136); err != nil || again.Commit != c {
		t.Errorf("Docs again in the same process = %q, %v; want %q", again.Commit, err, c)
	}
}

// 読み方のブランチが変わったら、同じプロセスでも、新しいブランチから取り直す。
func TestDocsFollowsTheCurrentBranches(t *testing.T) {
	_, loc := website(t, "release-1.36", "other-1.36")
	format := docsformat.Builtin()
	s, err := git.New(t.TempDir(), loc, func() domain.DocsFormat { return format })
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ branch, want string }{{"release-{version}", "release-1.36"}, {"other-{version}", "other-1.36"}} {
		format.Branches = []string{tc.branch}
		if d, err := s.Docs(t.Context(), v136); err != nil || d.Branch != tc.want {
			t.Errorf("Docs with the branch %s = %q, %v; want %q", tc.branch, d.Branch, err, tc.want)
		}
	}
	if _, err := git.New(t.TempDir(), loc, nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New without a format: %v, want ErrInvalidArgument", err)
	}
}

func TestDocsLeavesNoHalfClone(t *testing.T) {
	_, loc := website(t)
	cache := t.TempDir()
	if _, err := newSource(t, cache, loc+"-missing").Docs(t.Context(), v136); err == nil {
		t.Fatal("Docs of a missing repository succeeded")
	}
	entries, _ := filepath.Glob(filepath.Join(cache, "docs", "*", "*"))
	if len(entries) != 0 {
		t.Errorf("left %q", entries)
	}
}

func TestNewRejectsBadArguments(t *testing.T) {
	if _, err := git.New("relative", git.DefaultLocation, docsformat.Builtin); err == nil {
		t.Error("New with a relative cache directory succeeded")
	}
	if _, err := git.New(t.TempDir(), "--upload-pack=touch /tmp/x", docsformat.Builtin); err == nil {
		t.Error("New with an option as the location succeeded")
	}
}
