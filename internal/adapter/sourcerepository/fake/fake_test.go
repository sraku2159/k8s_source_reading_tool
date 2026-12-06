package fake_test

import (
	"context"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcerepository/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const location = "https://github.com/kubernetes/kubernetes"

func newRepository() *fake.Repository {
	r := fake.New(location, "https://github.com/kubernetes/kubernetes")
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	r.Commit(domain.Commit{Hash: "1111111111111111111111111111111111111111", Subject: "add main", Time: day(1)},
		map[string]string{"cmd/main.go": "package main\n\nfunc main() {}\n"})
	r.Commit(domain.Commit{Hash: "2222222222222222222222222222222222222222", Subject: "add readme", Time: day(2)},
		map[string]string{"cmd/main.go": "package main\n\nfunc main() {}\n", "README.md": "hello\n"})
	r.Commit(domain.Commit{Hash: "3333333333333333333333333333333333333333", Subject: "change main", Time: day(3)},
		map[string]string{"cmd/main.go": "package main\n\nfunc main() { run() }\n", "README.md": "hello\n"},
		"v1.36.0")
	return r
}

func TestContract(t *testing.T) {
	contract.RunSourceRepository(t, func(t *testing.T) contract.SourceRepositoryFixture {
		r := newRepository()
		workTree := t.TempDir()
		if err := r.CheckoutWorkTree(workTree, "v1.36.0"); err != nil {
			t.Fatalf("CheckoutWorkTree: %v", err)
		}
		return contract.SourceRepositoryFixture{
			Repository:   r,
			Spec:         domain.SourceSpec{Location: location, Ref: "v1.36.0"},
			MissingSpec:  domain.SourceSpec{Location: location, Ref: "v0.0.0-missing"},
			File:         "cmd/main.go",
			Line:         3,
			MissingFile:  "cmd/missing.go",
			WorkTreeSpec: domain.SourceSpec{Location: workTree, WorkingTree: true},
		}
	})
}

func TestLineHistoryListsOnlyCommitsThatChangedTheLine(t *testing.T) {
	r := newRepository()
	ctx := context.Background()
	src, err := r.Resolve(ctx, domain.SourceSpec{Location: location, Ref: "v1.36.0"})
	if err != nil {
		t.Fatal(err)
	}
	commits, err := r.LineHistory(ctx, src, "cmd/main.go", 3)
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
