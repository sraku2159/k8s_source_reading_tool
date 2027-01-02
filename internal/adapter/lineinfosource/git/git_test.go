package git_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	gitlineinfo "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	remote = "https://github.com/kubernetes/kubernetes"
	file   = "pkg/controller/sync.go"
)

// repo は、テストのために作る git のリポジトリ。コミットの日時は1つずつ1日進める。
type repo struct {
	t    *testing.T
	dir  string
	tick int
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	r := &repo{t: t, dir: t.TempDir()}
	r.git("init", "--quiet", "--initial-branch=main")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	date := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, r.tick).Format(time.RFC3339)
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=c", "GIT_COMMITTER_EMAIL=c@example.com",
		"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// write は file を lines の中身にして、メッセージ message でコミットする。
func (r *repo) commit(message string, lines ...string) {
	r.t.Helper()
	r.tick++
	p := filepath.Join(r.dir, file)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", file)
	r.git("commit", "--quiet", "-m", message)
}

// merge は、ブランチ branch を PR #n として、GitHub のマージコミットの形で main に入れる。
func (r *repo) merge(branch string, n int, title string) {
	r.t.Helper()
	r.tick++
	r.git("checkout", "--quiet", "main")
	r.git("merge", "--quiet", "--no-ff", branch, "-m", fmt.Sprintf("Merge pull request #%d from someone/%s\n\n%s", n, branch, title))
}

func (r *repo) head() string { return r.git("rev-parse", "HEAD") }

func day(n int) time.Time { return time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n) }

// standardRepo は、3行目（"target"）を次の順で変えたリポジトリ。
//
//	PR #10（マージコミット、ブランチの中で2回変更）→ 直接のコミット（PR なし）→ 上に1行足す PR #11（3行目は動くだけ）
//	→ squash の PR #12 → PR #13（マージコミット）
//
// 最後の 4 行目が "target"（3行目から1行下に動いた）。返すのは、各 PR を入れたコミットの日の番号。
func standardRepo(t *testing.T) (*repo, map[int]int) {
	r := newRepo(t)
	days := map[int]int{}
	r.commit("Initial import", "package sync", "", "target v0", "end")

	r.git("checkout", "--quiet", "-b", "feat10")
	r.commit("wip", "package sync", "", "target v1", "end")
	r.commit("address review", "package sync", "", "target v2", "end")
	r.merge("feat10", 10, "Change the target line")
	days[10] = r.tick

	r.git("checkout", "--quiet", "main")
	r.commit("Direct fix without a PR", "package sync", "", "target v3", "end")

	r.git("checkout", "--quiet", "-b", "feat11")
	r.commit("Add a header", "// header", "package sync", "", "target v3", "end")
	r.merge("feat11", 11, "Add a header")
	days[11] = r.tick

	r.commit("Rename the target (#12)", "// header", "package sync", "", "target v4", "end")
	days[12] = r.tick

	r.git("checkout", "--quiet", "-b", "feat13")
	r.commit("final", "// header", "package sync", "", "target v5", "end")
	r.merge("feat13", 13, "Finish the target")
	days[13] = r.tick
	return r, days
}

