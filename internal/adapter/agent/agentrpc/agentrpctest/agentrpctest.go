// Package agentrpctest は、エージェントを Connect と mTLS の向こうに置くテストの道具。バックエンドの側の実装
// （componentruntime/agent、tracer/agent、debugger/agent）の契約テストを、通信越しにも通すために使う。
package agentrpctest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	agentx509 "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agentcredentialissuer/x509"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Box は、Credentials が証明書を発行する、エージェントの箱の名前。
const Box = "component-0"

// Credentials は、Box の箱と、バックエンドの箱の証明書と鍵を返す。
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
	serverTLS, err := agentrpc.ServerTLSConfig(boxCreds)
	if err != nil {
		t.Fatalf("ServerTLSConfig: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle(agentrpc.NewHandler(api, cfg.Server))
	srv := httptest.NewUnstartedServer(mux)
	srv.EnableHTTP2 = true
	srv.TLS = serverTLS
	srv.StartTLS()
	t.Cleanup(srv.Close)
	// 後に登録したものが先に走る。テストが閉じ忘れた流れがあっても、Close が待ち続けないように先に切る。
	t.Cleanup(srv.CloseClientConnections)
	return Dial(t, srv.URL, backendCreds, cfg.HeartbeatTimeout)
}

// Dial は、url のエージェントに、backend の証明書で Box の名前を確かめてつなぐクライアントを返す。
func Dial(t testing.TB, url string, backend domain.AgentCredentials, heartbeatTimeout time.Duration) *agentrpc.Client {
	t.Helper()
	clientTLS, err := agentrpc.ClientTLSConfig(backend, Box)
	if err != nil {
		t.Fatalf("ClientTLSConfig: %v", err)
	}
	transport := &http.Transport{TLSClientConfig: clientTLS, ForceAttemptHTTP2: true}
	t.Cleanup(transport.CloseIdleConnections)
	c, err := agentrpc.NewClient(agentrpc.ClientConfig{
		HTTPClient:       &http.Client{Transport: transport},
		BaseURL:          url,
		HeartbeatTimeout: heartbeatTimeout,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}
