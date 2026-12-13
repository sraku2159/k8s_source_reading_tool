package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// agentCommand は、箱のエージェントを動かすサブコマンドの名前（0006 の「決めたこと」の2）。
const agentCommand = "agent"

// agentOptions は、エージェントの起動のときの設定。
type agentOptions struct {
	listen      string
	credentials string
	workDir     string
	components  []domain.ComponentName
	use         map[string]string
	// snapshots は、スナップショットのダンプを置くディレクトリ（箱のデータ置き場、絶対パス）。
	snapshots string
	// hosts、bind、advertise は、起動の引数のひな形の {{host:<名前>}}、{{bind}}、{{advertise}} の値
	// （コンポーネントを別々の箱に置くとき）。advertise は IP かホスト名で、ホスト名なら起動のときに引く。
	hosts     map[domain.ComponentName]string
	bind      string
	advertise string
	// delveDir は Delve の置き場（絶対パス、docs/decisions/0015-delve-in-shared-volume.md）。空なら mise exec で動かす。
	delveDir string
}

func parseAgentOptions(args []string, stderr io.Writer) (agentOptions, error) {
	opts := agentOptions{use: map[string]string{}, hosts: map[domain.ComponentName]string{}}
	fs := flag.NewFlagSet("kaidoku-dev agent", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.listen, "listen", ":7070", "エージェントの API を待ち受けるアドレス（構成の内側のネットワーク）")
	fs.StringVar(&opts.credentials, "credentials", "", "箱の証明書と鍵を置いたディレクトリ（必須。ファイルの名前は agentrpc の CAFile など）")
	fs.StringVar(&opts.workDir, "workdir", "", "作業用のディレクトリ（既定はユーザーのキャッシュのディレクトリの下）")
	fs.Func("component", "この箱に置いたコンポーネント（必須、複数回指定できる）", func(s string) error {
		opts.components = append(opts.components, domain.ComponentName(s))
		return nil
	})
	fs.StringVar(&opts.snapshots, "snapshots", "", "スナップショットのダンプを置くディレクトリ（既定は作業用のディレクトリの下の snapshots）。-use dumper= で取り方を選んだときだけ使う")
	fs.Func("host", "<コンポーネント>=<ホスト名>: 起動の引数の {{host:<コンポーネント>}} の値（複数回指定できる。既定は 127.0.0.1）", func(s string) error {
		name, host, ok := strings.Cut(s, "=")
		if !ok || name == "" || host == "" {
			return fmt.Errorf("want <component>=<host>, got %q", s)
		}
		opts.hosts[domain.ComponentName(name)] = host
		return nil
	})
	fs.StringVar(&opts.bind, "bind", "", "起動の引数の {{bind}} の値（コンポーネントが待ち受けるアドレス。既定は 127.0.0.1）")
	fs.StringVar(&opts.advertise, "advertise", "", "起動の引数の {{advertise}} の値。IP かホスト名で、ホスト名なら起動のときに引いた IPv4 を使う（既定は 127.0.0.1）")
	fs.StringVar(&opts.delveDir, "delve-dir", "", "Delve の置き場（絶対パス）。ビルドが成功したらソースの Go の版に合う Delve をここに入れ、追う・止める・ダンプを開くときはここの dlv を動かす（既定は mise exec で動かす）")
	useFlag(fs, opts.use)
	if err := fs.Parse(args); err != nil {
		return agentOptions{}, err
	}
	if opts.delveDir != "" && !filepath.IsAbs(opts.delveDir) {
		return agentOptions{}, fmt.Errorf("agent: -delve-dir %q must be an absolute path", opts.delveDir)
	}
	if fs.NArg() > 0 {
		return agentOptions{}, fmt.Errorf("agent: unexpected arguments %q", fs.Args())
	}
	if opts.credentials == "" {
		return agentOptions{}, errors.New("agent: -credentials is required")
	}
	if len(opts.components) == 0 {
		return agentOptions{}, errors.New("agent: at least one -component is required")
	}
	dir, err := workDir(opts.workDir)
	if err != nil {
		return agentOptions{}, err
	}
	opts.workDir = dir
	if opts.snapshots == "" {
		opts.snapshots = filepath.Join(dir, "snapshots")
	}
	if opts.snapshots, err = filepath.Abs(opts.snapshots); err != nil {
		return agentOptions{}, err
	}
	return opts, nil
}

// agentServer は、組み立てたエージェントと、それを受け付けるサーバー。
type agentServer struct {
	agent   *agent.Agent
	server  *http.Server
	closers []io.Closer
}

