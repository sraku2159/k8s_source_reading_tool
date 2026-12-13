package x509_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agentcredentialissuer/internal/credtest"
	agentx509 "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agentcredentialissuer/x509"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

func TestAgentCredentialIssuer(t *testing.T) {
	contract.RunAgentCredentialIssuer(t, func(t *testing.T) contract.AgentCredentialIssuerFixture {
		return contract.AgentCredentialIssuerFixture{Issuer: agentx509.New(agentx509.Config{}), Definition: credtest.Definition()}
	})
}
