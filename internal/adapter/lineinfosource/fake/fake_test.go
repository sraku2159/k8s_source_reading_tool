package fake_test

import (
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunLineInfoSource(t, func(t *testing.T) contract.LineInfoSourceFixture {
		src := domain.ResolvedSource{Commit: "c0ffee", RemoteURL: "https://github.com/kubernetes/kubernetes"}
		const file = "pkg/controller/deployment/sync.go"
		s := fake.New()
		s.Set(src.Commit, file, 40, domain.LineInfo{
			PullRequests: []domain.PullRequest{{
				Number: 12345, Title: "Sample change", URL: "https://github.com/kubernetes/kubernetes/pull/12345",
				MergedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
				KEPs:     []domain.KEP{{Number: 1234, Title: "Sample KEP", URL: "https://github.com/kubernetes/enhancements/issues/1234"}},
			}},
			Docs: []domain.DocLink{{Title: "Deployments", URL: "https://kubernetes.io/docs/concepts/workloads/controllers/deployment/"}},
		})
		return contract.LineInfoSourceFixture{Source: s, Resolved: src, File: file, Line: 40, WantPR: 12345}
	})
}
