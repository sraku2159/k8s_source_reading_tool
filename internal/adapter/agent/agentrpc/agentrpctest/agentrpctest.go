// Package agentrpctest は、エージェントを Connect と mTLS の向こうに置くテストの道具。バックエンドの側の実装
// （componentruntime/agent、tracer/agent、debugger/agent）の契約テストを、通信越しにも通すために使う。
package agentrpctest

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	agentx509 "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agentcredentialissuer/x509"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Box は、Credentials が証明書を発行する、エージェントの Box の名前。
const Box = "component-0"

// Credentials は、名前が Box の Box と、バックエンドの Box の証明書と鍵を返す。
func Credentials(t testing.TB) (box, backend domain.AgentCredentials) {
	t.Helper()
	def := domain.RuntimeDefinition{
		Name:     "test",
		Topology: domain.Topology{Replicas: map[domain.ComponentName]int{"etcd": 1}},
		Placement: []domain.Box{
			{Name: Box, Kind: domain.BoxContainer, Provider: "containers", Image: "kaidoku-dev:dev", Workloads: []domain.Workload{domain.ComponentWorkload("etcd", 0)}},
			{Name: "backend", Kind: domain.BoxContainer, Provider: "containers", Image: "kaidoku-dev:dev", Workloads: []domain.Workload{{Kind: domain.WorkloadBackend}}},
			{Name: "build", Kind: domain.BoxContainer, Provider: "containers", Image: "kaidoku-dev:dev", Workloads: []domain.Workload{{Kind: domain.WorkloadBuild}}},
		},
		Network:   "test",
		AgentPort: 7070,
		UIPort:    8080,
	}
	creds, err := agentx509.New(agentx509.Config{}).Issue(context.Background(), def)
	if err != nil {
		t.Fatalf("issue credentials: %v", err)
	}
	return creds[Box], creds["backend"]
}

// Config は ServeWith の設定。
type Config struct {
	Server agentrpc.ServerConfig
	// HeartbeatTimeout は agentrpc.ClientConfig.HeartbeatTimeout。
	HeartbeatTimeout time.Duration
}

// Serve は api を mTLS のテストのサーバーで受け付け、Box の名前でつないだクライアントを返す。サーバーはテストの
// 終わりに止める。
func Serve(t testing.TB, api agent.API) *agentrpc.Client {
	t.Helper()
	return ServeWith(t, api, Config{})
}

// ServeWith は Serve と同じことを cfg で行う。
func ServeWith(t testing.TB, api agent.API, cfg Config) *agentrpc.Client {
	t.Helper()
	boxCreds, backendCreds := Credentials(t)
	srv, err := agentrpc.NewServer(api, boxCreds, cfg.Server)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	url := Start(t, srv)
	return Dial(t, url, backendCreds, cfg.HeartbeatTimeout)
}

// Start は srv を localhost の空いたポートで ServeTLS し、その URL を返す。テストの終わりに、開いたストリームも含めて
// すべての接続を閉じる。
func Start(t testing.TB, srv *http.Server) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() {
		_ = srv.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("ServeTLS: %v", err)
		}
	})
	return "https://" + ln.Addr().String()
}

// Dial は、url のエージェントに、backend の証明書で Box の名前を確かめてつなぐクライアントを返す。
func Dial(t testing.TB, url string, backend domain.AgentCredentials, heartbeatTimeout time.Duration) *agentrpc.Client {
	t.Helper()
	cfg := clientConfig(t, url, backend)
	cfg.HeartbeatTimeout = heartbeatTimeout
	c, err := agentrpc.NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

// DialSandbox は、Dial と同じつなぎ方で、url の Box のエージェントの Pod のサンドボックスのクライアントを返す。
func DialSandbox(t testing.TB, url string, backend domain.AgentCredentials) *agentrpc.SandboxClient {
	t.Helper()
	c, err := agentrpc.NewSandboxClient(clientConfig(t, url, backend))
	if err != nil {
		t.Fatalf("NewSandboxClient: %v", err)
	}
	return c
}

// clientConfig は、backend の証明書で Box の名前を確かめて url につなぐ設定を返す。
func clientConfig(t testing.TB, url string, backend domain.AgentCredentials) agentrpc.ClientConfig {
	t.Helper()
	clientTLS, err := agentrpc.ClientTLSConfig(backend, Box)
	if err != nil {
		t.Fatalf("ClientTLSConfig: %v", err)
	}
	transport := &http.Transport{TLSClientConfig: clientTLS, ForceAttemptHTTP2: true}
	t.Cleanup(transport.CloseIdleConnections)
	return agentrpc.ClientConfig{HTTPClient: &http.Client{Transport: transport}, BaseURL: url}
}
