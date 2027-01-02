package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	agentcaptures "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/agent"
	agentruntime "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/agent"
	agentdebugger "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	agentnetobserver "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/agent"
	kubenodes "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/nodesimulator/kubernetes"
	kubepods "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/podsimulator/kubernetes"
	agentsnapshots "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/snapshots/agent"
	agenttracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// backendBoxCommand は、バックエンドのコンテナでバックエンドとそのコンテナのエージェントを1つのプロセスで動かすサブコマンドの名前
// （docs/decisions/0006-runtime-topology.md の「決めたこと」の2と3）。
const backendBoxCommand = "backend-box"

// backendBoxOptions は、バックエンドのコンテナの起動のときの設定。
type backendBoxOptions struct {
	// listen はこのコンテナのエージェントの API、ui は UI と API を待ち受けるアドレス。ui はコンテナの中では localhost に
	// 限らない（実行環境の提供者が、Mac の localhost だけに出す）。
	listen      string
	ui          string
	credentials string
	workDir     string
	// kubeDir は、バックエンドがクラスタに接続する admin の証明書と kubeconfig を、置かれた認証局で作る
	// ディレクトリ（backendkubeconfig.go）。認証局の鍵をコピーするので、コンテナの中だけのディレクトリにし、共有ボリュームに置かない。
	kubeDir string
	// secretDir は、画面で保存したトークンを残すディレクトリ（options.secretDir）。ほかのコンテナから読めないように、kubeDir と同じく
	// 共有ボリュームに置かない。
	secretDir string
	// agentPort は、ほかのコンテナのエージェントが待ち受けるポート。componentBoxes はコンポーネントの名前から、それを
	// 置いたコンテナの名前へ。buildBox はビルドのコンテナの名前。どれも内側のネットワークでコンテナの名前で引く。
	agentPort      int
	componentBoxes map[domain.ComponentName]string
	buildBox       string
	// nodeBox は、模擬する Node のコンテナの名前（pod-network の権限を持つコンテナ）。空でなければ、そのコンテナのエージェントに
	// Pod のサンドボックスを作らせて、Node に割り当てられた Pod を動かす（docs/decisions/0024-pod-sandbox-and-node-runtime.md）。
	nodeBox string
	use     map[string]string
	// definitions は、外の定義のディレクトリ（options.definitions）。
	definitions string
}

func parseBackendBoxOptions(args []string, stderr io.Writer) (backendBoxOptions, error) {
	opts := backendBoxOptions{use: map[string]string{}, componentBoxes: map[domain.ComponentName]string{}}
	fs := flag.NewFlagSet("kaidoku-dev "+backendBoxCommand, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.listen, "listen", ":7070", "このコンテナのエージェントの API を待ち受けるアドレス（構成の内側のネットワーク）")
	fs.StringVar(&opts.ui, "ui", ":8080", "UI と API を待ち受けるアドレス（実行環境の提供者が Mac の localhost だけに出す）")
	fs.StringVar(&opts.credentials, "credentials", "", "コンテナの証明書と鍵を置いたディレクトリ（必須。バックエンドのクライアントの証明書を含む）")
	fs.StringVar(&opts.workDir, "workdir", "", "作業用のディレクトリ（共有ボリュームの中。デフォルトはユーザーのキャッシュのディレクトリの下）")
	fs.StringVar(&opts.kubeDir, "kube-dir", path.Join(boxDir, "kube"), "Kubernetes の admin の証明書と kubeconfig を作るディレクトリ（コンテナの中だけのディレクトリ。共有ボリュームと -workdir の外）")
	fs.StringVar(&opts.secretDir, "secret-dir", path.Join(boxDir, "secrets"), "画面で保存したトークンを残すディレクトリ（コンテナの中だけのディレクトリ。共有ボリュームと -workdir の外）")
	fs.IntVar(&opts.agentPort, "agent-port", 7070, "ほかのコンテナのエージェントが待ち受けるポート")
	fs.Func("component-box", "<コンポーネント>=<コンテナの名前>: コンポーネントを置いたコンテナ（必須、複数回指定できる）", func(s string) error {
		name, box, ok := strings.Cut(s, "=")
		if !ok || name == "" || box == "" {
			return fmt.Errorf("want <component>=<box>, got %q", s)
		}
		opts.componentBoxes[domain.ComponentName(name)] = box
		return nil
	})
	fs.StringVar(&opts.buildBox, "build-box", "", "ビルドのコンテナの名前（必須）")
	fs.StringVar(&opts.nodeBox, "node-box", "", "模擬する Node のコンテナの名前。指定すると、そのコンテナで Node に割り当てられた Pod を動かす")
	definitionsFlag(fs, &opts.definitions)
	useFlag(fs, opts.use)
	if err := fs.Parse(args); err != nil {
		return backendBoxOptions{}, err
	}
	switch {
	case fs.NArg() > 0:
		return backendBoxOptions{}, fmt.Errorf("%s: unexpected arguments %q", backendBoxCommand, fs.Args())
	case opts.credentials == "":
		return backendBoxOptions{}, fmt.Errorf("%s: -credentials is required", backendBoxCommand)
	case len(opts.componentBoxes) == 0 || opts.buildBox == "":
		return backendBoxOptions{}, fmt.Errorf("%s: -component-box and -build-box are required", backendBoxCommand)
	case opts.agentPort < 1 || opts.agentPort > 65535:
		return backendBoxOptions{}, fmt.Errorf("%s: -agent-port %d is out of range", backendBoxCommand, opts.agentPort)
	}
	for _, point := range []string{componentRuntimes.point, tracers.point} {
		if _, ok := opts.use[point]; ok {
			return backendBoxOptions{}, fmt.Errorf("%s: %s is the agents of the boxes and cannot be chosen", backendBoxCommand, point)
		}
	}
	dir, err := workDir(opts.workDir)
	if err != nil {
		return backendBoxOptions{}, err
	}
	opts.workDir = dir
	if opts.kubeDir, err = unsharedDir("-kube-dir", opts.kubeDir, opts.workDir); err != nil {
		return backendBoxOptions{}, err
	}
	if opts.secretDir, err = unsharedDir("-secret-dir", opts.secretDir, opts.workDir); err != nil {
		return backendBoxOptions{}, err
	}
	return opts, nil
}

