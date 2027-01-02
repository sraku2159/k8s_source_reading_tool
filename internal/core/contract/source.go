package contract

import (
	"bytes"
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// invalidPaths は、どの実装も domain.ErrInvalidPath を返すパス。
var invalidPaths = []string{"", "/etc/passwd", "../outside", "a/../../outside"}

// SourceFetcherFixture は SourceFetcher の契約テストの入力。
type SourceFetcherFixture struct {
	Fetcher port.SourceFetcher
	// Spec は解決できる参照先。
	Spec domain.SourceSpec
	// MissingSpec は存在しない参照先。
	MissingSpec domain.SourceSpec
	// File は Spec に存在するファイル（リポジトリからの相対パス）、Content はその中身。
	File    string
	Content []byte
	// WorkTreeSpec は、作業ツリーを使う参照先（WorkingTree を true にする）。Location は、変更のない作業ツリーにし、
	// テストごとに新しいものを返す。作業ツリーを扱えない実装（リモートだけを読むものなど）は空にし、
	// その場合は作業ツリーのテストを飛ばす。
	WorkTreeSpec domain.SourceSpec
}

// RunSourceFetcher は SourceFetcher の契約テスト。
func RunSourceFetcher(t *testing.T, newFixture func(t *testing.T) SourceFetcherFixture) {
	resolve := func(t *testing.T) (SourceFetcherFixture, domain.ResolvedSource) {
		f := newFixture(t)
		src, err := f.Fetcher.Resolve(testContext(t), f.Spec)
		must(t, err, "Resolve")
		return f, src
	}

	t.Run("Resolve", func(t *testing.T) {
		f, src := resolve(t)
		if src.Commit == "" {
			t.Fatal("resolved commit is empty")
		}
		if src.Spec != f.Spec {
			t.Errorf("resolved spec = %+v, want %+v", src.Spec, f.Spec)
		}
		again, err := f.Fetcher.Resolve(testContext(t), f.Spec)
		must(t, err, "second Resolve")
		if again.Commit != src.Commit {
			t.Errorf("Resolve is not stable: %q then %q", src.Commit, again.Commit)
		}
		_, err = f.Fetcher.Resolve(testContext(t), f.MissingSpec)
		expectErrorIs(t, err, domain.ErrNotFound, "Resolve a missing ref")
	})

	t.Run("Fetch", func(t *testing.T) {
		f, src := resolve(t)
		dest := t.TempDir()
		must(t, f.Fetcher.Fetch(testContext(t), src, dest), "Fetch")
		got, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(f.File)))
		must(t, err, "read the fetched file")
		if !bytes.Equal(got, f.Content) {
			t.Error("fetched file differs from the content of the commit")
		}
	})

	t.Run("FetchAgain", func(t *testing.T) {
		f, src := resolve(t)
		ctx := testContext(t)
		dest := t.TempDir()
		path := filepath.Join(dest, filepath.FromSlash(f.File))
		must(t, f.Fetcher.Fetch(ctx, src, dest), "Fetch")

		// 書き換えられたファイルも、消されたファイルも、同じ src の Fetch し直しでコミットの中身に戻る。
		must(t, os.WriteFile(path, []byte("kaidoku contract: changed"), 0o644), "change the fetched file")
		must(t, f.Fetcher.Fetch(ctx, src, dest), "Fetch into the fetched directory")
		got, err := os.ReadFile(path)
		must(t, err, "read the fetched file")
		if !bytes.Equal(got, f.Content) {
			t.Error("Fetch did not restore a changed file")
		}
		must(t, os.Remove(path), "remove the fetched file")
		must(t, f.Fetcher.Fetch(ctx, src, dest), "Fetch after removing a file")
		got, err = os.ReadFile(path)
		must(t, err, "read the restored file")
		if !bytes.Equal(got, f.Content) {
			t.Error("Fetch did not restore a removed file")
		}
	})

	t.Run("WorkTree", func(t *testing.T) {
		f := newFixture(t)
		if f.WorkTreeSpec.Location == "" {
			t.Skip("the implementation does not handle working trees")
		}
		ctx := testContext(t)
		src, err := f.Fetcher.Resolve(ctx, f.WorkTreeSpec)
		must(t, err, "Resolve a working tree")
		if !filepath.IsAbs(src.WorkTree) {
			t.Errorf("WorkTree = %q, want an absolute path", src.WorkTree)
		}
		if src.Commit == "" {
			t.Error("resolved working tree has no HEAD commit")
		}
		if src.Dirty {
			t.Error("a clean working tree resolved as dirty")
		}

		must(t, os.WriteFile(filepath.Join(src.WorkTree, "kaidoku-contract-untracked.txt"), []byte("x"), 0o644), "add a file")
		again, err := f.Fetcher.Resolve(ctx, f.WorkTreeSpec)
		must(t, err, "Resolve a changed working tree")
		if !again.Dirty {
			t.Error("a working tree with an untracked file resolved as clean")
		}
		if again.Commit != src.Commit || again.WorkTree != src.WorkTree {
			t.Errorf("Resolve after the change = %+v, want the same commit and working tree as %+v", again, src)
		}

		_, err = f.Fetcher.Resolve(ctx, domain.SourceSpec{Location: t.TempDir(), WorkingTree: true})
		expectErrorIs(t, err, domain.ErrNotFound, "Resolve a directory that is not a working tree")
	})
}

