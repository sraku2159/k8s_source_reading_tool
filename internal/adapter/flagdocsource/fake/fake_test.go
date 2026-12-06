package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdocsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunFlagDocSource(t, func(t *testing.T) contract.FlagDocSourceFixture {
		s := fake.New()
		s.Add("kube-controller-manager",
			domain.FlagDoc{Name: "concurrent-deployment-syncs", Type: "int32", Default: "5", Description: "The number of deployment objects that are allowed to sync concurrently.", Section: "DEPLOYMENT controller"},
			domain.FlagDoc{Name: "leader-elect", Type: "bool", Default: "true", Description: "Start a leader election client and gain leadership before executing the main loop.", Section: "Leader-election"},
		)
		return contract.FlagDocSourceFixture{Source: s, Component: "kube-controller-manager", Resolved: domain.ResolvedSource{Commit: "c0ffee"}}
	})
}
