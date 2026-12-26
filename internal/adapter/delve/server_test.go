package delve

import (
	"context"
	"fmt"
	"net"
	"net/rpc"
	"net/rpc/jsonrpc"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-delve/delve/service/api"
	"github.com/go-delve/delve/service/rpc2"
)

// RPCServer は、dlv の JSON-RPC のサーバーのうち、つなぐときに呼ばれるメソッドだけを持つフェイク。
type RPCServer struct{}

func (RPCServer) SetApiVersion(api.SetAPIVersionIn, *api.SetAPIVersionOut) error { return nil }

func (RPCServer) GetVersion(_ api.GetVersionIn, out *api.GetVersionOut) error {
	out.DelveVersion = "fake"
	return nil
}

// Delve v1.5.0 は、同じユーザーの接続を断って待ち受けを続けることがある。つなぎ直して、答えた接続を使う。
func TestConnectRetriesWhenDelveRefuses(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	const refusals = 2
	s := &server{exited: make(chan struct{}), output: &tail{max: 256}}
	fmt.Fprintf(s.output, "%s%s\n", listeningPrefix, l.Addr())
	go func() {
		srv := rpc.NewServer()
		_ = srv.Register(RPCServer{})
		for i := 0; ; i++ {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if i < refusals {
				fmt.Fprintln(s.output, strings.Repeat("x", 256)) // 断ったログで、アドレスの行が出力から消える
				c.Close()
				continue
			}
			go srv.ServeCodec(jsonrpc.NewServerCodec(c))
		}
	}()
	if err := s.connect(t.Context(), listenTCPLocalhost, "", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	defer s.conn.Close()
	if got := s.client.GetVersion().DelveVersion; got != "fake" {
		t.Errorf("the connection answers version %q, want fake", got)
	}
}

// ずっと断られたら、待ち受けを始めなかったときと区別できるエラーを返す。
func TestConnectReportsRefusal(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	s := &server{exited: make(chan struct{}), output: &tail{max: 4096}}
	fmt.Fprintf(s.output, "%s%s\n", listeningPrefix, l.Addr())
	if err := s.connect(t.Context(), listenTCPLocalhost, "", 300*time.Millisecond); !disconnected(err) {
		t.Errorf("connect = %v, want the error of the refused connection", err)
	}
}

// lostHalt は、1回目の Halt を捨てる dlv のフェイク。捨てた Halt の応答は、次の Halt で止まるまで返さない（server.haltUntil）。
type lostHalt struct {
	RPCServer
	halts   atomic.Int32
	stopped chan struct{}
}

func (f *lostHalt) Command(c api.DebuggerCommand, _ *rpc2.CommandOut) error {
	if c.Name == api.Halt && f.halts.Add(1) == 2 {
		close(f.stopped)
	}
	<-f.stopped
	return nil
}

func TestHaltUntilResendsAnUnansweredHalt(t *testing.T) {
	f := &lostHalt{stopped: make(chan struct{})}
	srv := rpc.NewServer()
	if err := srv.RegisterName("RPCServer", f); err != nil {
		t.Fatal(err)
	}
	conn, peer := net.Pipe()
	defer conn.Close()
	go srv.ServeCodec(jsonrpc.NewServerCodec(peer))
	s := &server{client: rpc2.NewClientFromConn(conn), conn: conn}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := s.haltUntil(ctx, nil, f.stopped, nil); err != nil {
		t.Errorf("haltUntil = %v, want the second Halt to stop the target", err)
	}
}
