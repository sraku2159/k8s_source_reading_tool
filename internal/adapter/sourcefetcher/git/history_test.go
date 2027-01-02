package git_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepotest"
	browser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// laterFixture は、残りの履歴をあとから取り込む Fetcher と、本物の git のサーバー。
type laterFixture struct {
	t        *testing.T
	repo     smallRepo
	server   *gitrepotest.Server
	cacheDir string
	// operation は、進行中の操作。閉じると、残りの履歴の取り込みが始まる。
	operation chan struct{}
	reports   chan domain.HistoryDownload
	output    []string
}

func newLaterFixture(t *testing.T) *laterFixture {
	r := newSmallRepo(t)
	return &laterFixture{t: t, repo: r, server: gitrepotest.Serve(t, r.Repo), cacheDir: t.TempDir(), operation: make(chan struct{}), reports: make(chan domain.HistoryDownload, 1000)}
}

// fetcher は、同じ cacheDir を使う新しい Fetcher を返す（プロセスを起動し直したとき）。
func (x *laterFixture) fetcher() *git.Fetcher {
	x.t.Helper()
	f, err := git.New(x.cacheDir, git.WithOutput(func(o domain.CommandOutput) { x.output = append(x.output, o.Text) }), git.WithLaterHistory(git.LaterHistory{
		Wait: func(ctx context.Context) error {
			select {
			case <-x.operation:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		Report: func(d domain.HistoryDownload) { x.reports <- d },
	}))
	if err != nil {
		x.t.Fatal(err)
	}
	git.SetFirstRetry(f, 10*time.Millisecond)
	x.t.Cleanup(func() { _ = f.Close() })
	return f
}

func (x *laterFixture) spec(ref string) domain.SourceSpec {
	return domain.SourceSpec{Location: x.server.URL, Ref: ref}
}

func (x *laterFixture) resolve(f *git.Fetcher, ref, want string) domain.ResolvedSource {
	x.t.Helper()
	src, err := f.Resolve(x.t.Context(), x.spec(ref))
	if err != nil {
		x.t.Fatalf("Resolve(%q): %v", ref, err)
	}
	if src.Commit != want {
		x.t.Errorf("Resolve(%q) = %s, want %s", ref, src.Commit, want)
	}
	return src
}

// until は、状態が state になるまで待つ。
func (x *laterFixture) until(state domain.HistoryDownloadState) domain.HistoryDownload {
	x.t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		select {
		case d := <-x.reports:
			if d.State == state {
				return d
			}
		case <-timeout:
			x.t.Fatalf("no state %q", state)
		}
	}
}

// history は、src の cmd/main.go の3行目を変更したコミットの題名を読む。
func (x *laterFixture) history(src domain.ResolvedSource) ([]string, error) {
	x.t.Helper()
	b, err := browser.New(x.cacheDir)
	if err != nil {
		x.t.Fatal(err)
	}
	commits, err := b.LineHistory(x.t.Context(), src, "cmd/main.go", 3)
	var subjects []string
	for _, c := range commits {
		subjects = append(subjects, c.Subject)
	}
	return subjects, err
}

func (x *laterFixture) wantFullHistory(src domain.ResolvedSource) {
	x.t.Helper()
	want := []string{"change main again", "change main", "add main"}
	if got, err := x.history(src); err != nil || !slices.Equal(got, want) {
		x.t.Errorf("history = %q, %v; want %q", got, err, want)
	}
}

func (x *laterFixture) wantNoHistoryYet(src domain.ResolvedSource) {
	x.t.Helper()
	if got, err := x.history(src); !errors.Is(err, domain.ErrHistoryIncomplete) {
		x.t.Errorf("history before the rest is downloaded = %q, %v; want ErrHistoryIncomplete", got, err)
	}
}

func TestContractWithLaterHistory(t *testing.T) {
	contract.RunSourceFetcher(t, func(t *testing.T) contract.SourceFetcherFixture {
		x := newLaterFixture(t)
		work := gitrepotest.New(t)
		work.Commit("init", map[string]string{"a.txt": "a\n"})
		return contract.SourceFetcherFixture{
			Fetcher:      x.fetcher(),
			Spec:         x.spec("v1.36.0"),
			MissingSpec:  x.spec("v0.0.0-missing"),
			File:         "cmd/main.go",
			Content:      []byte(v2Main),
			WorkTreeSpec: domain.SourceSpec{Location: work.Dir, WorkingTree: true},
		}
	})
}

// 初めて使うリポジトリでは、参照先のコミットだけを取り込む。操作が終わると、残りの履歴、ブランチ、タグを取り込む。
func TestResolveTakesTheVersionFirstAndTheRestLater(t *testing.T) {
	x := newLaterFixture(t)
	f := x.fetcher()
	src := x.resolve(f, "v1.37.0", x.repo.c3)
	x.wantNoHistoryYet(src)
	if _, err := f.Local(t.Context(), x.spec("v1.36.0")); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Local of another version = %v, want ErrNotFound because it is not downloaded yet", err)
	}
	// 同じバージョンをもう一度使っても、取り込みは増えない。
	x.resolve(f, "v1.37.0", x.repo.c3)
	if n := len(slices.DeleteFunc(slices.Clone(x.output), func(l string) bool { return !strings.HasPrefix(l, "git fetch") })); n != 1 {
		t.Errorf("output = %q, want one git fetch", x.output)
	}

	close(x.operation)
	if d := x.until(domain.HistoryDownloading); d.Location != x.server.URL {
		t.Errorf("download = %+v, want the one of %s", d, x.server.URL)
	}
	x.until(domain.HistoryStopped)
	x.wantFullHistory(src)
	for ref, want := range map[string]string{"v1.36.0": x.repo.c2, "feature": x.repo.c1, "main": x.repo.c3} {
		if got, err := f.Local(t.Context(), x.spec(ref)); err != nil || got.Commit != want {
			t.Errorf("Local(%q) = %+v, %v; want %s", ref, got, err, want)
		}
	}
}

