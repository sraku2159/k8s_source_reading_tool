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

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/ptracer"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Launcher は、Delve のバージョンを受け取り、そのバージョンの dlv を動かすコマンドのうち dlv の引数より前を返す。
type Launcher func(version string) []string

// MiseLauncher は、mise の go バックエンドで入れたバージョンの dlv を動かす（docs/decisions/0005 の「決めたこと」の2）。
// mise exec は、バージョンが入っていなければ入れてから動かす（https://mise.jdx.dev/cli/exec.html）。
func MiseLauncher(version string) []string {
	return []string{"mise", "exec", "go:github.com/go-delve/delve/cmd/dlv@" + version, "--", "dlv"}
}

// Config は Delve の起動の設定。ゼロ値の項目にはデフォルト値を使う。
type Config struct {
	// Launcher のデフォルトは MiseLauncher。テストは、手元の dlv のパスを返す関数を渡す。
	Launcher Launcher
	// SocketParent は、ソケットを置くディレクトリを作る場所。デフォルトは os.TempDir()。
	// Unix ドメインソケットのパスは 108 バイトほどまでなので、短いパスにする。
	SocketParent string
	// StartTimeout は、dlv が待ち受けを始めて、接続に答えるまで待つ時間。デフォルトは 2 分（mise exec が初めてバージョンを入れる時間を見込む）。
	StartTimeout time.Duration
	// EventBuffer は、Tracer の1つのアタッチで溜めるイベントの数。デフォルトは 4096。
	// 溢れた分は捨て、その数を domain.TracerEvent の Lost で知らせる。
	EventBuffer int
	// Definition は、使う Delve のバージョンの定義を返す。アタッチするたびに呼ぶ。nil なら Builtin。
	Definition func() Definition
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
	if c.Definition == nil {
		c.Definition = Builtin
	}
	return c
}

// server は、1つのプロセスにアタッチした dlv のヘッドレスサーバーと、そこへの1本の接続。
// Tracer と Debugger が共有する。
//
// dlv は、権限 700 のディレクトリの下の Unix ドメインソケットで待ち受け（docs/decisions/0005 の「決めたこと」の6。
// それができない古い dlv は 127.0.0.1 の TCP。listen.go）、--accept-multiclient を付けない。こうすると dlv は最初の1本の接続だけを受け付け、その接続が切れたら
// 対象を止めずに取り外して終わる（attach でアタッチした対象は kill しない）。このプロセスが落ちても対象は動き続ける。
type server struct {
	client *rpc2.RPCClient
	conn   net.Conn
	// pid は、アタッチした対象の PID。ダンプを開いたサーバーでは 0。
	pid int
	// halts は、答えが返っていない Halt（haltUntil）。
	halts sync.WaitGroup
	cmd   *exec.Cmd
	dir   string
	info  *buildinfo.BuildInfo
	// exited は dlv が終わると閉じる。
	exited chan struct{}
	output *tail

	closeOnce sync.Once
	closeErr  error
}

// startServer は p に dlv をアタッチし、接続する。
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
		// dlv のエラーの文は権限の設定を疑うので、先にアタッチしているものがあれば、それを書く。
		if t, ok := ptracer.Of(p.PID); ok {
			return nil, fmt.Errorf("delve: process %d: %s is already attached to it with ptrace: %w", p.PID, t, err)
		}
		return nil, fmt.Errorf("delve: process %d: %w", p.PID, err)
	}
	s.pid = p.PID
	return s, nil
}

// launch は、info の Go のバージョンに合う dlv を、dlv の引数 args（attach や core とその対象）とヘッドレスの設定で動かし、
// 接続する。エラーには「delve:」を付けない（呼び出し元が対象を添えて付ける）。
func launch(ctx context.Context, cfg Config, info *buildinfo.BuildInfo, args ...string) (*server, error) {
	cfg = cfg.withDefaults()
	delve, err := cfg.Definition().delveFor(info.GoVersion)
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
	argv := slices.Concat(cfg.Launcher(delve.Version), args, []string{"--headless", "--api-version=2"}, delve.args(sock))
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
	if err := s.connect(ctx, delve.Listen, sock, cfg.StartTimeout); err != nil {
		s.kill()
		return nil, fmt.Errorf("%s with Delve %s: %w (dlv output: %s)", args[0], delve.Version, err, s.output)
	}
	return s, nil
}