func newSource(t *testing.T, details gitlineinfo.Details) *gitlineinfo.Source {
	t.Helper()
	s, err := gitlineinfo.New(gitlineinfo.Config{CacheDir: t.TempDir(), Details: details})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func workTree(r *repo) domain.ResolvedSource {
	return domain.ResolvedSource{
		Spec:   domain.SourceSpec{Location: r.dir, WorkingTree: true},
		Commit: r.head(), RemoteURL: remote, WorkTree: r.dir,
	}
}

// 契約テスト: 最後に変えた PR（#13）だけでなく、さかのぼった最初の PR（#10）も返す。
func TestContract(t *testing.T) {
	contract.RunLineInfoSource(t, func(t *testing.T) contract.LineInfoSourceFixture {
		r, _ := standardRepo(t)
		return contract.LineInfoSourceFixture{Source: newSource(t, nil), Resolved: workTree(r), File: file, Line: 4, WantPR: 10}
	})
}

// 行の履歴は、行を変えた PR を新しいものから返す。行が動いただけの PR（#11）と PR を通らないコミットは入れず、
// マージコミットの本文の題名、squash の題名、マージした日時（コミットの日時）、GitHub の PR の URL を返す。
func TestForLineHistory(t *testing.T) {
	r, days := standardRepo(t)
	info, err := newSource(t, nil).ForLine(context.Background(), workTree(r), "./"+file, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.PullRequest{
		{Number: 13, Title: "Finish the target", URL: remote + "/pull/13", MergedAt: day(days[13])},
		{Number: 12, Title: "Rename the target", URL: remote + "/pull/12", MergedAt: day(days[12])},
		{Number: 10, Title: "Change the target line", URL: remote + "/pull/10", MergedAt: day(days[10])},
	}
	if !reflect.DeepEqual(info.PullRequests, want) {
		t.Errorf("PullRequests =\n%+v\nwant\n%+v", info.PullRequests, want)
	}
	// 1行目（PR #11 が足した行）の履歴は #11 だけ。
	info, err = newSource(t, nil).ForLine(context.Background(), workTree(r), file, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.PullRequests) != 1 || info.PullRequests[0].Number != 11 {
		t.Errorf("line 1: PullRequests = %+v, want only #11", info.PullRequests)
	}
}

// 作業ツリーでない参照先は、取得の実装が CacheDir に作った bare のクローンを読む。リモートの URL が ssh の形でも、
// PR の URL は https にする。過去のコミットを指せば、そのときまでの履歴になる。
func TestForLineReadsTheCacheClone(t *testing.T) {
	r, _ := standardRepo(t)
	older := r.git("rev-parse", "HEAD^1") // PR #13 を入れる前
	cache := t.TempDir()
	location := "https://example.com/kubernetes/kubernetes.git"
	clone := gitrepo.CachePath(cache, location)
	if out, err := exec.Command("git", "clone", "--quiet", "--bare", r.dir, clone).CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v\n%s", err, out)
	}
	s, err := gitlineinfo.New(gitlineinfo.Config{CacheDir: cache})
	if err != nil {
		t.Fatal(err)
	}
	src := domain.ResolvedSource{Spec: domain.SourceSpec{Location: location, Ref: "main"}, Commit: older, RemoteURL: "git@github.com:kubernetes/kubernetes.git"}
	info, err := s.ForLine(context.Background(), src, file, 4)
	if err != nil {
		t.Fatal(err)
	}
	var got []int
	for _, pr := range info.PullRequests {
		got = append(got, pr.Number)
		if !strings.HasPrefix(pr.URL, remote+"/pull/") {
			t.Errorf("PR URL %q", pr.URL)
		}
	}
	if !reflect.DeepEqual(got, []int{12, 10}) {
		t.Errorf("PRs at the older commit = %v, want [12 10]", got)
	}
}

// fakeDetails は Details のフェイク。
type fakeDetails struct {
	prs     map[int]domain.PullRequest
	err     error
	remote  string
	numbers []int
}

func (f *fakeDetails) PullRequests(_ context.Context, remote string, numbers []int) (map[int]domain.PullRequest, error) {
	f.remote, f.numbers = remote, numbers
	return f.prs, f.err
}

// Details があれば、履歴の PR の番号をまとめて渡し、返った題名、URL、日時、KEP で埋める。表にない PR は git の
// 情報のまま残す。並びは git の履歴のまま。
func TestForLineAddsDetails(t *testing.T) {
	r, days := standardRepo(t)
	kep := domain.KEP{Number: 3017, Title: "PDB policy", URL: "https://github.com/kubernetes/enhancements/issues/3017"}
	merged := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	d := &fakeDetails{prs: map[int]domain.PullRequest{
		13: {Number: 13, Title: "Finish the target (from GitHub)", URL: remote + "/pull/13", MergedAt: merged, KEPs: []domain.KEP{kep}},
	}}
	info, err := newSource(t, d).ForLine(context.Background(), workTree(r), file, 4)
	if err != nil {
		t.Fatal(err)
	}
	if d.remote != remote || !reflect.DeepEqual(d.numbers, []int{13, 12, 10}) {
		t.Errorf("Details got remote %q, numbers %v", d.remote, d.numbers)
	}
	want := []domain.PullRequest{
		{Number: 13, Title: "Finish the target (from GitHub)", URL: remote + "/pull/13", MergedAt: merged, KEPs: []domain.KEP{kep}},
		{Number: 12, Title: "Rename the target", URL: remote + "/pull/12", MergedAt: day(days[12])},
		{Number: 10, Title: "Change the target line", URL: remote + "/pull/10", MergedAt: day(days[10])},
	}
	if !reflect.DeepEqual(info.PullRequests, want) {
		t.Errorf("PullRequests =\n%+v\nwant\n%+v", info.PullRequests, want)
	}
	if info.KEPsSkipped {
		t.Error("KEPsSkipped is true though the details were read")
	}
}

// Details がなければ KEP を調べていないので、KEP のない PR と見分けられるように KEPsSkipped で知らせる。
func TestForLineTellsTheKEPsWereNotLookedUp(t *testing.T) {
	r, _ := standardRepo(t)
	info, err := newSource(t, nil).ForLine(context.Background(), workTree(r), file, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.PullRequests) == 0 || !info.KEPsSkipped {
		t.Errorf("PullRequests = %+v, KEPsSkipped = %v, want pull requests and true", info.PullRequests, info.KEPsSkipped)
	}
}

// Details の失敗は黙って捨てず、エラーにする。
func TestForLineDetailsError(t *testing.T) {
	r, _ := standardRepo(t)
	boom := errors.New("boom")
	_, err := newSource(t, &fakeDetails{err: boom}).ForLine(context.Background(), workTree(r), file, 4)
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom", err)
	}
}