// どの書き方の参照先も、すべての履歴を先に取り込むときと同じコミットに解決する。
func TestResolveEveryKindOfRefBeforeTheHistory(t *testing.T) {
	for _, old := range []bool{false, true} {
		x := newLaterFixture(t)
		if old {
			x.server.Set(gitrepotest.OldProtocol)
		}
		for ref, want := range map[string]string{
			"v1.36.0": x.repo.c2, "v1.37.0": x.repo.c3, "feature": x.repo.c1, "main": x.repo.c3, x.repo.c2: x.repo.c2,
			"refs/tags/v1.36.0": x.repo.c2, "v1.36.0~1": x.repo.c1, x.repo.c2[:10]: x.repo.c2,
		} {
			x.cacheDir = t.TempDir()
			x.resolve(x.fetcher(), ref, want)
		}
		x.cacheDir = t.TempDir()
		if _, err := x.fetcher().Resolve(t.Context(), x.spec("v1.99.0")); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Resolve of a missing version = %v, want ErrNotFound", err)
		}
	}
}

// 残りの履歴の途中で別のバージョンを使うときは、途中の取り込みを止めて、そのバージョンを先に取り込む。残りは、そのあとで取り込み直す。
func TestResolveAnotherVersionInTheMiddleOfTheHistory(t *testing.T) {
	x := newLaterFixture(t)
	f := x.fetcher()
	first := x.resolve(f, "v1.36.0", x.repo.c2)
	x.server.Set(gitrepotest.Holding)
	close(x.operation)
	x.wantNoHistoryYet(first)
	for x.until(domain.HistoryDownloading).Output == nil { // 途中まで受信するのを待つ
	}
	second := x.resolve(f, "v1.37.0", x.repo.c3)
	x.until(domain.HistoryStopped) // 途中で止めたもの
	x.until(domain.HistoryStopped)
	x.wantFullHistory(second)
	if got, err := x.history(first); err != nil || !slices.Equal(got, []string{"change main", "add main"}) {
		t.Errorf("history of the first version = %q, %v", got, err)
	}
}

