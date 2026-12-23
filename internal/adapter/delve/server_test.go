package delve

import (
	"fmt"
	"net"
	"net/rpc"
	"net/rpc/jsonrpc"
	"strings"
	"testing"
	"time"

	"github.com/go-delve/delve/service/api"
)

// RPCServer は、dlv の JSON-RPC のサーバーのうち、つなぐときに呼ばれるメソッドだけを持つ偽物。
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
				fmt.Fprintln(s.output, strings.Repeat("x", 256)) // 断ったログで、番地の行が出力から消える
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

// ずっと断られたら、待ち受けを始めなかったときと区別できる誤りを返す。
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