// unsharedDir は、起動オプション name で指定した dir が、ほかのコンテナから読めないディレクトリかを確かめて、整えたパスを返す。絶対パスで、
// 共有ボリュームと workDir の外にあること。
func unsharedDir(name, dir, workDir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("%s: %s %q is not absolute", backendBoxCommand, name, dir)
	}
	dir = filepath.Clean(dir)
	for _, shared := range []string{sharedDir, workDir} {
		if within(dir, shared) {
			return "", fmt.Errorf("%s: %s %q must not be under the shared directory %q", backendBoxCommand, name, dir, shared)
		}
	}
	return dir, nil
}

// within は、dir が parent か、その下かを返す（パスの字面で比べる）。
func within(dir, parent string) bool {
	rel, err := filepath.Rel(parent, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// dialAgent は、コンテナの名前から、そのコンテナのエージェントのクライアントを作る。
type dialAgent func(box string) (agent.API, error)

// dialSandboxes は、コンテナの名前から、そのコンテナのエージェントの Pod のサンドボックスの操作のクライアントを作る。
type dialSandboxes func(box string) (agent.SandboxAPI, error)

// agentDialer は、creds のバックエンドのクライアントの証明書で、コンテナの名前を確かめて addr(box) のエージェントにつなぐ。
func agentDialer(creds domain.AgentCredentials, addr func(box string) string) dialAgent {
	return func(box string) (agent.API, error) {
		cfg, err := agentClientConfig(creds, addr, box)
		if err != nil {
			return nil, err
		}
		return agentrpc.NewClient(cfg)
	}
}

// sandboxDialer は、agentDialer と同じつなぎ方で、コンテナのエージェントのサンドボックスの操作につなぐ。
func sandboxDialer(creds domain.AgentCredentials, addr func(box string) string) dialSandboxes {
	return func(box string) (agent.SandboxAPI, error) {
		cfg, err := agentClientConfig(creds, addr, box)
		if err != nil {
			return nil, err
		}
		return agentrpc.NewSandboxClient(cfg)
	}
}

// agentClientConfig は、creds のバックエンドのクライアントの証明書で、コンテナの名前を確かめて addr(box) につなぐ設定を返す。
func agentClientConfig(creds domain.AgentCredentials, addr func(box string) string, box string) (agentrpc.ClientConfig, error) {
	tlsConfig, err := agentrpc.ClientTLSConfig(creds, box)
	if err != nil {
		return agentrpc.ClientConfig{}, err
	}
	transport := &http.Transport{TLSClientConfig: tlsConfig, ForceAttemptHTTP2: true}
	return agentrpc.ClientConfig{HTTPClient: &http.Client{Transport: transport}, BaseURL: "https://" + addr(box)}, nil
}

// nodeAgents は、agents のうち、模擬する Node のコンテナ（nodeBox）に置いたコンポーネントのエージェントだけを返す。Service への
// アクセスの観測は、kube-proxy が規則を書く Node のコンテナの network namespace でだけアタッチする（0030）。ほかのコンテナの
// コンポーネントは観測のアタッチする先がない（記録は domain.ErrNotFound として飛ばす）。nodeBox が空なら空を返す。
func nodeAgents(agents map[domain.ComponentName]agent.API, componentBoxes map[domain.ComponentName]string, nodeBox string) map[domain.ComponentName]agent.API {
	out := map[domain.ComponentName]agent.API{}
	if nodeBox == "" {
		return out
	}
	for c, a := range agents {
		if componentBoxes[c] == nodeBox {
			out[c] = a
		}
	}
	return out
}

// boxesRuntime は、componentBoxes のコンテナのエージェントに起動などを、buildBox のエージェントにビルドを振り分ける
// ComponentRuntime を作る。同じコンテナには1つのクライアントでつなぐ。あわせて、コンポーネントの名前から、それを置いた
// コンテナのエージェントのクライアントを返す（追跡の方式 tracer/agent、スナップショットの snapshots/agent、詳しく記録する関数のスナップショットの captures/agent に渡す）。
func boxesRuntime(dial dialAgent, componentBoxes map[domain.ComponentName]string, buildBox string) (*agentruntime.Runtime, map[domain.ComponentName]agent.API, error) {
	byBox := map[string][]domain.ComponentName{}
	for _, c := range slices.Sorted(maps.Keys(componentBoxes)) {
		byBox[componentBoxes[c]] = append(byBox[componentBoxes[c]], c)
	}
	clients := map[string]agent.API{}
	client := func(box string) (agent.API, error) {
		if c, ok := clients[box]; ok {
			return c, nil
		}
		c, err := dial(box)
		if err != nil {
			return nil, fmt.Errorf("agent of box %q: %w", box, err)
		}
		clients[box] = c
		return c, nil
	}
	var boxes []agentruntime.Box
	agents := map[domain.ComponentName]agent.API{}
	for _, name := range slices.Sorted(maps.Keys(byBox)) {
		c, err := client(name)
		if err != nil {
			return nil, nil, err
		}
		boxes = append(boxes, agentruntime.Box{Agent: c, Components: byBox[name]})
		for _, comp := range byBox[name] {
			agents[comp] = c
		}
	}
	build, err := client(buildBox)
	if err != nil {
		return nil, nil, err
	}
	runtime, err := agentruntime.NewWithBuildBox(build, boxes...)
	if err != nil {
		return nil, nil, err
	}
	return runtime, agents, nil
}

// runBackendBox は、ctx が終わるまで、UI と API と、このコンテナのエージェントの API（コンポーネントを置かない）を
// 受け付ける。コンポーネントのビルドと起動は、ほかのコンテナのエージェント越しに行う。
func runBackendBox(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	opts, err := parseBackendBoxOptions(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	creds, err := agentrpc.ReadCredentials(opts.credentials)
	if err != nil {
		return err
	}
	addr := func(box string) string { return net.JoinHostPort(box, strconv.Itoa(opts.agentPort)) }
	return serveBackendBox(ctx, opts, creds, agentDialer(creds, addr), sandboxDialer(creds, addr), stdout, stderr)
}

// agentsWaitTimeout は、起動のときに、ほかのコンテナのエージェントが応えるまで待つ上限。コンテナは同時に作るので、
// バックエンドのコンテナが先に動き出すことがある。
const agentsWaitTimeout = 2 * time.Minute

// waitForAgents は、すべてのコンポーネントの状態を、それを置いたコンテナのエージェントから読めるまで待つ。
func waitForAgents(ctx context.Context, runtime *agentruntime.Runtime, components []domain.ComponentName, timeout, interval time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for _, c := range components {
		for {
			_, err := runtime.State(ctx, c)
			if err == nil {
				break
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("%s: the agent of %q did not answer: %w", backendBoxCommand, c, err)
			case <-time.After(interval):
			}
		}
	}
	return nil
}

// releaseTimeout は、前のバックエンドが残したものの後始末を待つ上限。Delve を外せずに強制終了するときの時間より長くする。
const releaseTimeout = 20 * time.Second

// releaseLeftovers は、前のバックエンドが付けたまま残したもの（ブレークポイントの Delve、記録の観測など）を、すべてのエージェントに
// 外させる。強制終了したバックエンドは外さずにいなくなるので、残すと、止まったままのコンポーネントが動き出さず、次のブレークポイントと
// 記録がぶつかる（docs/decisions/0018-box-restart.md）。ビルドの途中でいなくなっていたら、そのビルドも失敗にする。2つは同時に行う
// （応えないエージェントが1つあっても、先に行うほうが、もう1つの時間を使い切らないように）。片付けられなくても、画面からクラスタを
// 起動し直せるように、ログに書いて続ける。
func releaseLeftovers(ctx context.Context, runtime *agentruntime.Runtime, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(ctx, releaseTimeout)
	defer cancel()
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() {
		if err := runtime.FailAbandonedBuilds(ctx); err != nil {
			log.Warn("finish the builds the previous backend left running", "err", err)
		}
	})
	wg.Go(func() {
		if err := runtime.ReleaseAttachments(ctx); err != nil {
			log.Warn("release what the previous backend left attached", "err", err)
		}
	})
}

// backendKubeconfig は、opts で選ぶコンポーネントの定義から、バックエンドがクラスタに接続する admin の kubeconfig を
// placed の認証局で opts.kubeDir に作り、そのパスを返す。作るものがなければ空（デフォルトの場所）を返す。
func backendKubeconfig(ctx context.Context, opts backendBoxOptions, placed map[string][]byte) (string, error) {
	catalog, err := componentCatalogs.Select(Env{WorkDir: opts.workDir, Use: opts.use, Definitions: definitions.Open(opts.definitions)}, opts.use)
	if err != nil {
		return "", err
	}
	return issueBackendKubeconfig(ctx, catalog, opts.componentBoxes, placed, opts.kubeDir)
}

// serveBackendBox は runBackendBox の本体。dial で、ほかのコンテナのエージェントにつなぐ。
func serveBackendBox(ctx context.Context, opts backendBoxOptions, creds domain.AgentCredentials, dial dialAgent, dialSandbox dialSandboxes, stdout, stderr io.Writer) (err error) {
	runtime, agents, err := boxesRuntime(dial, opts.componentBoxes, opts.buildBox)
	if err != nil {
		return err
	}
	if err := waitForAgents(ctx, runtime, slices.Sorted(maps.Keys(opts.componentBoxes)), agentsWaitTimeout, time.Second); err != nil {
		return err
	}
	kubeconfig, err := backendKubeconfig(ctx, opts, creds.Kubernetes)
	if err != nil {
		return err
	}
	node, err := nodeOfBox(ctx, net.DefaultResolver, opts.nodeBox)
	if err != nil {
		return err
	}
	pods, err := nodePods(opts.nodeBox, node.ip, dialSandbox, kubeconfig)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	log := slog.New(slog.NewTextHandler(stderr, nil))
	releaseLeftovers(ctx, runtime, log)

	ui, err := net.Listen("tcp", opts.ui)
	if err != nil {
		return err
	}
	served := false
	defer func() {
		if !served {
			ui.Close()
		}
	}()
	// 追跡は、コンポーネントを置いたコンテナのエージェントが、コンテナの中で eBPF で行う（docs/decisions/0006-runtime-topology.md、
	// 0007）。
	a, err := newApp(ctx, options{workDir: opts.workDir, secretDir: opts.secretDir, use: opts.use, definitions: opts.definitions, runtime: runtime, tracer: agenttracer.New(agents), net: agentnetobserver.New(nodeAgents(agents, opts.componentBoxes, opts.nodeBox)), snapshots: agentsnapshots.New(agents), captures: agentcaptures.New(agents), debugger: agentdebugger.New(agents), kubeconfig: kubeconfig, pods: pods, node: node, tools: sharedTools(sharedDir, opts.buildBox, slices.Sorted(maps.Keys(opts.componentBoxes)))}, ui, log)
	if err != nil {
		return err
	}
	defer func() {
		if err := a.Close(); err != nil {
			log.Error("close", "err", err)
		}
	}()
	srv, agentLn, err := listenOwnAgent(ctx, creds, opts.listen)
	if err != nil {
		return err
	}
	served = true
	fmt.Fprintf(stdout, "UI と API: http://%s/\nエージェント: %s\n", a.address, agentLn.Addr())
	return serveBackendAndAgent(ctx, cancel, a, ui, srv, agentLn, log)
}

// nodePods は、nodeBox のコンテナのエージェントのサンドボックスで、模擬する Node に割り当てられた Pod を動かす実装を返す。
// nodeBox が空なら nil（Pod は動かさない）。nodeIP は Pod の status.hostIP に書く。
func nodePods(nodeBox, nodeIP string, dial dialSandboxes, kubeconfig string) (port.PodSimulator, error) {
	if nodeBox == "" {
		return nil, nil
	}
	sandboxes, err := dial(nodeBox)
	if err != nil {
		return nil, fmt.Errorf("sandboxes of box %q: %w", nodeBox, err)
	}
	return kubepods.NewPodSimulator(kubepods.PodSimulatorConfig{
		Config:    kubepods.Config{Kubeconfig: kubeconfig},
		NodeName:  kubenodes.DefaultNodeName,
		Sandboxes: sandboxes,
		HostIP:    nodeIP,
	})
}

// hostResolver は、名前から IP を引く（net.Resolver の LookupHost）。
type hostResolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// nodeOfBox は、模擬する Node の Box（nodeBox）の IP と、その Node が Pod に配る IP の範囲（nodePodCIDR）を返す。
// IP は、Box の名前を内側のネットワークで引いた最初の IPv4。nodeBox が空なら空（Node に IP も範囲も書かない）。
func nodeOfBox(ctx context.Context, r hostResolver, nodeBox string) (simulatedNode, error) {
	if nodeBox == "" {
		return simulatedNode{}, nil
	}
	addrs, err := r.LookupHost(ctx, nodeBox)
	if err != nil {
		return simulatedNode{}, fmt.Errorf("address of box %q: %w", nodeBox, err)
	}
	for _, a := range addrs {
		if ip := net.ParseIP(a); ip != nil && ip.To4() != nil {
			return simulatedNode{ip: a, podCIDR: nodePodCIDR}, nil
		}
	}
	return simulatedNode{}, fmt.Errorf("address of box %q: no IPv4 address in %v", nodeBox, addrs)
}

// serveBackendAndAgent は、UI と API のサーバー（ui）とコンテナのエージェントのサーバー（agentLn）を動かす。どちらかが
// 終わるか ctx が終わったら、cancel で ctx を終わらせて両方を止め、app が始めた処理の終わりを待つ。止めるのと待つのに使う時間は、合わせて
// shutdownTimeout まで。Docker は、止めるように頼んでから10秒で強制終了するので、残りを後始末（ブレークポイントのデバッガを外すなど）に残す。
func serveBackendAndAgent(ctx context.Context, cancel context.CancelFunc, a *app, ui net.Listener, srv *http.Server, agentLn net.Listener, log *slog.Logger) error {
	errc := make(chan error, 2)
	go func() { errc <- a.server.Serve(ui) }()
	go func() { errc <- srv.ServeTLS(agentLn, "", "") }()
	var err error
	select {
	case err = <-errc:
		cancel()
	case <-ctx.Done():
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), shutdownTimeout)
	defer stop()
	err = errors.Join(err, a.server.Shutdown(shutdownCtx), srv.Shutdown(shutdownCtx))
	a.wait(shutdownCtx, log)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// listenOwnAgent は、バックエンドのコンテナのエージェント（コンポーネントを持たない）のサーバーを作り、addr で待ち受ける。
// サーバーの要求の文脈は ctx にする。
func listenOwnAgent(ctx context.Context, creds domain.AgentCredentials, addr string) (*http.Server, net.Listener, error) {
	own, err := agent.New(agent.Config{})
	if err != nil {
		return nil, nil, err
	}
	srv, err := agentrpc.NewServer(own, creds, agentrpc.ServerConfig{})
	if err != nil {
		return nil, nil, err
	}
	srv.BaseContext = func(net.Listener) context.Context { return ctx }
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	return srv, ln, nil
}
