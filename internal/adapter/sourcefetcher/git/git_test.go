package git_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepotest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	v1Main = "package main\n\nfunc main() {}\n"
	v2Main = "package main\n\nfunc main() { run() }\n"
	v3Main = "package main\n\nfunc main() { run(); stop() }\n"
)

// smallRepo は、3つのコミットを持つ小さなリポジトリ。feature ブランチは1つ目、v1.36.0 は2つ目、
// v1.37.0 と main は3つ目を指す。
type smallRepo struct {
	*gitrepotest.Repo
	c1, c2, c3 string
}

func newSmallRepo(t *testing.T) smallRepo {
	t.Helper()
	r := gitrepotest.New(t)
	s := smallRepo{Repo: r}
	s.c1 = r.Commit("add main", map[string]string{"cmd/main.go": v1Main})
	r.Git("branch", "feature")
	s.c2 = r.Commit("change main", map[string]string{"cmd/main.go": v2Main, "README.md": "hello\n"})
	r.Git("tag", "v1.36.0")
	s.c3 = r.Commit("change main again", map[string]string{"cmd/main.go": v3Main})
	r.Git("tag", "-a", "-m", "release", "v1.37.0")
	return s
}

func newFetcher(t *testing.T) *git.Fetcher {
	t.Helper()
	f, err := git.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return f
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
	contract.RunSourceFetcher(t, func(t *testing.T) contract.SourceFetcherFixture {
		r := newSmallRepo(t)
		work := gitrepotest.New(t)
		work.Commit("init", map[string]string{"a.txt": "a\n"})
		return contract.SourceFetcherFixture{
			Fetcher:      newFetcher(t),
			Spec:         domain.SourceSpec{Location: r.Dir, Ref: "v1.36.0"},
			MissingSpec:  domain.SourceSpec{Location: r.Dir, Ref: "v0.0.0-missing"},
			File:         "cmd/main.go",
			Content:      []byte(v2Main),
			WorkTreeSpec: domain.SourceSpec{Location: work.Dir, WorkingTree: true},
		}
	})
}

// タグ、注釈付きタグ、ブランチ、コミットのハッシュのどれで指定しても、同じコミットに解決できる。
func TestResolveReachesTheSameCommitByTagBranchAndHash(t *testing.T) {
	r := newSmallRepo(t)
	f := newFetcher(t)
	for _, tc := range []struct{ ref, want string }{
		{"v1.36.0", r.c2},
		{"v1.37.0", r.c3}, // 注釈付きタグはタグのオブジェクトではなくコミットに解決する。
		{"feature", r.c1},
		{"main", r.c3},
		{r.c2, r.c2},
		{"refs/tags/v1.36.0", r.c2},
	} {
		src, err := f.Resolve(t.Context(), domain.SourceSpec{Location: r.Dir, Ref: tc.ref})
		if err != nil {
			t.Fatalf("Resolve(%q): %v", tc.ref, err)
		}
		if src.Commit != tc.want {
			t.Errorf("Resolve(%q) = %s, want %s", tc.ref, src.Commit, tc.want)
		}
		if src.RemoteURL != "https://github.com/example/small" {
			t.Errorf("Resolve(%q).RemoteURL = %q", tc.ref, src.RemoteURL)
		}
	}
}

// Local は、いまのクローンにあるものだけで答える。取り込んだあとにリモートが進んでも、問い合わせない。
func TestLocalUsesOnlyTheClone(t *testing.T) {
	r := newSmallRepo(t)
	f := newFetcher(t)
	spec := func(ref string) domain.SourceSpec { return domain.SourceSpec{Location: r.Dir, Ref: ref} }
	if _, err := f.Local(t.Context(), spec("v1.36.0")); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Local before the clone = %v, want ErrNotFound", err)
	}
	if _, err := f.Resolve(t.Context(), spec("v1.36.0")); err != nil {
		t.Fatal(err)
	}
	r.Commit("a later change", map[string]string{"cmd/main.go": v1Main})
	r.Git("tag", "v1.38.0")
	for ref, want := range map[string]string{"v1.36.0": r.c2, "v1.37.0": r.c3, "main": r.c3, r.c1: r.c1} {
		if got, err := f.Local(t.Context(), spec(ref)); err != nil || got != (domain.ResolvedSource{Spec: spec(ref), Commit: want}) {
			t.Errorf("Local(%q) = %+v, %v, want %s", ref, got, err, want)
		}
	}
	if _, err := f.Local(t.Context(), spec("v1.38.0")); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Local of a tag that is only on the remote = %v, want ErrNotFound", err)
	}
	if _, err := f.Local(t.Context(), domain.SourceSpec{Location: r.Dir, WorkingTree: true}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Local of a working tree = %v, want ErrInvalidArgument", err)
	}
}