// SourceBrowserFixture は SourceBrowser の契約テストの入力。
type SourceBrowserFixture struct {
	Browser port.SourceBrowser
	// Source は、SourceFetcher.Resolve で解決した参照先（Browser が読めるもの）。
	Source domain.ResolvedSource
	// File は Source に存在するファイル、Content は Source のコミットでのその中身。
	File    string
	Content []byte
	// Line は File の中の、変更の履歴がある行。
	Line int
	// MissingFile は Source に存在しないファイル（ディレクトリとしても存在しないもの）。
	MissingFile string
}

// RunSourceBrowser は SourceBrowser の契約テスト。
func RunSourceBrowser(t *testing.T, newFixture func(t *testing.T) SourceBrowserFixture) {
	t.Run("ReadFile", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		b, err := f.Browser.ReadFile(ctx, f.Source, f.File)
		must(t, err, "ReadFile")
		if !bytes.Equal(b, f.Content) {
			t.Errorf("ReadFile returned %q, want the content of the commit %q", b, f.Content)
		}
		_, err = f.Browser.ReadFile(ctx, f.Source, f.MissingFile)
		expectErrorIs(t, err, domain.ErrNotFound, "ReadFile of a missing file")
		for _, p := range invalidPaths {
			_, err = f.Browser.ReadFile(ctx, f.Source, p)
			expectErrorIs(t, err, domain.ErrInvalidPath, "ReadFile("+strconv.Quote(p)+")")
		}
	})

	t.Run("ListDir", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		parent, base := path.Split(f.File)
		parent = strings.TrimSuffix(parent, "/")
		entries, err := f.Browser.ListDir(ctx, f.Source, parent)
		must(t, err, "ListDir of the file's directory")
		if !slices.Contains(entries, domain.DirEntry{Name: base}) {
			t.Errorf("ListDir(%q) = %+v, want it to contain the file %q", parent, entries, base)
		}
		if !slices.IsSortedFunc(entries, func(a, b domain.DirEntry) int { return strings.Compare(a.Name, b.Name) }) {
			t.Errorf("ListDir(%q) = %+v, want entries in name order", parent, entries)
		}
		if parent != "" {
			top, _, _ := strings.Cut(parent, "/")
			for _, root := range []string{"", "."} {
				entries, err := f.Browser.ListDir(ctx, f.Source, root)
				must(t, err, "ListDir of the repository root")
				if !slices.Contains(entries, domain.DirEntry{Name: top, Dir: true}) {
					t.Errorf("ListDir(%q) = %+v, want it to contain the directory %q", root, entries, top)
				}
			}
		}
		_, err = f.Browser.ListDir(ctx, f.Source, f.MissingFile)
		expectErrorIs(t, err, domain.ErrNotFound, "ListDir of a missing directory")
		_, err = f.Browser.ListDir(ctx, f.Source, f.File)
		expectErrorIs(t, err, domain.ErrNotFound, "ListDir of a file")
		for _, p := range invalidPaths {
			if p == "" {
				continue // 空はリポジトリの直下を表す
			}
			_, err = f.Browser.ListDir(ctx, f.Source, p)
			expectErrorIs(t, err, domain.ErrInvalidPath, "ListDir("+strconv.Quote(p)+")")
		}
	})

	t.Run("Permalink", func(t *testing.T) {
		f := newFixture(t)
		src := f.Source
		link, err := f.Browser.Permalink(src, f.File, f.Line)
		must(t, err, "Permalink")
		if !strings.HasPrefix(link, "https://") {
			t.Errorf("permalink %q is not an https URL", link)
		}
		if !strings.Contains(link, src.Commit) {
			t.Errorf("permalink %q does not contain the commit %q", link, src.Commit)
		}
		if !strings.Contains(link, f.File) || !strings.HasSuffix(link, "#L"+strconv.Itoa(f.Line)) {
			t.Errorf("permalink %q does not point to %s line %d", link, f.File, f.Line)
		}
		for _, p := range invalidPaths {
			_, err = f.Browser.Permalink(src, p, 1)
			expectErrorIs(t, err, domain.ErrInvalidPath, "Permalink("+strconv.Quote(p)+")")
		}
	})

	t.Run("LineHistory", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		commits, err := f.Browser.LineHistory(ctx, f.Source, f.File, f.Line)
		must(t, err, "LineHistory")
		if len(commits) == 0 {
			t.Fatal("LineHistory returned no commits")
		}
		for i, c := range commits {
			if c.Hash == "" {
				t.Errorf("commit %d has no hash", i)
			}
			if i > 0 && c.Time.After(commits[i-1].Time) {
				t.Errorf("commits are not ordered newest first at %d", i)
			}
		}
		for _, p := range invalidPaths {
			_, err = f.Browser.LineHistory(ctx, f.Source, p, 1)
			expectErrorIs(t, err, domain.ErrInvalidPath, "LineHistory("+strconv.Quote(p)+")")
		}
	})
}

