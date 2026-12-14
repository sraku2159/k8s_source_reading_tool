package agentrpc_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
)

// 通信をはさんでも、偽の実装と同じテストを通る（誤りの種類も戻る）。mTLS は NewServer のテストで確かめているので、
// ここでは TLS なしのサーバーに置く。
func TestSandboxOverConnect(t *testing.T) {
	agenttest.RunSandboxAPI(t, func(t *testing.T) agent.SandboxAPI {
		mux := http.NewServeMux()
		mux.Handle(agentrpc.NewSandboxHandler(agenttest.NewSandboxes()))
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		c, err := agentrpc.NewSandboxClient(agentrpc.ClientConfig{HTTPClient: srv.Client(), BaseURL: srv.URL})
		if err != nil {
			t.Fatalf("NewSandboxClient: %v", err)
		}
		return c
	})
}