// 残りの履歴の取り込みに失敗したら、理由を知らせて繰り返す。そのあいだも、取り込んだバージョンは使える。
func TestHistoryIsRetriedAfterAFailure(t *testing.T) {
	x := newLaterFixture(t)
	f := x.fetcher()
	src := x.resolve(f, "v1.37.0", x.repo.c3)
	x.server.Set(gitrepotest.Refusing)
	close(x.operation)
	if d := x.until(domain.HistoryRetrying); !strings.Contains(d.Error, "503") || d.RetryAt.IsZero() {
		t.Errorf("after the failure: %+v, want the reason and the time of the retry", d)
	}
	x.resolve(f, "v1.37.0", x.repo.c3)
	x.wantNoHistoryYet(src)
	if _, err := f.Resolve(t.Context(), x.spec("v1.36.0")); !errors.Is(err, domain.ErrSourceUnreachable) {
		t.Errorf("Resolve of another version without the server = %v, want ErrSourceUnreachable", err)
	}
	x.server.Set(gitrepotest.Serving)
	x.until(domain.HistoryStopped) // 別のバージョンの Resolve が止めたもの
	x.until(domain.HistoryStopped)
	x.wantFullHistory(src)
	x.resolve(f, "v1.36.0", x.repo.c2)
}

// 途中で止めたあとに起動し直しても、強制終了で shallow.lock と書きかけの pack が残っていても、続けて使える。
func TestHistoryContinuesAfterARestart(t *testing.T) {
	for _, killed := range []bool{false, true} {
		x := newLaterFixture(t)
		before := x.fetcher()
		src := x.resolve(before, "v1.37.0", x.repo.c3)
		x.server.Set(gitrepotest.Holding)
		close(x.operation)
		for x.until(domain.HistoryDownloading).Output == nil {
		}
		if err := before.Close(); err != nil {
			t.Fatal(err)
		}
		x.until(domain.HistoryStopped)
		dir := gitrepo.CachePath(x.cacheDir, x.server.URL)
		if left, _ := filepath.Glob(filepath.Join(dir, "objects", "pack", "tmp_*")); len(left) > 0 {
			t.Errorf("Close left %q", left)
		}
		lock := filepath.Join(dir, "shallow.lock")
		if _, err := os.Stat(lock); err == nil {
			t.Error("Close left shallow.lock")
		}
		if killed {
			for _, name := range []string{lock, filepath.Join(dir, "objects", "pack", "tmp_pack_killed")} {
				if err := os.WriteFile(name, nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}

		after := x.fetcher()
		x.wantNoHistoryYet(src)
		x.resolve(after, "v1.37.0", x.repo.c3)
		if err := after.ContinueHistory(x.server.URL); err != nil {
			t.Fatal(err)
		}
		x.until(domain.HistoryStopped)
		x.wantFullHistory(src)
		if err := after.ContinueHistory(x.server.URL); err != nil {
			t.Fatal(err)
		}
		select {
		case d := <-x.reports:
			t.Errorf("ContinueHistory of a complete clone started %+v", d)
		default:
		}
	}
}

// 最初の取り込みが途中で終わったクローンは、空のまま残る。次も、参照先のコミットだけを取り込む。
func TestResolveAfterTheFirstDownloadFailed(t *testing.T) {
	x := newLaterFixture(t)
	dir := gitrepo.CachePath(x.cacheDir, x.server.URL)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := gitrepo.InitBare(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	x.wantNoHistoryYet(x.resolve(x.fetcher(), "v1.37.0", x.repo.c3))
}

// 前からある、履歴がそろったクローンでは、前と同じように、増えた分だけを取り込む。
func TestResolveWithACompleteClone(t *testing.T) {
	x := newLaterFixture(t)
	full, err := git.New(x.cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := full.Resolve(t.Context(), x.spec("v1.36.0")); err != nil {
		t.Fatal(err)
	}
	c4 := x.repo.Commit("change main once more", map[string]string{"cmd/main.go": "package main\n\nfunc main() { run(); stop(); exit() }\n"})
	x.repo.Git("tag", "v1.38.0")
	src := x.resolve(x.fetcher(), "v1.38.0", c4)
	if got, err := x.history(src); err != nil || len(got) != 4 {
		t.Errorf("history = %q, %v; want 4 commits", got, err)
	}
	select {
	case d := <-x.reports:
		t.Errorf("a download of the history started: %+v", d)
	default:
	}
}