// 取得のためのクローンは、執筆者の git の全体設定に左右されない（docs/decisions/0005 の「決めたこと」の5）。
// ここでは、参照先を存在しない場所に書き換える設定（url.<base>.insteadOf）を global に置いても、取得できることを
// 確かめる。
func TestFetchIgnoresGlobalGitConfig(t *testing.T) {
	r := newSmallRepo(t)
	f := newFetcher(t)
	gitrepotest.UseGlobalConfig(t, "[url \""+filepath.Join(t.TempDir(), "missing")+"\"]\n\tinsteadOf = "+r.Dir+"\n")
	src, err := f.Resolve(t.Context(), domain.SourceSpec{Location: r.Dir, Ref: "v1.36.0"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if src.Commit != r.c2 {
		t.Errorf("Resolve(v1.36.0) = %s, want %s", src.Commit, r.c2)
	}
	if err := f.Fetch(t.Context(), src, t.TempDir()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
}

// 参照先を v1.36.0 と v1.37.0 に変えると、それぞれのコミットの中身が取り出される。
func TestFetchDifferentTagsIntoDifferentDirectories(t *testing.T) {
	r := newSmallRepo(t)
	f := newFetcher(t)
	for ref, want := range map[string]string{"v1.36.0": v2Main, "v1.37.0": v3Main} {
		src, err := f.Resolve(t.Context(), domain.SourceSpec{Location: r.Dir, Ref: ref})
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(t.TempDir(), "source", "kubernetes", src.Commit)
		if err := f.Fetch(t.Context(), src, dest); err != nil {
			t.Fatalf("Fetch(%s): %v", ref, err)
		}
		got, err := os.ReadFile(filepath.Join(dest, "cmd", "main.go"))
		if err != nil || string(got) != want {
			t.Errorf("Fetch(%s): main.go = %q, %v; want %q", ref, got, err, want)
		}
		if _, err := os.Stat(filepath.Join(dest, ".git")); err == nil {
			t.Errorf("Fetch(%s) left a .git directory", ref)
		}
	}
}

// 取り出したあとにリモートが進んでも、同じ src は同じ中身を取り出す。新しい Resolve は新しいコミットになる。
func TestResolveSeesNewCommitsAndFetchKeepsOldOnes(t *testing.T) {
	r := newSmallRepo(t)
	f := newFetcher(t)
	spec := domain.SourceSpec{Location: r.Dir, Ref: "main"}
	old, err := f.Resolve(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	c4 := r.Commit("more", map[string]string{"new.txt": "new\n"})
	next, err := f.Resolve(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if old.Commit != r.c3 || next.Commit != c4 {
		t.Fatalf("commits = %s, %s; want %s, %s", old.Commit, next.Commit, r.c3, c4)
	}
	dest := t.TempDir()
	if err := f.Fetch(t.Context(), old, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "new.txt")); err == nil {
		t.Error("the old commit contains a file added later")
	}
}

func TestFetchKeepsUntrackedFilesAndRestoresTrackedOnes(t *testing.T) {
	r := newSmallRepo(t)
	f := newFetcher(t)
	src, err := f.Resolve(t.Context(), domain.SourceSpec{Location: r.Dir, Ref: "v1.36.0"})
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := f.Fetch(t.Context(), src, dest); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "_output"), []byte("build"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "README.md"), []byte("x"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := f.Fetch(t.Context(), src, dest); err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "_output")); err != nil || string(b) != "build" {
		t.Errorf("untracked file = %q, %v; want it kept", b, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "README.md")); string(b) != "hello\n" {
		t.Errorf("README.md = %q, want it restored", b)
	}
}

// 取り出し先の中のシンボリックリンクを通って、取り出し先の外に書かない。
func TestFetchDoesNotWriteThroughASymbolicLink(t *testing.T) {
	r := newSmallRepo(t)
	f := newFetcher(t)
	src, err := f.Resolve(t.Context(), domain.SourceSpec{Location: r.Dir, Ref: "v1.36.0"})
	if err != nil {
		t.Fatal(err)
	}
	dest, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dest, "cmd")); err != nil {
		t.Fatal(err)
	}
	if err := f.Fetch(t.Context(), src, dest); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("Fetch through a symbolic link: got %v, want ErrInvalidPath", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("Fetch wrote %d entries outside the destination", len(entries))
	}
}

