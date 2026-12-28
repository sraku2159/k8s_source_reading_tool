package agentrpc_test

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// serve は、フェイクの Tracer をアタッチできるエージェントを、boxCreds の mTLS のサーバーで受け付け、その URL を返す。
func serve(t *testing.T, boxCreds domain.AgentCredentials, cfg agentrpc.ServerConfig) string {
	t.Helper()
	a, _ := agenttest.Start(t, tracerfake.New(agenttest.Process), nil)
	srv, err := agentrpc.NewServer(a, boxCreds, cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return agentrpctest.Start(t, srv)
}

func clientWith(t *testing.T, url string, tlsConfig *tls.Config) *agentrpc.Client {
	t.Helper()
	transport := &http.Transport{TLSClientConfig: tlsConfig, ForceAttemptHTTP2: true}
	t.Cleanup(transport.CloseIdleConnections)
	c, err := agentrpc.NewClient(agentrpc.ClientConfig{HTTPClient: &http.Client{Transport: transport}, BaseURL: url})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

// エージェントは、同じ認証局が発行したバックエンドの証明書を持つ相手だけを受け付け、バックエンドはつなぎ先の Box の
// 名前を確かめる。
func TestMutualTLS(t *testing.T) {
	ctx := t.Context()
	boxCreds, backendCreds := agentrpctest.Credentials(t)
	_, otherBackend := agentrpctest.Credentials(t) // 別の認証局
	good, err := agentrpc.ClientTLSConfig(backendCreds, agentrpctest.Box)
	if err != nil {
		t.Fatalf("ClientTLSConfig: %v", err)
	}
	boxCert, err := tls.X509KeyPair(boxCreds.Cert, boxCreds.Key)
	if err != nil {
		t.Fatal(err)
	}
	noCert := good.Clone()
	noCert.Certificates = nil
	serverCertAsClient := good.Clone()
	serverCertAsClient.Certificates = []tls.Certificate{boxCert}
	wrongBox, err := agentrpc.ClientTLSConfig(backendCreds, "other-box")
	if err != nil {
		t.Fatal(err)
	}
	foreignCA, err := agentrpc.ClientTLSConfig(otherBackend, agentrpctest.Box)
	if err != nil {
		t.Fatal(err)
	}
	// 認証局はこちらのものを信じるが、クライアントの証明書は別の認証局のもの。
	foreignClient := good.Clone()
	foreignClient.Certificates = foreignCA.Certificates

	url := serve(t, boxCreds, agentrpc.ServerConfig{})
	tests := []struct {
		name string
		tls  *tls.Config
		ok   bool
	}{
		{"backend", good, true},
		{"no client certificate", noCert, false},
		{"a box's server certificate as the client", serverCertAsClient, false},
		{"another box name", wrongBox, false},
		{"a client certificate from another CA", foreignClient, false},
		{"a server from another CA", foreignCA, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := clientWith(t, url, tt.tls).State(ctx, agenttest.Component)
			if tt.ok && err != nil {
				t.Errorf("State: %v, want it to succeed", err)
			}
			if !tt.ok && err == nil {
				t.Error("State succeeded, want the connection refused")
			}
		})
	}
}

func TestClientTLSConfigNeedsTheBackendClientCertificate(t *testing.T) {
	boxCreds, backendCreds := agentrpctest.Credentials(t)
	if _, err := agentrpc.ClientTLSConfig(boxCreds, agentrpctest.Box); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("credentials without a client certificate: got %v, want ErrInvalidArgument", err)
	}
	if _, err := agentrpc.ClientTLSConfig(backendCreds, ""); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("no box name: got %v, want ErrInvalidArgument", err)
	}
}

// ストリームを始められないとき（知らない ID）は、チャネルではなくエラーを返す。
func TestStreamStartErrors(t *testing.T) {
	c := agentrpctest.Serve(t, mustAgent(t))
	if _, err := c.TraceEvents(t.Context(), "unknown"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("TraceEvents of an unknown ID: got %v, want ErrNotFound", err)
	}
	if _, err := c.Stopped(t.Context(), "unknown"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Stopped of an unknown ID: got %v, want ErrNotFound", err)
	}
}

// エージェントにつながらないときは domain.ErrAgentUnreachable を包んだエラーを返す。
func TestUnreachableAgent(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // 待ち受けを閉じ、つなぐと断られる URL にする。
	c, err := agentrpc.NewClient(agentrpc.ClientConfig{HTTPClient: http.DefaultClient, BaseURL: url})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, err := c.AttachTrace(t.Context(), agenttest.Process); !errors.Is(err, domain.ErrAgentUnreachable) {
		t.Errorf("AttachTrace: got %v, want ErrAgentUnreachable", err)
	}
}

// 空のメッセージが来るあいだはストリームを保ち、来なくなったら閉じる（読み手はもう一度求める）。
func TestHeartbeat(t *testing.T) {
	const timeout = 300 * time.Millisecond
	tests := []struct {
		name      string
		heartbeat time.Duration
		closes    bool
	}{
		{"heartbeats keep the stream", 50 * time.Millisecond, false},
		{"silence closes the stream", time.Hour, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context() // 終わったらストリームを閉じる
			c := agentrpctest.ServeWith(t, mustAgent(t), agentrpctest.Config{
				Server:           agentrpc.ServerConfig{Heartbeat: tt.heartbeat},
				HeartbeatTimeout: timeout,
			})
			id, err := c.AttachTrace(ctx, agenttest.Process)
			if err != nil {
				t.Fatalf("AttachTrace: %v", err)
			}
			events, err := c.TraceEvents(ctx, id)
			if err != nil {
				t.Fatalf("TraceEvents: %v", err)
			}
			select {
			case _, ok := <-events.C:
				if ok {
					t.Fatal("got an event, want none")
				}
				if !tt.closes {
					t.Error("the stream closed while heartbeats came")
				}
			case <-time.After(4 * timeout):
				if tt.closes {
					t.Error("the stream stayed open without heartbeats")
				}
			}
		})
	}
}

func mustAgent(t *testing.T) *agent.Agent {
	t.Helper()
	a, _ := agenttest.Start(t, tracerfake.New(agenttest.Process), nil)
	return a
}