// 履歴に PR がなければ Details を呼ばない。
func TestForLineWithoutPRs(t *testing.T) {
	r := newRepo(t)
	r.commit("Initial import", "package sync")
	d := &fakeDetails{}
	info, err := newSource(t, d).ForLine(context.Background(), workTree(r), file, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.PullRequests) != 0 || d.numbers != nil {
		t.Errorf("PullRequests = %+v, Details called with %v", info.PullRequests, d.numbers)
	}
}

// 返す PR は新しいものから MaxPullRequests 件まで。
func TestForLineLimit(t *testing.T) {
	r := newRepo(t)
	for i := 1; i <= gitlineinfo.MaxPullRequests+3; i++ {
		r.commit("Change "+strconv.Itoa(i)+" (#"+strconv.Itoa(i)+")", "line "+strconv.Itoa(i))
	}
	info, err := newSource(t, nil).ForLine(context.Background(), workTree(r), file, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.PullRequests) != gitlineinfo.MaxPullRequests {
		t.Fatalf("got %d PRs, want %d", len(info.PullRequests), gitlineinfo.MaxPullRequests)
	}
	if first := info.PullRequests[0].Number; first != gitlineinfo.MaxPullRequests+3 {
		t.Errorf("newest PR = #%d", first)
	}
}