// NavigationKind は CodeNavigator のどの要求かを表す。
type NavigationKind string

const (
	NavigateDefinition      NavigationKind = "definition"
	NavigateImplementations NavigationKind = "implementations"
	NavigateCallers         NavigationKind = "callers"
	NavigateReferences      NavigationKind = "references"
)

// NavigationCase は、ある位置からの要求と、結果に含まれるべき位置。
type NavigationCase struct {
	Kind NavigationKind
	From domain.Position
	Want []domain.Position
}

// CodeNavigatorFixture は CodeNavigator の契約テストの入力。
type CodeNavigatorFixture struct {
	Navigator port.CodeNavigator
	// Cases は4種類の要求をそれぞれ1つ以上含める。
	Cases []NavigationCase
}

// RunCodeNavigator は CodeNavigator の契約テスト。
func RunCodeNavigator(t *testing.T, newFixture func(t *testing.T) CodeNavigatorFixture) {
	t.Run("CasesCoverAllKinds", func(t *testing.T) {
		f := newFixture(t)
		seen := map[NavigationKind]bool{}
		for _, c := range f.Cases {
			seen[c.Kind] = true
		}
		for _, k := range []NavigationKind{NavigateDefinition, NavigateImplementations, NavigateCallers, NavigateReferences} {
			if !seen[k] {
				t.Errorf("fixture has no %s case", k)
			}
		}
	})

	t.Run("Results", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		for _, c := range f.Cases {
			got, err := navigate(f.Navigator, c.Kind)(ctx, c.From)
			must(t, err, string(c.Kind))
			for _, p := range got {
				if _, err := domain.CleanRepoPath(p.File); (err != nil && !path.IsAbs(p.File)) || p.Line < 1 {
					t.Errorf("%s from %+v returned an invalid position %+v", c.Kind, c.From, p)
				}
			}
			for _, w := range c.Want {
				if !containsPosition(got, w) {
					t.Errorf("%s from %+v = %+v, want it to contain %+v", c.Kind, c.From, got, w)
				}
			}
		}
	})

	t.Run("InvalidPath", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		for _, k := range []NavigationKind{NavigateDefinition, NavigateImplementations, NavigateCallers, NavigateReferences} {
			_, err := navigate(f.Navigator, k)(ctx, domain.Position{File: "../outside.go", Line: 1, Column: 1})
			expectErrorIs(t, err, domain.ErrInvalidPath, string(k)+" with a path outside the repository")
			_, err = navigate(f.Navigator, k)(ctx, domain.Position{File: "/etc/passwd", Line: 1, Column: 1})
			expectErrorIs(t, err, domain.ErrInvalidPath, string(k)+" with a file that is not source code")
		}
	})
}

