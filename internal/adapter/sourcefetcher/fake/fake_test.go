package fake_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	location = "https://github.com/kubernetes/kubernetes"
	mainGo   = "package main\n\nfunc main() { run() }\n"
)

func newRepository() *fake.Repository {
	r := fake.New(location, "https://github.com/kubernetes/kubernetes")
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	r.Commit(domain.Commit{Hash: "1111111111111111111111111111111111111111", Subject: "add main", Time: day(1)},
		map[string]string{"cmd/main.go": "package main\n\nfunc main() {}\n"})
	r.Commit(domain.Commit{Hash: "3333333333333333333333333333333333333333", Subject: "change main", Time: day(3)},
		map[string]string{"cmd/main.go": mainGo, "README.md": "hello\n"},
		"v1.36.0")
	return r
}

func TestContract(t *testing.T) {
	contract.RunSourceFetcher(t, func(t *testing.T) contract.SourceFetcherFixture {
		r := newRepository()
		workTree := t.TempDir()
		if err := r.CheckoutWorkTree(workTree, "v1.36.0"); err != nil {
			t.Fatalf("CheckoutWorkTree: %v", err)
		}
		return contract.SourceFetcherFixture{
			Fetcher:      r,
			Spec:         domain.SourceSpec{Location: location, Ref: "v1.36.0"},
			MissingSpec:  domain.SourceSpec{Location: location, Ref: "v0.0.0-missing"},
			File:         "cmd/main.go",
			Content:      []byte(mainGo),
			WorkTreeSpec: domain.SourceSpec{Location: workTree, WorkingTree: true},
		}
	})
}

func TestHistoryReturnsCommitsUpToTheGivenOne(t *testing.T) {
	r := newRepository()
	history, err := r.History("3333333333333333333333333333333333333333")
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for _, s := range history {
		subjects = append(subjects, s.Commit.Subject)
	}
	if !slices.Equal(subjects, []string{"add main", "change main"}) {
		t.Errorf("History subjects = %v, want [add main change main]", subjects)
	}
	// 返した中身を書き換えても、リポジトリは変わらない。
	history[1].Files["cmd/main.go"] = "changed"
	again, err := r.History("3333333333333333333333333333333333333333")
	if err != nil {
		t.Fatal(err)
	}
	if again[1].Files["cmd/main.go"] != mainGo {
		t.Error("changing the returned files changed the repository")
	}
	if _, err := r.History("4444444444444444444444444444444444444444"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("History of an unknown commit: got %v, want domain.ErrNotFound", err)
	}
}
