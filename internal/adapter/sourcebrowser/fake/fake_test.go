package fake_test

import (
	"context"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	fetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const location = "https://github.com/kubernetes/kubernetes"

// newBrowser は、3つのコミットを持つフェイクのリポジトリと、それを読む Browser と、v1.36.0 を解決したものを返す。
func newBrowser(t *testing.T) (fake.Browser, domain.ResolvedSource) {
	t.Helper()
	r := fetcherfake.New(location, "https://github.com/kubernetes/kubernetes")
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	r.Commit(domain.Commit{Hash: "1111111111111111111111111111111111111111", Subject: "add main", Time: day(1)},
		map[string]string{"cmd/main.go": "package main\n\nfunc main() {}\n"})
	r.Commit(domain.Commit{Hash: "2222222222222222222222222222222222222222", Subject: "add readme", Time: day(2)},
		map[string]string{"cmd/main.go": "package main\n\nfunc main() {}\n", "README.md": "hello\n"})
	r.Commit(domain.Commit{Hash: "3333333333333333333333333333333333333333", Subject: "change main", Time: day(3)},
		map[string]string{"cmd/main.go": "package main\n\nfunc main() { run() }\n", "README.md": "hello\n"},
		"v1.36.0")
	src, err := r.Resolve(context.Background(), domain.SourceSpec{Location: location, Ref: "v1.36.0"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	return fake.New(r), src
}

func TestContract(t *testing.T) {
	contract.RunSourceBrowser(t, func(t *testing.T) contract.SourceBrowserFixture {
		b, src := newBrowser(t)
		return contract.SourceBrowserFixture{
			Browser:     b,
			Source:      src,
			File:        "cmd/main.go",
			Content:     []byte("package main\n\nfunc main() { run() }\n"),
			Line:        3,
			MissingFile: "cmd/missing.go",
		}
	})
}

func TestLineHistoryListsOnlyCommitsThatChangedTheLine(t *testing.T) {
	b, src := newBrowser(t)
	commits, err := b.LineHistory(context.Background(), src, "cmd/main.go", 3)
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for _, c := range commits {
		subjects = append(subjects, c.Subject)
	}
	if len(subjects) != 2 || subjects[0] != "change main" || subjects[1] != "add main" {
		t.Errorf("LineHistory subjects = %v, want [change main add main]", subjects)
	}
}