func navigate(n port.CodeNavigator, k NavigationKind) func(context.Context, domain.Position) ([]domain.Position, error) {
	switch k {
	case NavigateDefinition:
		return n.Definition
	case NavigateImplementations:
		return n.Implementations
	case NavigateCallers:
		return n.Callers
	default:
		return n.References
	}
}

// containsPosition は、want と同じファイルと行の位置が got にあるかを返す。want の列が 0 なら列を比べない。
func containsPosition(got []domain.Position, want domain.Position) bool {
	for _, g := range got {
		if g.File == want.File && g.Line == want.Line && (want.Column == 0 || g.Column == want.Column) {
			return true
		}
	}
	return false
}

// DependencyReaderFixture は DependencyReader の契約テストの入力。
type DependencyReaderFixture struct {
	Reader port.DependencyReader
	// Dir は、依存の情報を置いた依存元のソースコードのディレクトリ（絶対パス）。テストごとに新しいものを返す。
	Dir string
	// Name は Dir の依存の情報にある名前、Version はそのバージョン。
	Name    string
	Version string
	// MissingName は Dir の依存の情報にない名前。
	MissingName string
}

// RunDependencyReader は DependencyReader の契約テスト。
func RunDependencyReader(t *testing.T, newFixture func(t *testing.T) DependencyReaderFixture) {
	t.Run("Read", func(t *testing.T) {
		f := newFixture(t)
		got, err := f.Reader.Read(testContext(t), f.Dir, f.Name)
		must(t, err, "Read")
		if got.Name != f.Name || got.Version != f.Version {
			t.Errorf("Read returned %s %s, want %s %s", got.Name, got.Version, f.Name, f.Version)
		}
		file, err := domain.CleanRepoPath(got.File)
		must(t, err, "the returned file is a path inside the directory")
		b, err := os.ReadFile(filepath.Join(f.Dir, filepath.FromSlash(file)))
		must(t, err, "read the returned file")
		lines := strings.Split(string(b), "\n")
		if got.Line < 1 || got.Line > len(lines) || !strings.Contains(lines[got.Line-1], f.Version) {
			t.Errorf("line %d of %s does not contain the version %s", got.Line, file, f.Version)
		}
	})

	t.Run("MissingName", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Reader.Read(testContext(t), f.Dir, f.MissingName)
		expectErrorIs(t, err, domain.ErrNotFound, "Read a missing name")
	})

	t.Run("NoDependencyInformation", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Reader.Read(testContext(t), t.TempDir(), f.Name)
		expectErrorIs(t, err, domain.ErrNotFound, "Read from a directory without dependency information")
	})

	t.Run("RelativeDir", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Reader.Read(testContext(t), "relative/dir", f.Name)
		expectErrorIs(t, err, domain.ErrInvalidPath, "Read from a relative directory")
	})
}