func TestForLineErrors(t *testing.T) {
	r, _ := standardRepo(t)
	s := newSource(t, nil)
	ctx := context.Background()
	src := workTree(r)
	cases := []struct {
		name string
		src  domain.ResolvedSource
		path string
		line int
		want error
	}{
		{"line 0", src, file, 0, domain.ErrInvalidArgument},
		{"short commit", domain.ResolvedSource{Commit: src.Commit[:12], RemoteURL: remote, WorkTree: r.dir}, file, 1, domain.ErrInvalidArgument},
		{"not GitHub", domain.ResolvedSource{Commit: src.Commit, RemoteURL: "https://gitlab.com/a/b", WorkTree: r.dir}, file, 1, domain.ErrInvalidArgument},
		{"local remote", domain.ResolvedSource{Commit: src.Commit, RemoteURL: r.dir, WorkTree: r.dir}, file, 1, domain.ErrInvalidArgument},
		{"missing file", src, "pkg/none.go", 1, domain.ErrNotFound},
		{"past the end", src, file, 100, domain.ErrNotFound},
		{"unknown commit", domain.ResolvedSource{Commit: strings.Repeat("ab", 20), RemoteURL: remote, WorkTree: r.dir}, file, 1, domain.ErrNotFound},
		{"no clone", domain.ResolvedSource{Spec: domain.SourceSpec{Location: "https://github.com/a/b"}, Commit: src.Commit, RemoteURL: remote}, file, 1, domain.ErrNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := s.ForLine(ctx, c.src, c.path, c.line); !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestNewRejectsRelativeCacheDir(t *testing.T) {
	if _, err := gitlineinfo.New(gitlineinfo.Config{CacheDir: "repositories"}); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("err = %v, want ErrInvalidPath", err)
	}
}

func TestParseMessage(t *testing.T) {
	cases := []struct {
		message string
		number  int
		title   string
		ok      bool
	}{
		{"Merge pull request #12345 from someone/branch\n\nAdd the policy\n\nmore text", 12345, "Add the policy", true},
		{"Merge pull request #7 from someone/branch\n", 7, "", true},
		{"Merge pull request #7 from someone/branch\n\n  \n  Title after blanks  ", 7, "Title after blanks", true},
		{"Rename the target (#12)\n\nbody (#99)", 12, "Rename the target", true},
		{"Merge branch 'master' into feature", 0, "", false},
		{"Fix the bug", 0, "", false},
		{"Refer to #12 in the text", 0, "", false},
		{"Merge pull request #0 from a/b", 0, "", false},
		{"Merge pull request #12 from a/b and more", 0, "", false},
		{"", 0, "", false},
	}
	for _, c := range cases {
		n, title, ok := gitlineinfo.ParseMessage(c.message)
		if n != c.number || title != c.title || ok != c.ok {
			t.Errorf("ParseMessage(%q) = %d, %q, %v; want %d, %q, %v", c.message, n, title, ok, c.number, c.title, c.ok)
		}
	}
}

// 起動に使うバージョンだけを取り込んだクローンでは、足りない履歴を返さずに、まだそろっていないことを知らせる。
func TestForLineBeforeTheHistoryIsDownloaded(t *testing.T) {
	r, _ := standardRepo(t)
	cacheDir, location := t.TempDir(), "file://"+r.dir
	dir := gitrepo.CachePath(cacheDir, location)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := gitrepo.InitBare(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	s, err := gitlineinfo.New(gitlineinfo.Config{CacheDir: cacheDir})
	if err != nil {
		t.Fatal(err)
	}
	src := domain.ResolvedSource{Spec: domain.SourceSpec{Location: location}, Commit: r.head(), RemoteURL: remote}
	quiet := func(domain.CommandOutput) {}
	for _, c := range []struct {
		depth   int
		wantErr error
		want    int
	}{{1, domain.ErrHistoryIncomplete, 0}, {gitrepo.AllHistory, nil, 3}} {
		if err := gitrepo.FetchDepth(t.Context(), dir, location, c.depth, quiet, "+refs/heads/main:refs/heads/main"); err != nil {
			t.Fatal(err)
		}
		info, err := s.ForLine(t.Context(), src, file, 4)
		if !errors.Is(err, c.wantErr) || len(info.PullRequests) != c.want {
			t.Errorf("with depth %d: %+v, %v; want %d PRs and %v", c.depth, info.PullRequests, err, c.want, c.wantErr)
		}
	}
}
