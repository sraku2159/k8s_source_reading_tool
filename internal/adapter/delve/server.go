package delve

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io"
	"net"
	"net/rpc"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-delve/delve/service/api"
	"github.com/go-delve/delve/service/rpc2"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Launcher は、Delve の版を受け取り、その版の dlv を動かすコマンドのうち dlv の引数より前を返す。
type Launcher func(version string) []string

// MiseLauncher は、mise の go バックエンドで入れた版の dlv を動かす（docs/decisions/0005 の「決めたこと」の2）。
// mise exec は、版が入っていなければ入れてから動かす（https://mise.jdx.dev/cli/exec.html）。
func MiseLauncher(version string) []string {
	return []string{"mise", "exec", "go:github.com/go-delve/delve/cmd/dlv@" + version, "--", "dlv"}
}

// Config は Delve の起動の設定。ゼロ値の項目には既定値を使う。
type Config struct {
	// Launcher の既定は MiseLauncher。テストは、手元の dlv のパスを返す関数を渡す。
	Launcher Launcher
	// SocketParent は、ソケットを置くディレクトリを作る場所。既定は os.TempDir()。
	// Unix ドメインソケットのパスは 108 バイトほどまでなので、短いパスにする。
	SocketParent string
	// StartTimeout は、dlv が待ち受けを始めるまで待つ時間。既定は 2 分（mise exec が初めて版を入れる時間を見込む）。
	StartTimeout time.Duration
	// EventBuffer は、Tracer の1つの取り付けで溜めるイベントの数。既定は 4096。
	// 溢れた分は捨て、その数を domain.TracerEvent の Lost で知らせる。
	EventBuffer int
	// Binaries は、Debugger が対象のバイナリから番地を引くときの読み方。nil なら組み込みの読み方。
	Binaries binfo.Opener
}

func (c Config) withDefaults() Config {
	if c.Launcher == nil {
		c.Launcher = MiseLauncher
	}
	if c.SocketParent == "" {
		c.SocketParent = os.TempDir()
	}
	if c.StartTimeout <= 0 {
		c.StartTimeout = 2 * time.Minute
	}
	if c.EventBuffer <= 0 {
		c.EventBuffer = defaultEventBuffer
	}
	return c
}

// server は、1つのプロセスに取り付けた dlv のヘッドレスサーバーと、そこへの1本の接続。
// Tracer と Debugger が共有する。
//
// dlv は、権限 700 のディレクトリの下の Unix ドメインソケットで待ち受け（docs/decisions/0005 の「決めたこと」の6。
// それができない古い dlv は 127.0.0.1 の TCP。listen.go）、--accept-multiclient を付けない。こうすると dlv は最初の1本の接続だけを受け付け、その接続が切れたら
// 対象を止めずに取り外して終わる（attach で取り付けた対象は kill しない）。このプロセスが落ちても対象は動き続ける。
type server struct {
	client *rpc2.RPCClient
	conn   net.Conn
	cmd    *exec.Cmd
	dir    string
	info   *buildinfo.BuildInfo
	// exited は dlv が終わると閉じる。
	exited chan struct{}
	output *tail

	closeOnce sync.Once
	closeErr  error
}

// startServer は p に dlv を取り付け、接続する。
func startServer(ctx context.Context, cfg Config, p domain.Process) (*server, error) {
	if p.PID <= 0 {
		return nil, fmt.Errorf("delve: pid %d: %w", p.PID, domain.ErrInvalidArgument)
	}
	if err := syscall.Kill(p.PID, 0); errors.Is(err, syscall.ESRCH) {
		return nil, fmt.Errorf("delve: process %d (%s): %w", p.PID, p.Component, domain.ErrNotFound)
	}
	info, err := readBuildInfo(p.PID, p.BinaryPath)
	if err != nil {
		return nil, fmt.Errorf("delve: read the Go version of process %d: %w", p.PID, err)
	}
	s, err := launch(ctx, cfg, info, "attach", strconv.Itoa(p.PID))
	if err != nil {
		return nil, fmt.Errorf("delve: process %d: %w", p.PID, err)
	}
	return s, nil
}

