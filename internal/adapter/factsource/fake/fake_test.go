package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunFactSource(t, func(t *testing.T) contract.FactSourceFixture {
		s := fake.New(domain.FactFlag, domain.FactGo)
		s.Set("kube-apiserver", domain.FactGoVersion, "go1.26.2")
		return contract.FactSourceFixture{
			Source:  s,
			Target:  domain.FactTarget{Component: "kube-apiserver"},
			Present: map[domain.FactKey]string{domain.FactGoVersion: "go1.26.2"},
			Absent:  []domain.FactKey{"flag:--no-such-flag"},
		}
	})
}
