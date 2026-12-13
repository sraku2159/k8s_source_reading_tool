package git_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepotest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	fetcher "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	v1Main = "package main\n\nfunc main() {}\n"
	v2Main = "package main\n\nfunc main() { run() }\n"
	v3Main = "package main\n\nfunc main() { run(); stop() }\n"
)

type fixture struct {
	repo       *gitrepotest.Repo
	browser    git.Browser
	fetcher    *fetcher.Fetcher
	c1, c2, c3 string
}

// newFixture は、3つのコミットの小さなリポジトリを作る。main.go の3行目は c1、c2、c3 で変わり、
// README.md は c2 で足す。v1.36.0 は c2、main は c3。
func newFixture(t *testing.T) fixture {
	t.Helper()
	r := gitrepotest.New(t)
	cache := t.TempDir()
	f, err := fetcher.New(cache)
	if err != nil {
		t.Fatal(err)
	}
	b, err := git.New(cache)
	if err != nil {
		t.Fatal(err)
	}
	fx := fixture{repo: r, browser: b, fetcher: f}
	fx.c1 = r.Commit("add main", map[string]string{"cmd/main.go": v1Main})
	fx.c2 = r.Commit("change main", map[string]string{"cmd/main.go": v2Main, "README.md": "hello\n"})
	r.Git("tag", "v1.36.0")
	fx.c3 = r.Commit("change main again", map[string]string{"cmd/main.go": v3Main})
	return fx
}

func (fx fixture) resolve(t *testing.T, spec domain.SourceSpec) domain.ResolvedSource {
	t.Helper()
	src, err := fx.fetcher.Resolve(t.Context(), spec)
	if err != nil {
		t.Fatalf("Resolve(%+v): %v", spec, err)
	}
	return src
}

func TestMain(m *testing.M) {
	gitrepotest.IsolateGlobalConfig()
	os.Exit(m.Run())
}

func TestContract(t *testing.T) { runContract(t) }

// git の safe.bareRepository=explicit（bare のリポジトリを --git-dir なしで開かない設定）でも動く。
func TestContractWithExplicitBareRepository(t *testing.T) {
	gitrepotest.RequireExplicitBareRepository(t)
	runContract(t)
}

func runContract(t *testing.T) {
	contract.RunSourceBrowser(t, func(t *testing.T) contract.SourceBrowserFixture {
		fx := newFixture(t)
		return contract.SourceBrowserFixture{
			Browser:     fx.browser,
			Source:      fx.resolve(t, domain.SourceSpec{Location: fx.repo.Dir, Ref: "v1.36.0"}),
			File:        "cmd/main.go",
			Content:     []byte(v2Main),
			Line:        3,
			MissingFile: "cmd/missing.go",
		}
	})
}

func TestReadFileReadsTheResolvedCommitNotTheLatest(t *testing.T) {
	fx := newFixture(t)
	for ref, want := range map[string]string{"v1.36.0": v2Main, "main": v3Main, fx.c1: v1Main} {
		src := fx.resolve(t, domain.SourceSpec{Location: fx.repo.Dir, Ref: ref})
		got, err := fx.browser.ReadFile(t.Context(), src, "cmd/main.go")
		if err != nil || string(got) != want {
			t.Errorf("ReadFile at %s = %q, %v; want %q", ref, got, err, want)
		}
	}
	src := fx.resolve(t, domain.SourceSpec{Location: fx.repo.Dir, Ref: fx.c1})
	if _, err := fx.browser.ReadFile(t.Context(), src, "README.md"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("ReadFile of a file added later: got %v, want ErrNotFound", err)
	}
	if _, err := fx.browser.ReadFile(t.Context(), src, "cmd"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("ReadFile of a directory: got %v, want ErrNotFound", err)
	}
}

// 作業ツリーの参照先は、書き換え中の中身ではなく HEAD のコミットの中身を読む。
func TestReadFileOfAWorkingTreeReadsTheHeadCommit(t *testing.T) {
	fx := newFixture(t)
	if err := os.WriteFile(filepath.Join(fx.repo.Dir, "cmd", "main.go"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := fx.resolve(t, domain.SourceSpec{Location: fx.repo.Dir, WorkingTree: true})
	got, err := fx.browser.ReadFile(t.Context(), src, "cmd/main.go")
	if err != nil || string(got) != v3Main {
		t.Errorf("ReadFile = %q, %v; want the HEAD content", got, err)
	}
}

func TestPermalinkPointsToTheCommitOnTheRemote(t *testing.T) {
	fx := newFixture(t)
	src := fx.resolve(t, domain.SourceSpec{Location: fx.repo.Dir, Ref: "v1.36.0"})
	got, err := fx.browser.Permalink(src, "cmd/main.go", 3)
	want := "https://github.com/example/small/blob/" + fx.c2 + "/cmd/main.go#L3"
	if err != nil || got != want {
		t.Errorf("Permalink = %q, %v; want %q", got, err, want)
	}
	if _, err := fx.browser.Permalink(src, "cmd/main.go", 0); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Permalink of line 0: got %v, want ErrInvalidArgument", err)
	}
	src.RemoteURL = ""
	if _, err := fx.browser.Permalink(src, "cmd/main.go", 3); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Permalink without a remote URL: got %v, want ErrNotFound", err)
	}
}

