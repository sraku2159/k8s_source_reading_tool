package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	agentruntime "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/agent"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	tracestorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func TestBackendBoxOptions(t *testing.T) {
	base := []string{"-credentials", "/c", "-component-box", "etcd=etcd-0", "-build-box", "build", "-workdir", t.TempDir()}
	opts, err := parseBackendBoxOptions(append(base, "-component-box", "kube-apiserver=kube-apiserver-0"), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if opts.componentBoxes["etcd"] != "etcd-0" || opts.componentBoxes["kube-apiserver"] != "kube-apiserver-0" || opts.buildBox != "build" {
		t.Errorf("boxes = %v, build %q", opts.componentBoxes, opts.buildBox)
	}
	if opts.nodeBox != "" {
		t.Errorf("node box = %q without -node-box, want none", opts.nodeBox)
	}
	if got, err := parseBackendBoxOptions(append(cloneArgs(base), "-node-box", "kube-proxy-0"), io.Discard); err != nil || got.nodeBox != "kube-proxy-0" {
		t.Errorf("-node-box kube-proxy-0: node box %q, %v", got.nodeBox, err)
	}
	// admin の鍵と kubeconfig は、デフォルトではコンテナの中だけのディレクトリに作る。
	if opts.kubeDir != "/var/lib/kaidoku/kube" {
		t.Errorf("kube dir = %q, want /var/lib/kaidoku/kube", opts.kubeDir)
	}
	// 画面で保存したトークンも、コンテナの中だけのディレクトリに残す。
	if opts.secretDir != "/var/lib/kaidoku/secrets" {
		t.Errorf("secret dir = %q, want /var/lib/kaidoku/secrets", opts.secretDir)
	}
	for name, args := range map[string][]string{
		"no credentials":          {"-component-box", "etcd=etcd-0", "-build-box", "build"},
		"no component box":        {"-credentials", "/c", "-build-box", "build"},
		"no build box":            {"-credentials", "/c", "-component-box", "etcd=etcd-0"},
		"component box without =": append(cloneArgs(base), "-component-box", "etcd"),
		"agent port out of range": append(cloneArgs(base), "-agent-port", "0"),
		"chosen runtime":          append(cloneArgs(base), "-use", "componentruntime="+Fake),
		"chosen tracer":           append(cloneArgs(base), "-use", "tracer="+Fake),
		"stray argument":          append(cloneArgs(base), "extra"),
		"relative kube dir":       append(cloneArgs(base), "-kube-dir", "kube"),
		"kube dir on shared":      append(cloneArgs(base), "-kube-dir", sharedDir+"/backend/kube"),
		"kube dir is shared":      append(cloneArgs(base), "-kube-dir", sharedDir),
		"relative secret dir":     append(cloneArgs(base), "-secret-dir", "secrets"),
		"secret dir on shared":    append(cloneArgs(base), "-secret-dir", sharedDir+"/backend/secrets"),
		"secret dir in workdir":   append(cloneArgs(base), "-secret-dir", base[len(base)-1]+"/secrets"),
		"kube dir in workdir":     append(cloneArgs(base), "-kube-dir", base[len(base)-1]+"/kube"),
	} {
		if _, err := parseBackendBoxOptions(args, io.Discard); err == nil {
			t.Errorf("%s: parseBackendBoxOptions succeeded, want an error", name)
		}
	}
}

func cloneArgs(s []string) []string { return append([]string(nil), s...) }

// serveBox は api を、agentrpctest.Box の名前の証明書で受け付け、そのアドレスとバックエンドの鍵を返す。
func serveBox(t *testing.T, api agent.API) (string, domain.AgentCredentials) {
	t.Helper()
	box, backend := agentrpctest.Credentials(t)
	srv, err := agentrpc.NewServer(api, box, agentrpc.ServerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(agentrpctest.Start(t, srv))
	if err != nil {
		t.Fatal(err)
	}
	return u.Host, backend
}

// バックエンドのコンテナの ComponentRuntime は、コンポーネントをそれを置いたコンテナのエージェント越しに動かし、同じコンテナには
// 1つのクライアントでつなぐ。
func TestBoxesRuntimeReachesTheAgents(t *testing.T) {
	rt := runtimefake.New(runtimefake.Component{Name: "etcd"}, runtimefake.Component{Name: "kube-apiserver"})
	api, err := agent.New(agent.Config{Components: []domain.ComponentName{"etcd", "kube-apiserver"}, Runtime: rt})
	if err != nil {
		t.Fatal(err)
	}
	addr, backend := serveBox(t, api)
	var dialed []string
	dial := agentDialer(backend, func(string) string { return addr })
	counting := func(box string) (agent.API, error) {
		dialed = append(dialed, box)
		return dial(box)
	}
	runtime, _, err := boxesRuntime(counting, map[domain.ComponentName]string{"etcd": agentrpctest.Box, "kube-apiserver": agentrpctest.Box}, agentrpctest.Box)
	if err != nil {
		t.Fatal(err)
	}
	if len(dialed) != 1 {
		t.Errorf("dialed %v, want one client for the one box", dialed)
	}
	if st, err := runtime.State(t.Context(), "etcd"); err != nil || st != domain.StateStopped {
		t.Errorf("State through the agent = %v, %v, want stopped", st, err)
	}
}

// エージェントはコンテナの名前を証明書で確かめるので、ほかのコンテナの名前ではつながらない。
func TestBoxesRuntimeChecksTheBoxName(t *testing.T) {
	rt := runtimefake.New(runtimefake.Component{Name: "etcd"})
	api, err := agent.New(agent.Config{Components: []domain.ComponentName{"etcd"}, Runtime: rt})
	if err != nil {
		t.Fatal(err)
	}
	addr, backend := serveBox(t, api)
	runtime, _, err := boxesRuntime(agentDialer(backend, func(string) string { return addr }),
		map[domain.ComponentName]string{"etcd": "other-box"}, "other-box")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.State(t.Context(), "etcd"); err == nil {
		t.Error("State reached an agent whose certificate names another box")
	}
}

// controlPlane は、バックエンドのコンテナのテストで動かすコンポーネント。
var controlPlane = []domain.ComponentName{"etcd", "kube-apiserver", "kube-controller-manager", "kube-scheduler"}

// startBackendBox は、controlPlane をすべて api に任せたバックエンドのコンテナを始め、受け付けを始めたときに書く UI とエージェントの
// アドレスの行と、バックエンドの鍵を返す。
func startBackendBox(t *testing.T, api agent.API, workDir string) (uiLine, agentLine string, backend domain.AgentCredentials) {
	t.Helper()
	boxAddr, backend := serveBox(t, api)
	args := []string{
		"-listen", "127.0.0.1:0", "-ui", "127.0.0.1:0",
		"-credentials", "/unused", "-workdir", workDir, "-build-box", agentrpctest.Box,
		"-use", "sourcefetcher=" + Fake, "-use", "componentcatalog=" + Fake, "-use", "sourcecatalog=" + Fake,
	}
	for _, n := range controlPlane {
		args = append(args, "-component-box", string(n)+"="+agentrpctest.Box)
	}
	opts, err := parseBackendBoxOptions(args, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	out, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := serveBackendBox(ctx, opts, backend, agentDialer(backend, func(string) string { return boxAddr }), sandboxDialer(backend, func(string) string { return boxAddr }), w, io.Discard)
		w.CloseWithError(errors.New("backend box stopped"))
		done <- err
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serveBackendBox: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("serveBackendBox did not stop")
		}
	})
	r := bufio.NewReader(out)
	if uiLine, err = r.ReadString('\n'); err != nil {
		t.Fatalf("read the UI address: %v", err)
	}
	if agentLine, err = r.ReadString('\n'); err != nil {
		t.Fatalf("read the agent address: %v", err)
	}
	go func() { _, _ = io.Copy(io.Discard, out) }()
	return uiLine, agentLine, backend
}

