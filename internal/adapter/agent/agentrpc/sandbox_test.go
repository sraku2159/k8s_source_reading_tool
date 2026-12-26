package agentrpc_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
)

// 通信をはさんでも、フェイク実装と同じテストを通る（エラーの種類も戻る）。mTLS は NewServer のテストで確かめているので、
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

// NewServer は、Sandboxes を渡したときだけ、同じ mTLS で Pod のサンドボックスを受け付ける。
func TestServerServesSandboxesOnlyWhenGiven(t *testing.T) {
	ctx := t.Context()
	boxCreds, backendCreds := agentrpctest.Credentials(t)
	spec := agent.SandboxSpec{UID: "u1", Namespace: "default", Name: "web-1"}

	with := agentrpctest.DialSandbox(t, serve(t, boxCreds, agentrpc.ServerConfig{Sandboxes: agenttest.NewSandboxes()}), backendCreds)
	if _, err := with.CreateSandbox(ctx, spec); err != nil {
		t.Fatalf("CreateSandbox: %v", err)
	}

	without := agentrpctest.DialSandbox(t, serve(t, boxCreds, agentrpc.ServerConfig{}), backendCreds)
	_, err := without.CreateSandbox(ctx, spec)
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Errorf("CreateSandbox without Sandboxes: got %v, want CodeUnimplemented", err)
	}
}
