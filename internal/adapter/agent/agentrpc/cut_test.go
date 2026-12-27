package agentrpc_test

import (
	"context"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// proxy は、クライアントとエージェントのあいだの TCP の中継。cut で、つないでいる接続をすべて切る（新しい接続は受け付ける）。
type proxy struct {
	addr string

	mu    sync.Mutex
	conns []net.Conn
}

func startProxy(t *testing.T, to string) *proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{addr: ln.Addr().String()}
	t.Cleanup(func() {
		_ = ln.Close()
		p.cut()
	})
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", to)
			if err != nil {
				_ = client.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, client, server)
			p.mu.Unlock()
			for _, c := range [][2]net.Conn{{client, server}, {server, client}} {
				go func() {
					_, _ = io.Copy(c[0], c[1])
					_ = c[0].Close()
				}()
			}
		}
	}()
	return p
}

func (p *proxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
}

// restartedBox は、初めのストリームのあとは、アタッチを知らない（通信が切れたあいだに起動し直した）エージェント。
type restartedBox struct{ endedBox }

func (b *restartedBox) TraceEvents(context.Context, agent.TraceID) (agent.Feed[domain.TracerEvent], error) {
	if b.asked.Add(1) > 1 {
		return agent.Feed[domain.TracerEvent]{}, domain.ErrNotFound
	}
	return agent.Feed[domain.TracerEvent]{C: b.traces}, nil
}

// イベントが続くあいだに本物の接続が切れると、エージェントが送ってまだ届いていなかったイベントが失われる。つなぎ直せても、エージェントが
// アタッチを忘れていても、抜けたことを1回だけ知らせる。
func TestCutConnectionTellsThatEventsMayBeLost(t *testing.T) {
	// 合わせて 8 MB ほど。HTTP/2 と TCP が読み手の先まで受け取れる量より大きいので、切るときには必ず送る途中になる。
	const total, size = 4000, 2 << 10
	e := domain.TracedEvent(domain.Event{Probe: "p", Component: "etcd", Function: "f", Time: time.Now(), Stack: []domain.Frame{{Function: strings.Repeat("f", size)}}})
	items := make([]domain.TracerEvent, total)
	for i := range items {
		items[i] = e
	}
	tests := []struct {
		name string
		box  func() agent.API
	}{
		{"reconnected", func() agent.API { return &endedBox{traces: ended(items...)} }},
		{"the agent restarted", func() agent.API { return &restartedBox{endedBox{traces: ended(items...)}} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			boxCreds, backend := agentrpctest.Credentials(t)
			srv, err := agentrpc.NewServer(tt.box(), boxCreds, agentrpc.ServerConfig{})
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(agentrpctest.Start(t, srv))
			if err != nil {
				t.Fatal(err)
			}
			p := startProxy(t, u.Host)
			c := agentrpctest.Dial(t, "https://"+p.addr, backend, 0)
			s, err := agent.OpenStream(t.Context(), agent.Attachment[domain.TracerEvent]{
				Open:   func(ctx context.Context) (agent.Feed[domain.TracerEvent], error) { return c.TraceEvents(ctx, "id") },
				Detach: func(context.Context) error { return nil },
				Buffer: 64,
				Lost:   func() domain.TracerEvent { return domain.TracerLost(domain.LostUncounted("etcd", time.Now())) },
			})
			if err != nil {
				t.Fatal(err)
			}
			got, lost := 0, 0
			for e := range s.Events() {
				if e.Lost != nil {
					lost++
					continue
				}
				if got++; got == 100 {
					time.Sleep(50 * time.Millisecond) // 読み手が遅れているあいだに、エージェントが先まで送る。
					p.cut()
				}
			}
			if got == total {
				t.Fatalf("all %d events arrived; the cut lost nothing, so this test shows nothing", total)
			}
			if lost != 1 {
				t.Errorf("%d of %d events arrived with %d notices, want 1 notice", got, total, lost)
			}
		})
	}
}