// controlPlaneRuntime は、controlPlane を動かすフェイク実装を作る。
func controlPlaneRuntime() *runtimefake.Runtime {
	fakes := make([]runtimefake.Component, len(controlPlane))
	for i, n := range controlPlane {
		fakes[i] = runtimefake.Component{Name: n}
	}
	return runtimefake.New(fakes...)
}

// stopAtBreakpoint は、api の name をビルドして起動し、前のバックエンドが残したものとして、ブレークポイントで止める。返すチャネルは、
// 動き出すと閉じる。
func stopAtBreakpoint(t *testing.T, api *agent.Agent, debugger *debuggerfake.Debugger, name domain.ComponentName) (resumed <-chan struct{}) {
	t.Helper()
	dir := t.TempDir()
	plan := domain.BuildPlan{
		Source: domain.BuildSource{Dir: dir, GoVersion: "1.26.2"}, Target: "cmd/" + string(name),
		Command: domain.Command{Args: []string{"true"}, Dir: dir}, Binary: filepath.Join(dir, string(name)),
	}
	if err := api.Build(t.Context(), name, plan, domain.Settings{}); err != nil {
		t.Fatal(err)
	}
	p, err := api.Start(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	id, err := api.AttachDebug(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	const function = "main.handle"
	if _, err := api.SetBreakpoint(t.Context(), id, domain.Location{Function: function}); err != nil {
		t.Fatal(err)
	}
	resumed = debugger.Hit(p, debuggerfake.Call{Goroutine: 1, Stack: []domain.Frame{{Function: function}}})
	select {
	case <-resumed:
		t.Fatal(string(name) + " did not stop at the breakpoint")
	default:
	}
	return resumed
}

// バックエンドは、強制終了した前のバックエンドがブレークポイントで止めたまま残したコンポーネントを、始まるときに動き出させる。
// コンポーネントは止めない。
func TestServeBackendBoxReleasesLeftovers(t *testing.T) {
	// フェイクのビルドと起動の実装は、最初のプロセスに PID 1001 を付ける。
	debugger := debuggerfake.New(domain.Process{Component: "etcd", PID: 1001})
	api, err := agent.New(agent.Config{Components: controlPlane, Runtime: controlPlaneRuntime(), Debugger: debugger})
	if err != nil {
		t.Fatal(err)
	}
	resumed := stopAtBreakpoint(t, api, debugger, "etcd")

	startBackendBox(t, api, t.TempDir())
	select {
	case <-resumed:
	default:
		t.Error("etcd is still stopped after the backend started")
	}
	if st, err := api.State(t.Context(), "etcd"); err != nil || st != domain.StateRunning {
		t.Errorf("State(etcd) = %v, %v, want running", st, err)
	}
}

// unresponsiveAgent は、始まりの後始末に、要求が取り消されるまで答えないエージェント。
type unresponsiveAgent struct{ agent.API }

func (unresponsiveAgent) LastBuild(ctx context.Context, _ domain.ComponentName) (domain.BuildStatus, error) {
	<-ctx.Done()
	return domain.BuildStatus{}, ctx.Err()
}

func (unresponsiveAgent) ReleaseAttachments(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

// 応えないエージェントが1つあっても、ほかのコンテナに前のバックエンドが残したものは片付ける（ブレークポイントで止まっているコンポーネントを
// 動き出させ、途中のビルドを失敗にする）。エージェントとは、本物の接続（mTLS）でつなぐ。
func TestReleaseLeftoversWithAnUnresponsiveAgent(t *testing.T) {
	const component = domain.ComponentName("kube-scheduler")
	debugger := debuggerfake.New(domain.Process{Component: component, PID: 1001})
	inner, err := agent.New(agent.Config{Components: controlPlane, Runtime: controlPlaneRuntime(), Debugger: debugger})
	if err != nil {
		t.Fatal(err)
	}
	resumed := stopAtBreakpoint(t, inner, debugger, component)
	if err := inner.MarkBuildRunning(t.Context(), component); err != nil {
		t.Fatal(err)
	}
	unresponsive, answering := agentrpctest.Serve(t, unresponsiveAgent{inner}), agentrpctest.Serve(t, inner)
	runtime, err := agentruntime.NewWithBuildBox(answering,
		agentruntime.Box{Agent: unresponsive, Components: []domain.ComponentName{"etcd"}},
		agentruntime.Box{Agent: answering, Components: []domain.ComponentName{component}},
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	releaseLeftovers(ctx, runtime, slog.New(slog.NewTextHandler(testWriter{t}, nil)))
	select {
	case <-resumed:
	default:
		t.Errorf("%s is still stopped at the breakpoint", component)
	}
	if got, err := inner.LastBuild(t.Context(), component); err != nil || got.Phase != domain.BuildFailed {
		t.Errorf("last build of %s = %+v, %v, want the abandoned build failed", component, got, err)
	}
}

// silentAgent は、ビルドを取り消されるまで終えず、そのあとのビルドの失敗の記録に答えないエージェント。
type silentAgent struct {
	agent.API
	building chan struct{}
	release  chan struct{}
}

func (a *silentAgent) Build(ctx context.Context, _ domain.ComponentName, _ domain.BuildPlan, _ domain.Settings) error {
	close(a.building)
	<-ctx.Done()
	return ctx.Err()
}

func (a *silentAgent) MarkBuildFailed(context.Context, domain.ComponentName, string) error {
	<-a.release
	return nil
}

// ビルドの途中で終えるときに、エージェントが答えなくても、待ち続けずに終わる（startBackendBox の後始末が、終わることを確かめる）。待ち
// 続けると、Docker に強制終了され、ブレークポイントで止まっているコンポーネントが止まったまま残る。
func TestServeBackendBoxStopsWithoutASilentAgent(t *testing.T) {
	const ref = "silent-agent"
	fakeRepository().Commit(domain.Commit{Hash: "51e7", Subject: "for the silent agent"}, map[string]string{".go-version": "1.26.2\n"}, ref)
	inner, err := agent.New(agent.Config{Components: controlPlane, Runtime: controlPlaneRuntime()})
	if err != nil {
		t.Fatal(err)
	}
	api := &silentAgent{API: inner, building: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(func() { close(api.release) })
	uiLine, _, _ := startBackendBox(t, api, t.TempDir())
	base := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(uiLine, "UI と API: ")), "/")
	at := &commonv1.SourceSpec{Location: "fake", Ref: ref}
	if _, err := uiv1connect.NewClusterServiceClient(http.DefaultClient, base+"/api").StartCluster(t.Context(), connect.NewRequest(&uiv1.StartClusterRequest{
		Pins: map[string]*commonv1.SourceSpec{"kubernetes": at, "etcd": at},
	})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-api.building:
	case <-time.After(10 * time.Second):
		t.Fatal("the build did not start")
	}
}

// バックエンドは、強制終了した前のバックエンドがビルドの途中のまま残したコンポーネントを、始まるときにビルドの失敗にする。残すと、止まって
// いるのに動いている側に数えられ、データを初期化できない。動いているコンポーネントは止めない。
func TestServeBackendBoxFinishesAbandonedBuilds(t *testing.T) {
	catalog, err := catalogfake.New(catalogfake.ControlPlane()...)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := process.New(process.Config{Dir: t.TempDir(), Catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	api, err := agent.New(agent.Config{Components: controlPlane, Runtime: runtime})
	if err != nil {
		t.Fatal(err)
	}
	if err := api.MarkBuildRunning(t.Context(), "etcd"); err != nil {
		t.Fatal(err)
	}

	uiLine, _, _ := startBackendBox(t, api, t.TempDir())
	base := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(uiLine, "UI と API: ")), "/")
	client := uiv1connect.NewClusterServiceClient(http.DefaultClient, base+"/api")
	res, err := client.GetStatus(t.Context(), connect.NewRequest(&uiv1.GetStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range res.Msg.GetComponents() {
		want := domain.BuildNone
		if c.GetComponent() == "etcd" {
			want = domain.BuildFailed
		}
		if c.GetBuild() != string(want) || (c.GetBuildError() != "") != (want == domain.BuildFailed) {
			t.Errorf("%s: build %q (%q), want %q", c.GetComponent(), c.GetBuild(), c.GetBuildError(), want)
		}
	}
	if st, err := api.State(t.Context(), "etcd"); err != nil || st != domain.StateFailed {
		t.Errorf("state of etcd = %q, %v, want %q", st, err, domain.StateFailed)
	}
}

// バックエンドは、強制終了した前のバックエンドが記録の途中のまま残したトレースを、始まるときに、途中で終わったものとして完了する。
func TestServeBackendBoxFinishesInterruptedTraces(t *testing.T) {
	workDir := t.TempDir()
	store, err := tracestorefile.New(filepath.Join(workDir, "traces"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.Create(t.Context(), domain.TraceHeader{StartedAt: time.Now().Add(-time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	api, err := agent.New(agent.Config{Components: controlPlane, Runtime: controlPlaneRuntime()})
	if err != nil {
		t.Fatal(err)
	}
	uiLine, _, _ := startBackendBox(t, api, workDir)

	base := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(uiLine, "UI と API: ")), "/")
	traces := uiv1connect.NewTraceServiceClient(http.DefaultClient, base+"/api")
	res, err := traces.ListTraces(t.Context(), connect.NewRequest(&uiv1.ListTracesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if list := res.Msg.GetTraces(); len(list) != 1 || list[0].GetId() != string(id) || !list[0].GetFinished() || !list[0].GetInterrupted() {
		t.Errorf("ListTraces = %v, want %s finished as interrupted", list, id)
	}
}

// バックエンドのコンテナは、UI と API と、コンポーネントを置かないこのコンテナのエージェントの API を受け付け、コンポーネントは
// それを置いたコンテナのエージェント越しに読む。
func TestServeBackendBox(t *testing.T) {
	api, err := agent.New(agent.Config{Components: controlPlane, Runtime: controlPlaneRuntime()})
	if err != nil {
		t.Fatal(err)
	}
	uiLine, agentLine, backend := startBackendBox(t, api, t.TempDir())

	base := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(uiLine, "UI と API: ")), "/")
	expectControlPlane(t, base, len(catalogfake.ControlPlane()))
	// 記録は、コンテナのエージェント越しの追跡の方式で組み立てる。起動する前は、動いているコンポーネントがないので断る。
	traces := uiv1connect.NewTraceServiceClient(http.DefaultClient, base+"/api")
	if _, err := traces.StartRecording(t.Context(), connect.NewRequest(&uiv1.StartRecordingRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition ||
		!strings.Contains(err.Error(), "no running components") {
		t.Errorf("StartRecording before start = %v, want failed_precondition with no running components", err)
	}
	// スナップショットも、コンテナのエージェント越しに組み立てる。起動する前は、止めるコンポーネントがないので断る。
	snaps := uiv1connect.NewSnapshotServiceClient(http.DefaultClient, base+"/api")
	if _, err := snaps.TakeSnapshot(t.Context(), connect.NewRequest(&uiv1.TakeSnapshotRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition ||
		!strings.Contains(err.Error(), "no running components") {
		t.Errorf("TakeSnapshot before start = %v, want failed_precondition with no running components", err)
	}

	agentAddr := strings.TrimSpace(strings.TrimPrefix(agentLine, "エージェント: "))
	own, err := agentDialer(backend, func(string) string { return agentAddr })("backend")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := own.State(t.Context(), "etcd"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("State on the backend box's agent = %v, want ErrNotFound", err)
	}
}

// ほかのコンテナのエージェントが応えるまで待ち、応えなければ上限で諦める。
func TestWaitForAgents(t *testing.T) {
	rt := runtimefake.New(runtimefake.Component{Name: "etcd"})
	api, err := agent.New(agent.Config{Components: []domain.ComponentName{"etcd"}, Runtime: rt})
	if err != nil {
		t.Fatal(err)
	}
	addr, backend := serveBox(t, api)
	up, _, err := boxesRuntime(agentDialer(backend, func(string) string { return addr }), map[domain.ComponentName]string{"etcd": agentrpctest.Box}, agentrpctest.Box)
	if err != nil {
		t.Fatal(err)
	}
	if err := waitForAgents(t.Context(), up, []domain.ComponentName{"etcd"}, 5*time.Second, 10*time.Millisecond); err != nil {
		t.Errorf("waitForAgents with a running agent: %v", err)
	}
	down, _, err := boxesRuntime(agentDialer(backend, func(string) string { return "127.0.0.1:1" }), map[domain.ComponentName]string{"etcd": agentrpctest.Box}, agentrpctest.Box)
	if err != nil {
		t.Fatal(err)
	}
	if err := waitForAgents(t.Context(), down, []domain.ComponentName{"etcd"}, 100*time.Millisecond, 10*time.Millisecond); err == nil {
		t.Error("waitForAgents succeeded without an agent")
	}
}

// 模擬する Node のコンテナがなければ Pod は動かさず、あればそのコンテナのサンドボックスで動かす。
func TestNodePods(t *testing.T) {
	var dialed []string
	dial := func(box string) (agent.SandboxAPI, error) {
		dialed = append(dialed, box)
		return agenttest.NewSandboxes(), nil
	}
	if pods, err := nodePods("", "", dial, "/k"); err != nil || pods != nil || len(dialed) != 0 {
		t.Errorf("no node box: %v, %v, dialed %v; want nil without dialing", pods, err, dialed)
	}
	if pods, err := nodePods("kube-proxy-0", "192.168.107.5", dial, "/k"); err != nil || pods == nil || !slices.Equal(dialed, []string{"kube-proxy-0"}) {
		t.Errorf("node box: %v, %v, dialed %v; want a simulator on kube-proxy-0", pods, err, dialed)
	}
	broken := errors.New("no route")
	if _, err := nodePods("kube-proxy-0", "192.168.107.5", func(string) (agent.SandboxAPI, error) { return nil, broken }, "/k"); !errors.Is(err, broken) {
		t.Errorf("dial fails: err = %v, want %v", err, broken)
	}
}

// fakeResolver は、名前ごとに決めた IP を返す hostResolver。
type fakeResolver map[string][]string

func (r fakeResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	addrs, ok := r[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	return addrs, nil
}

func TestNodeOfBox(t *testing.T) {
	r := fakeResolver{"node-0": {"fd00::5", "192.168.107.5"}, "v6-only": {"fd00::6"}}
	tests := []struct {
		name    string
		box     string
		want    simulatedNode
		wantErr bool
	}{
		{name: "no node box", box: "", want: simulatedNode{}},
		{name: "first IPv4 and the pod CIDR", box: "node-0", want: simulatedNode{ip: "192.168.107.5", podCIDR: nodePodCIDR}},
		{name: "no IPv4", box: "v6-only", wantErr: true},
		{name: "unknown box", box: "missing", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := nodeOfBox(t.Context(), r, tt.box)
			if (err != nil) != tt.wantErr {
				t.Fatalf("nodeOfBox(%q) error = %v, want error %v", tt.box, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("nodeOfBox(%q) = %+v, want %+v", tt.box, got, tt.want)
			}
		})
	}
}

// Service へのアクセスの観測は、模擬する Node のコンテナに置いたコンポーネントのエージェントにだけアタッチする。Node のコンテナが
// なければどこにもアタッチしない。
func TestNodeAgents(t *testing.T) {
	proxy, etcd := &agent.Agent{}, &agent.Agent{}
	agents := map[domain.ComponentName]agent.API{"kube-proxy": proxy, "etcd": etcd}
	boxes := map[domain.ComponentName]string{"kube-proxy": "node-box", "etcd": "etcd-box"}
	got := nodeAgents(agents, boxes, "node-box")
	if len(got) != 1 || got["kube-proxy"] != agent.API(proxy) {
		t.Errorf("nodeAgents = %v, want only kube-proxy", got)
	}
	if got := nodeAgents(agents, boxes, ""); len(got) != 0 {
		t.Errorf("nodeAgents without a node box = %v, want none", got)
	}
}