// newAgentServer は、登録された実装から、箱の中のビルドと起動（componentruntime）、追跡（tracer）、
// デバッガ（debugger）、スナップショットのダンプの取り方（dumper）と開き方（dumpopener）を選んでエージェントを組み立てる。
// 追跡とデバッガとダンプの取り方と開き方は、-use で選んだときだけ使う（eBPF、Delve、gcore は箱に権限や道具を要るので、
// 黙って選ばない）。選ばなければ、その操作に domain.ErrNotReady を返す。
// エージェントが呼び出し側に返さない誤り（観測する箇所の置き直しの失敗など）は onError に渡す（nil なら捨てる）。
func newAgentServer(ctx context.Context, opts agentOptions, onError func(error)) (_ *agentServer, err error) {
	creds, err := agentrpc.ReadCredentials(opts.credentials)
	if err != nil {
		return nil, err
	}
	advertise, err := advertiseAddress(ctx, opts.advertise, net.DefaultResolver.LookupIP)
	if err != nil {
		return nil, err
	}
	env := agentEnv(opts, creds, advertise)
	if err := os.MkdirAll(env.WorkDir, 0o755); err != nil {
		return nil, fmt.Errorf("create work directory: %w", err)
	}
	var closers []io.Closer
	defer func() {
		if err != nil {
			err = errors.Join(err, closeAll(closers))
		}
	}()
	catalog, err := componentCatalogs.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	for _, c := range opts.components {
		if _, err := catalog.Get(ctx, c); err != nil {
			return nil, fmt.Errorf("agent: component %q: %w", c, err)
		}
	}
	env.Catalog = catalog
	runtime, err := componentRuntimes.Select(env, opts.use)
	if err != nil {
		return nil, err
	}
	if c, ok := runtime.(io.Closer); ok {
		closers = append(closers, c)
	}
	cfg := agent.Config{Components: opts.components, Runtime: runtime, OnError: onError}
	if _, ok := opts.use[tracers.point]; ok {
		if cfg.Tracer, err = tracers.Select(env, opts.use); err != nil {
			return nil, err
		}
	}
	if _, ok := opts.use[debuggers.point]; ok {
		if cfg.Debugger, err = debuggers.Select(env, opts.use); err != nil {
			return nil, err
		}
	}
	if _, ok := opts.use[dumpers.point]; ok {
		if cfg.Snapshots.Dumper, err = dumpers.Select(env, opts.use); err != nil {
			return nil, err
		}
		cfg.Snapshots.Dir = opts.snapshots
	}
	if _, ok := opts.use[dumpOpeners.point]; ok {
		if cfg.Snapshots.Opener, err = dumpOpeners.Select(env, opts.use); err != nil {
			return nil, err
		}
	}
	a, err := agent.New(cfg)
	if err != nil {
		return nil, err
	}
	srv, err := agentrpc.NewServer(a, creds, agentrpc.ServerConfig{})
	if err != nil {
		return nil, err
	}
	srv.BaseContext = func(net.Listener) context.Context { return ctx }
	return &agentServer{agent: a, server: srv, closers: closers}, nil
}

// agentEnv は、エージェントの指定と箱に置かれた鍵から、実装を選ぶときの Env を作る。advertise は引いたあとの IP。
func agentEnv(opts agentOptions, creds domain.AgentCredentials, advertise string) Env {
	return Env{
		WorkDir:               opts.workDir,
		Use:                   opts.use,
		KubernetesCredentials: creds.Kubernetes,
		Components:            opts.components,
		Hosts:                 opts.hosts,
		BindAddress:           opts.bind,
		AdvertiseAddress:      advertise,
		DelveDir:              opts.delveDir,
	}
}

// advertiseAddress は、-advertise の値を IP にする。空と IP はそのまま返し、ホスト名なら lookup で引いた最初の IPv4 を返す。
func advertiseAddress(ctx context.Context, s string, lookup func(ctx context.Context, network, host string) ([]net.IP, error)) (string, error) {
	if s == "" || net.ParseIP(s) != nil {
		return s, nil
	}
	ips, err := lookup(ctx, "ip4", s)
	if err != nil {
		return "", fmt.Errorf("agent: resolve -advertise %q: %w", s, err)
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("agent: -advertise %q has no IPv4 address", s)
	}
	return ips[0].String(), nil
}

// runAgent は、ctx が終わるまで箱のエージェントの API を mTLS で受け付ける。終えるときは、追跡とデバッガの取り付けを
// 外してから、箱の中のプロセスを止める。
func runAgent(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	opts, err := parseAgentOptions(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	log := slog.New(slog.NewTextHandler(stderr, nil))
	s, err := newAgentServer(ctx, opts, func(err error) { log.Error("agent", "err", err) })
	if err != nil {
		return err
	}
	defer func() {
		closeCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := errors.Join(s.agent.Close(closeCtx), closeAll(s.closers)); err != nil {
			log.Error("close", "err", err)
		}
	}()
	ln, err := net.Listen("tcp", opts.listen)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "エージェント: %s（%v）\n", ln.Addr(), opts.components)

	errc := make(chan error, 1)
	go func() { errc <- s.server.ServeTLS(ln, "", "") }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	// 流れ（ログ、追跡の出来事など）は ctx が終わると閉じるので、Shutdown はそれを待てる。
	return s.server.Shutdown(shutdownCtx)
}