func TestFetchRefusesAWorkingTree(t *testing.T) {
	r := newSmallRepo(t)
	f := newFetcher(t)
	src, err := f.Resolve(t.Context(), domain.SourceSpec{Location: r.Dir, WorkingTree: true})
	if err != nil {
		t.Fatal(err)
	}
	if src.WorkTree == "" || src.Commit != r.c3 || src.Dirty {
		t.Fatalf("working tree resolved as %+v", src)
	}
	if err := f.Fetch(t.Context(), src, t.TempDir()); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Fetch of a working tree: got %v, want ErrInvalidArgument", err)
	}
}

func TestWorkTreeDirtyWhenTrackedFileChanged(t *testing.T) {
	r := newSmallRepo(t)
	if err := os.WriteFile(filepath.Join(r.Dir, "README.md"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := newFetcher(t).Resolve(t.Context(), domain.SourceSpec{Location: r.Dir, WorkingTree: true})
	if err != nil || !src.Dirty {
		t.Errorf("Resolve = %+v, %v; want Dirty", src, err)
	}
}

// 外から渡る参照先と Location は、git のオプションとして解釈されない。
func TestArgumentsThatLookLikeOptionsAreRejected(t *testing.T) {
	r := newSmallRepo(t)
	f := newFetcher(t)
	marker := filepath.Join(t.TempDir(), "marker")
	for _, spec := range []domain.SourceSpec{
		{Location: r.Dir, Ref: "--upload-pack=touch " + marker},
		{Location: r.Dir, Ref: "-h"},
		{Location: "--upload-pack=touch " + marker, Ref: "main"},
		{Location: "-x", WorkingTree: true},
		{Location: r.Dir},
	} {
		if _, err := f.Resolve(t.Context(), spec); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Resolve(%+v): got %v, want ErrInvalidArgument", spec, err)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("an option in a ref or location was run by git")
	}
}

// ext:: など許可しないプロトコルの Location は、コマンドを動かさずに失敗する。
func TestDisallowedProtocolDoesNotRunACommand(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	_, err := newFetcher(t).Resolve(t.Context(), domain.SourceSpec{Location: "ext::sh -c 'touch " + marker + "'", Ref: "main"})
	if err == nil {
		t.Error("Resolve of an ext:: location succeeded")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("an ext:: location ran a command")
	}
}

func TestNewRequiresAnAbsoluteCacheDir(t *testing.T) {
	if _, err := git.New("relative"); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("New(relative) = %v, want ErrInvalidPath", err)
	}
}

// export-ignore と export-subst の属性があっても、取り出したファイルはコミットの中身そのままになる。
func TestFetchIgnoresExportAttributes(t *testing.T) {
	r := gitrepotest.New(t)
	r.Commit("attrs", map[string]string{
		".gitattributes": "ignored.txt export-ignore\nsubst.txt export-subst\n",
		"ignored.txt":    "kept\n",
		"subst.txt":      "$Format:%H$\n",
	})
	f := newFetcher(t)
	src, err := f.Resolve(t.Context(), domain.SourceSpec{Location: r.Dir, Ref: "main"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // 2回目は、すでにあるクローンと取り出し先でも同じ。
		dest := filepath.Join(t.TempDir(), "out")
		if err := f.Fetch(t.Context(), src, dest); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]string{"ignored.txt": "kept\n", "subst.txt": "$Format:%H$\n"} {
			got, err := os.ReadFile(filepath.Join(dest, name))
			if err != nil || string(got) != want {
				t.Errorf("%s = %q, %v; want %q (the content of the commit)", name, got, err, want)
			}
		}
	}
}

// 認証情報を含む Location は、エラーの文面に出ない。
func TestErrorsDoNotContainCredentials(t *testing.T) {
	f := newFetcher(t)
	for _, loc := range []string{
		"file:///nonexistent/repo-for-test", // 失敗する git の出力に URL が入る形
		"https://user:s3cr3t@127.0.0.1:1/o/r.git",
		"ssh://deploy:s3cr3t@127.0.0.1:1/o/r.git",
	} {
		_, err := f.Resolve(t.Context(), domain.SourceSpec{Location: loc, Ref: "main"})
		if err == nil {
			t.Fatalf("Resolve(%q) succeeded", loc)
		}
		if strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("Resolve(%q) error leaks the credential: %v", loc, err)
		}
	}
}