// launch は、info の Go の版に合う dlv を、dlv の引数 args（attach や core とその対象）とヘッドレスの設定で動かし、
// 接続する。誤りには「delve:」を付けない（呼び出し元が対象を添えて付ける）。
func launch(ctx context.Context, cfg Config, info *buildinfo.BuildInfo, args ...string) (*server, error) {
	cfg = cfg.withDefaults()
	delve, err := delveFor(info.GoVersion)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(cfg.SocketParent, "kaidoku-dlv-")
	if err != nil {
		return nil, err
	}
	// MkdirTemp は 0700 で作るが、umask などに頼らないよう明示する。
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	sock := filepath.Join(dir, "dlv.sock")
	argv := slices.Concat(cfg.Launcher(delve.Version), args, []string{"--headless", "--api-version=2"}, delve.Listen.args(sock))
	s := &server{dir: dir, info: info, exited: make(chan struct{}), output: &tail{max: 4096}}
	s.cmd = exec.Command(argv[0], argv[1:]...)
	s.cmd.Stdout, s.cmd.Stderr = s.output, s.output
	// 端末の Ctrl-C などが dlv に直接届かないようにし、取り外しはこちらの Detach で行う。
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := s.cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("start %s: %w", strings.Join(argv, " "), err)
	}
	go func() {
		_ = s.cmd.Wait()
		close(s.exited)
	}()
	conn, err := s.dial(ctx, delve.Listen, sock, cfg.StartTimeout)
	if err != nil {
		s.kill()
		return nil, fmt.Errorf("%s with Delve %s: %w (dlv output: %s)", args[0], delve.Version, err, s.output)
	}
	s.conn = conn
	s.client = rpc2.NewClientFromConn(conn)
	return s, nil
}

// dial は、dlv が待ち受けを始めるまで接続を試す。最初に成功した接続をそのまま使う
// （--accept-multiclient なしの dlv は、最初の接続が切れると終わるため）。
func (s *server) dial(ctx context.Context, listen listenKind, sock string, timeout time.Duration) (net.Conn, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if network, addr, ok := listen.address(sock, s.output.text()); ok {
			if conn, err := net.Dial(network, addr); err == nil {
				return conn, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, errors.New("dlv did not start listening in time")
		case <-s.exited:
			return nil, errors.New("dlv exited")
		case <-tick.C:
		}
	}
}

// close は、対象を動かしたまま取り外し、dlv の終わりを待ってソケットのディレクトリを消す。
// Delve の Detach はブレークポイントをすべて外してから取り外す。ctx が終わっても dlv が終わらなければ、
// 接続を閉じ（dlv は取り外して終わる）、それでも終わらなければ dlv を kill する。2回目以降は1回目の結果を返す。
func (s *server) close(ctx context.Context) error {
	s.closeOnce.Do(func() {
		done := make(chan error, 1)
		go func() { done <- s.client.Detach(false) }()
		select {
		case s.closeErr = <-done:
		case <-ctx.Done():
			s.closeErr = ctx.Err()
		case <-s.exited:
		}
		_ = s.conn.Close()
		select {
		case <-s.exited:
			if disconnected(s.closeErr) && s.cmd.ProcessState.Success() {
				s.closeErr = nil
			}
		case <-time.After(10 * time.Second):
			s.kill()
		}
		if err := os.RemoveAll(s.dir); err != nil && s.closeErr == nil {
			s.closeErr = err
		}
		if s.closeErr != nil {
			s.closeErr = fmt.Errorf("delve: detach: %w (dlv output: %s)", s.closeErr, s.output)
		}
	})
	return s.closeErr
}