// connect は、dlv が待ち受けを始めるまで接続を試し、dlv が答えた最初の接続を conn と client に入れる。その接続をそのまま使う
// （--accept-multiclient なしの dlv は、受け付けた接続が切れると終わるため）。
//
// つながっても答える前に切られたら、つなぎ直す。v1.5.0 の --only-same-user は、接続元のポートだけでソケットを探すので、同じポートを
// 使い終えた別の接続（TIME_WAIT。所有者は root と表示される）を見て、同じユーザーの接続を断ることがある。断ったあとも待ち受けは
// 続ける（v1.7.1 で直った。https://github.com/go-delve/delve/pull/2642）。
func (s *server) connect(ctx context.Context, listen listenKind, sock string, timeout time.Duration) error {
	var refused error // つながったあとに切られたときの、最後のエラー
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	var network, addr string
	var listening bool
	for {
		if !listening { // 出力は末尾しか持たないので、アドレスが分かったら読み直さない
			network, addr, listening = listen.address(sock, s.output.text())
		}
		if listening {
			if conn, err := net.Dial(network, addr); err == nil {
				client := rpc2.NewClientFromConn(conn)
				if refused = client.CallAPI("GetVersion", api.GetVersionIn{}, &api.GetVersionOut{}); refused == nil {
					s.conn, s.client = conn, client
					return nil
				}
				_ = conn.Close()
			}
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), refused)
		case <-deadline.C:
			return errors.Join(errors.New("dlv did not start answering in time"), refused)
		case <-s.exited:
			return errors.New("dlv exited")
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
		go func() {
			exited := s.takeTraps(ctx)
			err := s.client.Detach(false)
			if exited {
				err = nil // 対象が先に終わっていれば、取り外しの失敗は問わない
			}
			done <- err
		}()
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

// takeTraps は、Halt が送った SIGTRAP のうち、対象にまだ届いていないものを dlv に受け取らせる。残したまま取り外すと、SIGTRAP が
// 対象に届いて落とす（#925）。Halt が、run が対象を動かす前や、ブレークポイントで止まったのと同時に届くと残る。
// 対象が止まっているあいだに呼ぶ。
//
// 対象を動かすと SIGTRAP が届いて dlv が受け取る。そこで止まる dlv（v1.5.0 など）と、だれも頼んでいない SIGTRAP とみて動かし続ける
// dlv（v1.27.2 など）があるので、しばらく待っても止まらなければ Halt で止める。その Halt の SIGTRAP が残ることもあるので、
// なくなるまで繰り返す。そのあいだに対象が終わったかを返す。
func (s *server) takeTraps(ctx context.Context) (exited bool) {
	for s.pid > 0 {
		s.halts.Wait() // 送りかけの Halt が、確かめたあとに SIGTRAP を送らないようにする
		if !trapPending(s.pid) {
			return false
		}
		var (
			done  = make(chan struct{})
			state *api.DebuggerState
			err   error
		)
		go func() {
			defer close(done)
			state, err = s.resume()
		}()
		select {
		case <-done:
		case <-time.After(trapSettle):
			if err := s.haltUntil(ctx, nil, done, s.exited); err != nil {
				return false
			}
		}
		select {
		case <-done:
			if err != nil || state.Exited {
				return err == nil
			}
		case <-s.exited:
			return false
		}
	}
	return false
}

// detachGrace は、ctx が終わったあとも取り外しを続ける時間。
const detachGrace = 2 * time.Second

// detachContext は、ctx が終わってから detachGrace のあとに終わる context を返す。取り外しの途中で接続を閉じると、Halt の SIGTRAP が
// 残ったまま dlv が取り外して、対象を落とすことがある（takeTraps）。呼んだ側がやめても、取り外しは終わらせる。
func detachContext(ctx context.Context) (context.Context, context.CancelFunc) {
	grace, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		select {
		case <-time.After(detachGrace):
			cancel()
		case <-grace.Done():
		}
	})
	return grace, func() { stop(); cancel() }
}

// trapSettle は、対象を動かしてから、残っていた SIGTRAP を dlv が受け取るまで待つ時間。短すぎても、takeTraps が繰り返す。
const trapSettle = 20 * time.Millisecond

// trapPending は、プロセス pid に届いていない SIGTRAP があるかを返す。Halt の SIGTRAP はプロセスに送られるので、
// /proc/<pid>/status の ShdPnd（プロセス全体で待っているシグナル。16 進数で、1 番のシグナルが最下位のビット）を見る
// （https://man7.org/linux/man-pages/man5/proc_pid_status.5.html）。読めなければ false を返す。
func trapPending(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return false
	}
	_, rest, found := strings.Cut(string(b), "\nShdPnd:")
	line, _, _ := strings.Cut(rest, "\n")
	mask, err := strconv.ParseUint(strings.TrimSpace(line), 16, 64)
	return found && err == nil && mask&(1<<(syscall.SIGTRAP-1)) != 0
}

// disconnected は、err が、答えが返る前に接続が切れたことを表すかを返す。Delve v1.5.0 は、Detach の応答を返す前に
// DisconnectChan を閉じて終わり始めるので、取り外せていても答えが届かないことがある
// （https://github.com/go-delve/delve/blob/v1.5.0/service/rpc2/server.go#L57-L64）。取り外しに失敗した答えも同じように
// 失われうるが、v1.5.0 は終了コードでも区別しないので、分けられない。v1.7.3 以降は答えを送ってから終わる。
func disconnected(err error) bool {
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, rpc.ErrShutdown) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// kill は dlv を止めて、ソケットのディレクトリを消す。アタッチが済んでいない、または取り外しが進まないときだけ使う。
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
// パッケージの、バイナリの中の名前とパス」）。1つに決まらなければ name のまま返し、置くときの dlv のエラーに任せる。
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

// haltUntil は、a か b が閉じるまで Halt を送り、resume を戻させる。
// Halt が resume の合間に届くと Delve は次の resume の始めにそれを捨てるので、効くまで送り直す。Halt の応答は対象が止まるまで
// 返らず、捨てられた Halt の応答も返らないので、答えを待たずに送り直す。
// 効かずに止まった resume は、呼んだ側がそのまま resume し直す。
// skip が true を返すあいだは送らない。Debugger はブレークポイントで止めているあいだ Halt を送らない。
// Linux の Delve の Halt は対象に SIGTRAP を送る（pkg/proc/native/proc_linux.go の requestManualStop）ので、止まっている対象に送ると
// SIGTRAP が残るため。それでも残ったものは、取り外す前に takeTraps が受け取らせる。
func (s *server) haltUntil(ctx context.Context, skip func() bool, a, b <-chan struct{}) error {
	for {
		if skip == nil || !skip() {
			s.halts.Go(func() { _, _ = s.client.Halt() })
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
