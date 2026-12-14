package agenttest_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
)

func TestSandboxes(t *testing.T) {
	agenttest.RunSandboxAPI(t, func(*testing.T) agent.SandboxAPI { return agenttest.NewSandboxes() })
}