// disconnected は、err が、答えが返る前に接続が切れたことを表すかを返す。Delve v1.5.0 は、Detach の答えを返す前に
// DisconnectChan を閉じて終わり始めるので、取り外せていても答えが届かないことがある
// （https://github.com/go-delve/delve/blob/v1.5.0/service/rpc2/server.go#L57-L64）。取り外しに失敗した答えも同じように
// 失われうるが、v1.5.0 は終了コードでも区別しないので、分けられない。v1.7.3 以降は答えを送ってから終わる。
func disconnected(err error) bool {
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, rpc.ErrShutdown) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// kill は dlv を止めて、ソケットのディレクトリを消す。取り付けが済んでいない、または取り外しが進まないときだけ使う。
// mise exec が dlv を子として動かしても残らないよう、プロセスグループごと止める。
func (s *server) kill() {
	_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
	<-s.exited
	_ = os.RemoveAll(s.dir)
}

// sourceTree は、デバッグ情報のパスとリポジトリからの相対パスの対応を返す（sourcepath.NewTree）。
// main.main が見つからなければ、パスを直さないゼロ値を返す。
func (s *server) sourceTree() sourcepath.Tree {
	locs, _, err := s.client.FindLocation(api.EvalScope{GoroutineID: -1}, "main.main", false, nil)
	if err != nil || len(locs) == 0 {
		return sourcepath.Tree{}
	}
	return sourcepath.NewTree(locs[0].File, s.info)
}

// functionName は、リポジトリでの関数の名前 name を、対象のデバッグ情報での名前に直す。Kubernetes の v1.24 以前などの GOPATH の
// 形のビルドでは、vendor の下のパッケージの関数の名前に <vendor のある所>/vendor/ が付く（docs/decisions/0035 の「依存の
// パッケージの、バイナリの中の名前とパス」）。1つに決まらなければ name のまま返し、置くときの dlv の誤りに任せる。
// 対象が止まっているあいだに呼ぶ。
func (s *server) functionName(name string) string {
	fns, err := s.client.ListFunctions("(^|/vendor/)"+regexp.QuoteMeta(name)+"$", 0)
	if err != nil || len(fns) != 1 {
		return name
	}
	return fns[0]
}

// resume は対象を動かし、止まるか終わるまで待って、そのときの状態を返す。
func (s *server) resume() (*api.DebuggerState, error) {
	var out rpc2.CommandOut
	if err := s.client.CallAPI("Command", &api.DebuggerCommand{Name: api.Continue}, &out); err != nil {
		return nil, err
	}
	return &out.State, nil
}

// haltUntil は、a か b が閉じるまで Halt を送り、resume を戻させる。Halt は対象が止まるまで戻らない。
// Halt が resume の合間に届くと Delve は次の resume の始めにそれを捨てるので、効くまで送り直す。
// 効かずに止まった resume は、呼んだ側がそのまま resume し直す。
// skip が true を返すあいだは送らない。Debugger はブレークポイントで止めているあいだ Halt を送らない。
// Linux の Delve の Halt は対象に SIGTRAP を送る（pkg/proc/native/proc_linux.go の requestManualStop）ので、止まっている対象に送ると
// SIGTRAP が残り、次の resume を待たずに取り外すと対象に届いて落とすため。
func (s *server) haltUntil(ctx context.Context, skip func() bool, a, b <-chan struct{}) error {
	for {
		if skip == nil || !skip() {
			_, _ = s.client.Halt()
		}
		select {
		case <-a:
			return nil
		case <-b:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(haltRetry):
		}
	}
}

// tail は、dlv の出力の最後の max バイトを持つ。エラーの説明に使う。
type tail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = t.buf[over:]
	}
	return len(p), nil
}

// text は、持っている出力をそのまま返す。
func (t *tail) text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// String は、エラーの説明に使う形（前後の空白を除いたもの）を返す。
func (t *tail) String() string { return strings.TrimSpace(t.text()) }