// 存在しないリポジトリは ErrNotFound、到達できないものは ErrNotFound にしない。
func TestMissingRepositoryIsNotFoundButUnreachableIsNot(t *testing.T) {
	f := newFetcher(t)
	_, err := f.Resolve(t.Context(), domain.SourceSpec{Location: filepath.Join(t.TempDir(), "none"), Ref: "main"})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing local repository: got %v, want ErrNotFound", err)
	}
	_, err = f.Resolve(t.Context(), domain.SourceSpec{Location: "https://127.0.0.1:1/o/r.git", Ref: "main"})
	if !errors.Is(err, domain.ErrSourceUnreachable) || errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unreachable repository: got %v, want ErrSourceUnreachable and not ErrNotFound", err)
	}
}

// Tags は、クローンを作らずに、注釈付きのタグも含めて、タグの指すコミットを返す。
func TestTagsListsTheRemoteWithoutAClone(t *testing.T) {
	r := newSmallRepo(t)
	cache := t.TempDir()
	f, err := git.New(cache)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.Tags(t.Context(), r.Dir)
	if want := []domain.SourceTag{{Name: "v1.36.0", Commit: r.c2}, {Name: "v1.37.0", Commit: r.c3}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("Tags = %+v, %v, want %+v", got, err, want)
	}
	if entries, err := os.ReadDir(cache); err != nil || len(entries) != 0 {
		t.Errorf("Tags left %v in the cache (%v), want nothing", entries, err)
	}
	if _, err := f.Tags(t.Context(), filepath.Join(t.TempDir(), "missing")); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Tags of a missing repository = %v, want ErrNotFound", err)
	}
	if _, err := f.Tags(t.Context(), "--upload-pack=x"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Tags of an option = %v, want ErrInvalidArgument", err)
	}
}

// つながっても答えないリモートでも、期限が来たら戻る。
func TestTagsStopsWaitingForASilentRemote(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close() // 受け付けずに閉じるので、つないだ側はそれまで待つ。
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := newFetcher(t).Tags(ctx, "http://"+listener.Addr().String()+"/small")
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Tags = %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("Tags is still waiting 10 seconds after a deadline of 200ms")
	}
}