func TestLineHistoryListsOnlyCommitsThatChangedTheLine(t *testing.T) {
	fx := newFixture(t)
	for _, tc := range []struct {
		ref  string
		line int
		want []string
	}{
		{"main", 3, []string{"change main again", "change main", "add main"}},
		{"v1.36.0", 3, []string{"change main", "add main"}},
		{"main", 1, []string{"add main"}},
	} {
		src := fx.resolve(t, domain.SourceSpec{Location: fx.repo.Dir, Ref: tc.ref})
		commits, err := fx.browser.LineHistory(t.Context(), src, "cmd/main.go", tc.line)
		if err != nil {
			t.Fatalf("LineHistory(%s, %d): %v", tc.ref, tc.line, err)
		}
		var subjects []string
		for _, c := range commits {
			subjects = append(subjects, c.Subject)
			if c.Author != "Alice" || c.Time.IsZero() || len(c.Hash) != 40 {
				t.Errorf("incomplete commit %+v", c)
			}
		}
		if !slices.Equal(subjects, tc.want) {
			t.Errorf("LineHistory(%s, %d) = %v, want %v", tc.ref, tc.line, subjects, tc.want)
		}
	}
	src := fx.resolve(t, domain.SourceSpec{Location: fx.repo.Dir, Ref: "main"})
	if _, err := fx.browser.LineHistory(t.Context(), src, "cmd/main.go", 99); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("LineHistory past the end: got %v, want ErrNotFound", err)
	}
	if _, err := fx.browser.LineHistory(t.Context(), src, "cmd/missing.go", 1); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("LineHistory of a missing file: got %v, want ErrNotFound", err)
	}
}

// コミットが完全なハッシュでないときは、git に渡さずに失敗する（オプションや式として解釈させない）。
func TestCommitThatIsNotAHashIsNotPassedToGit(t *testing.T) {
	fx := newFixture(t)
	src := fx.resolve(t, domain.SourceSpec{Location: fx.repo.Dir, Ref: "main"})
	for _, c := range []string{"--output=x", "HEAD", "main"} {
		bad := src
		bad.Commit = c
		if _, err := fx.browser.ReadFile(t.Context(), bad, "cmd/main.go"); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("ReadFile with commit %q: got %v, want ErrInvalidArgument", c, err)
		}
		if _, err := fx.browser.LineHistory(t.Context(), bad, "cmd/main.go", 1); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("LineHistory with commit %q: got %v, want ErrInvalidArgument", c, err)
		}
	}
}

func TestNewRequiresAnAbsoluteCacheDir(t *testing.T) {
	if _, err := git.New("relative"); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("New(relative) = %v, want ErrInvalidPath", err)
	}
}

// TestListDirReadsTheResolvedCommit は、ListDir が最新ではなく解決したコミットのディレクトリを読み、
// シンボリックリンクをファイルとして返し、サブモジュールを含めないことを確かめる。
func TestListDirReadsTheResolvedCommit(t *testing.T) {
	fx := newFixture(t)
	old := fx.resolve(t, domain.SourceSpec{Location: fx.repo.Dir, Ref: fx.c1})
	got, err := fx.browser.ListDir(t.Context(), old, "")
	if want := []domain.DirEntry{{Name: "cmd", Dir: true}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("ListDir at c1 = %+v, %v; want %+v", got, err, want)
	}

	if err := os.Symlink("main.go", filepath.Join(fx.repo.Dir, "cmd", "link.go")); err != nil {
		t.Fatal(err)
	}
	fx.repo.Git("add", "cmd/link.go")
	fx.repo.Git("update-index", "--add", "--cacheinfo", "160000,"+fx.c1+",cmd/sub")
	fx.repo.Git("commit", "--quiet", "-m", "add a link and a submodule")
	head := fx.resolve(t, domain.SourceSpec{Location: fx.repo.Dir, Ref: "main"})
	got, err = fx.browser.ListDir(t.Context(), head, "cmd")
	if want := []domain.DirEntry{{Name: "link.go"}, {Name: "main.go"}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("ListDir(cmd) at main = %+v, %v; want %+v", got, err, want)
	}
	got, err = fx.browser.ListDir(t.Context(), head, ".")
	if want := []domain.DirEntry{{Name: "README.md"}, {Name: "cmd", Dir: true}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("ListDir(.) at main = %+v, %v; want %+v", got, err, want)
	}
	if _, err := fx.browser.ListDir(t.Context(), head, "cmd/sub"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("ListDir of a submodule: got %v, want ErrNotFound", err)
	}
}
