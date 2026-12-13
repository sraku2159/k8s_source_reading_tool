package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agentcredentialissuer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agentcredentialissuer/internal/credtest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

func TestAgentCredentialIssuer(t *testing.T) {
	contract.RunAgentCredentialIssuer(t, func(t *testing.T) contract.AgentCredentialIssuerFixture {
		return contract.AgentCredentialIssuerFixture{Issuer: fake.New(), Definition: credtest.Definition()}
	})
}