// 参照先の指すものが手元と同じなら取り込まず、違えば取り込む。取り込んだかは、リモートに足した別のタグがクローンに入ったかで見る。
func TestResolveFetchesOnlyWhenTheRefChanged(t *testing.T) {
	for _, tt := range []struct {
		name, ref string
		change    func(r smallRepo) string // リモートを変え、解決した先のコミットを返す
		fetched   bool
	}{
		{"the same release tag", "v1.36.0", func(r smallRepo) string { return r.c2 }, false},
		{"the same annotated tag by its full name", "refs/tags/v1.37.0", func(r smallRepo) string { return r.c3 }, false},
		{"the same branch", "feature", func(r smallRepo) string { return r.c1 }, false},
		{"a commit in the clone", "", func(r smallRepo) string { return r.c1 }, false},
		{"a moved release tag", "v1.36.0", func(r smallRepo) string { r.Git("tag", "-f", "v1.36.0", r.c1); return r.c1 }, true},
		{"a branch that moved on", "main", func(r smallRepo) string {
			return r.Commit("a later change", map[string]string{"cmd/main.go": v1Main})
		}, true},
		{"a branch with the name of the tag", "v1.36.0", func(r smallRepo) string { r.Git("branch", "v1.36.0", r.c1); return r.c2 }, true},
		{"an expression", "v1.36.0~1", func(r smallRepo) string { return r.c1 }, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newSmallRepo(t)
			f := newFetcher(t)
			spec := domain.SourceSpec{Location: r.Dir, Ref: tt.ref}
			if spec.Ref == "" {
				spec.Ref = r.c1
			}
			if _, err := f.Resolve(t.Context(), spec); err != nil {
				t.Fatal(err)
			}
			r.Git("tag", "marker")
			want := tt.change(r)
			if got, err := f.Resolve(t.Context(), spec); err != nil || got.Commit != want {
				t.Errorf("Resolve = %q, %v, want %q", got.Commit, err, want)
			}
			_, err := f.Local(t.Context(), domain.SourceSpec{Location: r.Dir, Ref: "marker"})
			if fetched := err == nil; fetched != tt.fetched {
				t.Errorf("fetched = %v, want %v", fetched, tt.fetched)
			}
		})
	}
}

// リモートにつながらないとき、動かさない約束のもの（リリースのタグとコミット）は手元のもので解決し、ブランチはエラーにする。
func TestResolveWithoutTheRemote(t *testing.T) {
	r := newSmallRepo(t)
	f := newFetcher(t)
	const unreachable = "http://127.0.0.1:1/small"
	disconnect := gitrepotest.Redirect(t, unreachable, r.Repo)
	spec := func(ref string) domain.SourceSpec { return domain.SourceSpec{Location: unreachable, Ref: ref} }
	for _, ref := range []string{"v1.36.0", "main", r.c1} {
		if _, err := f.Resolve(t.Context(), spec(ref)); err != nil {
			t.Fatal(err)
		}
	}
	disconnect()
	for ref, want := range map[string]string{"v1.36.0": r.c2, "v1.37.0": r.c3, r.c1: r.c1} {
		if got, err := f.Resolve(t.Context(), spec(ref)); err != nil || got.Commit != want {
			t.Errorf("Resolve(%q) = %q, %v, want %q", ref, got.Commit, err, want)
		}
	}
	for _, ref := range []string{"main", "v1.38.0"} {
		if got, err := f.Resolve(t.Context(), spec(ref)); err == nil || errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Resolve(%q) = %q, %v, want an error that is not ErrNotFound", ref, got.Commit, err)
		}
	}
}

// 取り込むときは、動かすコマンドと進み具合が WithOutput の関数に渡る。手元のクローンで足りるときは、git fetch の行は渡らない。
func TestOutputShowsTheFetch(t *testing.T) {
	r := gitrepotest.New(t)
	commit := r.Commit("one", map[string]string{"a.txt": "a\n"})
	var got []domain.CommandOutput
	f, err := git.New(t.TempDir(), git.WithOutput(func(o domain.CommandOutput) { got = append(got, o) }))
	if err != nil {
		t.Fatal(err)
	}
	resolve := func() {
		t.Helper()
		if _, err := f.Resolve(t.Context(), domain.SourceSpec{Location: r.Dir, Ref: commit}); err != nil {
			t.Fatal(err)
		}
	}
	resolve()
	if len(got) == 0 || got[0].Text != "git fetch "+r.Dir {
		t.Fatalf("output = %+v, want the command first", got)
	}
	if !slices.ContainsFunc(got, func(o domain.CommandOutput) bool { return o.Phase == domain.PhasePreparing }) {
		t.Errorf("output = %+v, want the progress of the remote repository", got)
	}
	got = nil
	if resolve(); len(got) != 0 {
		t.Errorf("output of a commit in the clone = %+v, want none", got)
	}
}
