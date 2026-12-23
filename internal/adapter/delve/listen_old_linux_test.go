//go:build delve_old && linux

package delve_test

import (
	"bytes"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
)

const otherUser = 65534 // nobody

// dialAs は、ファイルシステムの UID を uid にしたスレッドから addr につなぐ。ソケットの持ち主は、作ったスレッドの
// ファイルシステムの UID になる。スレッドは使い回さない（LockOSThread のまま終わると、Go が捨てる）。
func dialAs(uid int, addr string) (net.Conn, error) {
	type result struct {
		conn net.Conn
		err  error
	}
	ch := make(chan result)
	go func() {
		runtime.LockOSThread()
		_ = unix.Setfsuid(uid)
		conn, err := net.Dial("tcp", addr)
		ch <- result{conn, err}
	}()
	r := <-ch
	return r.conn, r.err
}

// askVersion は、conn で dlv のバージョンを尋ね、答えの最初の部分を返す。
func askVersion(t *testing.T, conn net.Conn) (string, error) {
	t.Helper()
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte(`{"method":"RPCServer.GetVersion","params":[{}],"id":1}` + "\n")); err != nil {
		return "", err
	}
	b := make([]byte, 512)
	n, err := conn.Read(b)
	return string(b[:n]), err
}

// TCP で待ち受ける dlv は、127.0.0.1 だけで待ち受け、ほかのユーザーの接続を切り、同じユーザーの接続には答える。
func TestTCPListenIsLimitedToThisUser(t *testing.T) {
	args, tcp := delve.ServerArgs(testDelveVersion)
	if !tcp {
		return // Unix ドメインソケットで待ち受けるバージョン
	}
	if os.Getuid() != 0 {
		t.Skip("needs root to connect as another user")
	}
	tg := startTarget(t)
	cmd := exec.Command(dlvPath(t), append([]string{"attach", strconv.Itoa(tg.process.PID), "--headless", "--api-version=2"}, args...)...)
	var out lockedBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	var addr string
	for deadline := time.Now().Add(20 * time.Second); addr == ""; time.Sleep(20 * time.Millisecond) {
		addr = delve.ListenAddress(testDelveVersion, out.String())
		if time.Now().After(deadline) {
			t.Fatalf("dlv did not report its address: %s", out.String())
		}
	}
	if ap := netip.MustParseAddrPort(addr); ap.Addr().String() != "127.0.0.1" {
		t.Fatalf("dlv listens on %s, want 127.0.0.1", addr)
	}

	conn, err := dialAs(otherUser, addr)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := askVersion(t, conn); err == nil || got != "" {
		t.Errorf("another user got %q, %v; want the connection closed", got, err)
	}
	conn, err = net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := askVersion(t, conn); err != nil || !strings.Contains(got, "DelveVersion") {
		t.Errorf("this user got %q, %v; want the version", got, err)
	}
}

// lockedBuffer は、書き込みと読み出しを別の goroutine から行えるバッファ。
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
