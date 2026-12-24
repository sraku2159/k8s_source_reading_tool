package delve

import (
	"context"
	"net"
	"net/rpc"
	"net/rpc/jsonrpc"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/go-delve/delve/service/rpc2"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// silentStack は、つなぐときには答え、Stacktrace には end が閉じるまで答えない dlv の代わり。
type silentStack struct {
	RPCServer
	asked, end chan struct{}
}

func (f *silentStack) Stacktrace(rpc2.StacktraceIn, *rpc2.StacktraceOut) error {
	close(f.asked)
	<-f.end
	return nil
}

// closingConn は、相手が接続を閉じたら closed を閉じる（dlv が、接続が切れると終わることの代わり）。
type closingConn struct {
	net.Conn
	once   sync.Once
	closed chan struct{}
}

func (c *closingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if err != nil {
		c.once.Do(func() { close(c.closed) })
	}
	return n, err
}

// dlv が答えないと、スタックを読む操作は mu を持ったまま待ち続ける。外す操作は、ctx が終わったら接続を閉じて、それをやめさせる。
func TestDetachInterruptsAnUnansweredStack(t *testing.T) {
	conn, peer := net.Pipe()
	gone := &closingConn{Conn: peer, closed: make(chan struct{})}
	f := &silentStack{asked: make(chan struct{}), end: make(chan struct{})}
	defer close(f.end)
	srv := rpc.NewServer()
	if err := srv.RegisterName("RPCServer", f); err != nil {
		t.Fatal(err)
	}
	go srv.ServeCodec(jsonrpc.NewServerCodec(gone))
	dlv := exec.Command("true")
	if err := dlv.Run(); err != nil {
		t.Fatal(err)
	}
	s := &debugSession{
		srv:     &server{client: rpc2.NewClientFromConn(conn), conn: conn, cmd: dlv, dir: t.TempDir(), exited: gone.closed, output: &tail{max: 16}},
		stopped: make(chan domain.StopEvent),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		refs:    map[domain.ValueRef]valueRef{},
	}
	s.paused.Store(true)
	go func() { // 止まっていて Continue を待つ run の代わり。
		<-s.stop
		close(s.done)
	}()

	read := make(chan error, 1)
	go func() {
		_, _, err := s.Stack(context.Background(), 1, 0)
		read <- err
	}()
	<-f.asked
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	detached := make(chan error, 1)
	go func() { detached <- s.Detach(ctx) }()
	deadline := time.After(detachGrace + 5*time.Second)
	for name, ch := range map[string]chan error{"Stack": read, "Detach": detached} {
		select {
		case err := <-ch:
			if name == "Stack" && err == nil {
				t.Error("Stack succeeded without an answer")
			}
		case <-deadline:
			t.Fatalf("%s did not end after the caller stopped waiting", name)
		}
	}
}
