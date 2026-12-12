//go:build integration

// このテストは、本物の GitHub の GraphQL の API に問い合わせる。通常の go test（mise run test）では動かない。
//
// 動かし方（ネットワークと GitHub のトークンが要る。公開のリポジトリを読むだけなので、権限は読み取りだけでよい）:
//
//	KAIDOKU_GITHUB_TOKEN=<トークン> \
//	KAIDOKU_GITHUB_LINE=<owner>/<repo>@<コミットの完全なハッシュ>:<パス>:<行> \
//	KAIDOKU_GITHUB_WANT_PR=<その行を最後に変更した PR の番号> \
//	  go test -tags integration -count=1 -v ./internal/adapter/lineinfosource/github/
//
// 行と PR は、GitHub の blame の画面（https://github.com/<owner>/<repo>/blame/<コミット>/<パス>）で、その行の
// コミットから PR をたどって選ぶ。トークンか行がなければ skip する。トークンはテストの出力に出さない。
package github_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/github"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

type liveLine struct {
	src  domain.ResolvedSource
	path string
	line int
	pr   int
}

func liveFixture(t *testing.T) (*github.Source, liveLine) {
	t.Helper()
	token := os.Getenv("KAIDOKU_GITHUB_TOKEN")
	spec := os.Getenv("KAIDOKU_GITHUB_LINE")
	if token == "" || spec == "" {
		t.Skip("KAIDOKU_GITHUB_TOKEN or KAIDOKU_GITHUB_LINE is not set")
	}
	repo, rest, ok1 := strings.Cut(spec, "@")
	commit, rest, ok2 := strings.Cut(rest, ":")
	i := strings.LastIndex(rest, ":")
	if !ok1 || !ok2 || i < 0 {
		t.Fatalf("KAIDOKU_GITHUB_LINE %q is not <owner>/<repo>@<commit>:<path>:<line>", spec)
	}
	line, err := strconv.Atoi(rest[i+1:])
	if err != nil {
		t.Fatalf("KAIDOKU_GITHUB_LINE: line: %v", err)
	}
	pr, err := strconv.Atoi(os.Getenv("KAIDOKU_GITHUB_WANT_PR"))
	if err != nil {
		t.Fatalf("KAIDOKU_GITHUB_WANT_PR: %v", err)
	}
	s, err := github.New(github.Config{Token: token})
	if err != nil {
		t.Fatal(err)
	}
	return s, liveLine{
		src:  domain.ResolvedSource{Commit: commit, RemoteURL: "https://github.com/" + repo},
		path: rest[:i], line: line, pr: pr,
	}
}

func TestLiveContract(t *testing.T) {
	contract.RunLineInfoSource(t, func(t *testing.T) contract.LineInfoSourceFixture {
		s, l := liveFixture(t)
		return contract.LineInfoSourceFixture{Source: s, Resolved: l.src, File: l.path, Line: l.line, WantPR: l.pr}
	})
}

// 存在しないファイルと、ファイルの末尾より後の行は domain.ErrNotFound になる。
func TestLiveNotFound(t *testing.T) {
	s, l := liveFixture(t)
	ctx := context.Background()
	if _, err := s.ForLine(ctx, l.src, "kaidoku/no/such/file.go", 1); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing file: err = %v, want domain.ErrNotFound", err)
	}
	if _, err := s.ForLine(ctx, l.src, l.path, 1<<20); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("line past the end: err = %v, want domain.ErrNotFound", err)
	}
}
