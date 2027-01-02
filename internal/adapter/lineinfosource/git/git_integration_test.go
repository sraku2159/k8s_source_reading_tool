//go:build integration

// このテストは、手元にある本物のリポジトリのクローン（Kubernetes など）の履歴を読む。通常の go test（mise run test）
// では動かない。KAIDOKU_GITHUB_TOKEN があれば、GitHub の GraphQL の API で KEP も引く（ネットワークが要る）。
//
// 動かし方（クローンは全履歴が要る。--depth を付けた浅いクローンでは、さかのぼれる範囲が切れる）:
//
//	git clone https://github.com/kubernetes/kubernetes /path/to/kubernetes
//	KAIDOKU_GIT_REPO=/path/to/kubernetes \
//	KAIDOKU_GIT_LINE=<owner>/<repo>@<コミットの完全なハッシュ>:<パス>:<行> \
//	KAIDOKU_GIT_WANT_PR=<その行を変えた PR のうち、最後のものより前の番号> \
//	[KAIDOKU_GITHUB_TOKEN=<トークン>] \
//	  go test -tags integration -count=1 -v ./internal/adapter/lineinfosource/git/
//
// 行と PR は `git log --first-parent -L<行>,<行>:<パス> <コミット>` の出力から選ぶ。設定がなければ skip する。
// トークンはテストの出力に出さない。
package git_test

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	gitlineinfo "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/github"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func liveFixture(t *testing.T) contract.LineInfoSourceFixture {
	t.Helper()
	dir, spec := os.Getenv("KAIDOKU_GIT_REPO"), os.Getenv("KAIDOKU_GIT_LINE")
	if dir == "" || spec == "" {
		t.Skip("KAIDOKU_GIT_REPO or KAIDOKU_GIT_LINE is not set")
	}
	repo, rest, ok1 := strings.Cut(spec, "@")
	commit, rest, ok2 := strings.Cut(rest, ":")
	i := strings.LastIndex(rest, ":")
	if !ok1 || !ok2 || i < 0 {
		t.Fatalf("KAIDOKU_GIT_LINE %q is not <owner>/<repo>@<commit>:<path>:<line>", spec)
	}
	line, err := strconv.Atoi(rest[i+1:])
	if err != nil {
		t.Fatalf("KAIDOKU_GIT_LINE: line: %v", err)
	}
	pr, err := strconv.Atoi(os.Getenv("KAIDOKU_GIT_WANT_PR"))
	if err != nil {
		t.Fatalf("KAIDOKU_GIT_WANT_PR: %v", err)
	}
	cfg := gitlineinfo.Config{CacheDir: t.TempDir()}
	if token := os.Getenv("KAIDOKU_GITHUB_TOKEN"); token != "" {
		d, err := github.New(github.Config{Token: token})
		if err != nil {
			t.Fatal(err)
		}
		cfg.Details = func() (gitlineinfo.Details, error) { return d, nil }
	}
	s, err := gitlineinfo.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	src := domain.ResolvedSource{
		Spec:   domain.SourceSpec{Location: dir, WorkingTree: true},
		Commit: commit, RemoteURL: "https://github.com/" + repo, WorkTree: dir,
	}
	return contract.LineInfoSourceFixture{Source: s, Resolved: src, File: rest[:i], Line: line, WantPR: pr}
}

func TestLiveContract(t *testing.T) {
	contract.RunLineInfoSource(t, liveFixture)
}

// 本物の履歴でも、PR は新しいものから並び、番号が重ならない。
func TestLiveHistory(t *testing.T) {
	f := liveFixture(t)
	info, err := f.Source.ForLine(context.Background(), f.Resolved, f.File, f.Line)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int]bool{}
	for i, pr := range info.PullRequests {
		t.Logf("#%d %s (%s) KEPs=%v", pr.Number, pr.Title, pr.MergedAt.Format("2006-01-02"), pr.KEPs)
		if seen[pr.Number] {
			t.Errorf("PR #%d appears twice", pr.Number)
		}
		seen[pr.Number] = true
		if i > 0 && pr.MergedAt.After(info.PullRequests[i-1].MergedAt) {
			t.Errorf("PR #%d is newer than the one before it", pr.Number)
		}
	}
}
