package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	correlationbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	gitlineinfo "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/git"
	kubenodes "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/nodesimulator/kubernetes"
	kubesubmitter "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/kubernetes"
	kubetypes "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objecttypesource/kubernetes"
	kubewatcher "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectwatcher/kubernetes"
	probebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
	sourcebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// testWriter は、ログをテストのログに流す。
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// useFakes は、選んで使う拡張点をすべてフェイク実装にする -use。
func useFakes() map[string]string {
	return map[string]string{
		"sourcefetcher":        Fake,
		"componentcatalog":     Fake,
		"sourcecatalog":        Fake,
		"componentruntime":     Fake,
		"flagdocsource":        Fake,
		"featuregatesource":    Fake,
		"kinddefinitionsource": Fake,
		"flagdefinitionsource": Fake,
		"docssource":           Fake,
		"objecttypesource":     Fake,
		"objectsubmitter":      Fake,
		"objectwatcher":        Fake,
		"nodesimulator":        Fake,
		"leaseremover":         Fake,
		"tracestore":           Fake,
		"sourceedits":          Fake,
		"goalstore":            Fake,
	}
}

func startApp(t *testing.T, use map[string]string) string {
	t.Helper()
	return startAppWith(t, options{workDir: t.TempDir(), use: use})
}

// startAppWith は、opts で組み立てて動かし、UI と API の URL を返す。
func startAppWith(t *testing.T, opts options) string {
	t.Helper()
	return startAppWithLog(t, opts, slog.New(slog.NewTextHandler(testWriter{t}, nil)))
}

// startAppWithLog は、startAppWith と同じものを、ログを log に出して動かす。
func startAppWithLog(t *testing.T, opts options, log *slog.Logger) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ln, err := listenLoopback("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a, err := newApp(ctx, opts, ln, log)
	if err != nil {
		t.Fatal(err)
	}
	go a.server.Serve(ln)
	t.Cleanup(func() {
		cancel()
		a.server.Close()
		a.api.Wait()
		<-a.relay
		if err := a.Close(); err != nil {
			t.Error(err)
		}
	})
	return "http://" + a.address
}

// フェイク実装だけでも組み立てられ、UI と API が答える。
func TestAppWithFakes(t *testing.T) {
	expectControlPlane(t, startApp(t, useFakes()), len(catalogfake.ControlPlane()))
}

// 指定がなければ本物の実装（git、builtin の定義、子プロセス）を組み立てる。組み立てるだけでは、ソースの取得も
// ビルドもしない。
func TestAppWithRealImplementationsByDefault(t *testing.T) {
	for point, want := range map[string]string{
		"sourcefetcher":    "git",
		"componentcatalog": componentbuiltin.Name,
		"sourcecatalog":    sourcebuiltin.Name,
		"componentruntime": process.Name,
	} {
		if got, err := registryDefault(point); err != nil || got != want {
			t.Errorf("default %s = %q, %v; want %q", point, got, err, want)
		}
	}
	expectControlPlane(t, startApp(t, nil), len(componentbuiltin.ControlPlane()))
}

func registryDefault(point string) (string, error) {
	switch point {
	case "sourcefetcher":
		return sourceFetchers.defaultName()
	case "componentcatalog":
		return componentCatalogs.defaultName()
	case "sourcecatalog":
		return sourceCatalogs.defaultName()
	default:
		return componentRuntimes.defaultName()
	}
}

// expectControlPlane は、UI の API が want 個のコンポーネントを返すことを確かめる。
func expectControlPlane(t *testing.T, base string, want int) {
	t.Helper()
	client := uiv1connect.NewClusterServiceClient(http.DefaultClient, base+"/api")
	resp, err := client.GetStatus(t.Context(), connect.NewRequest(&uiv1.GetStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Msg.GetComponents(); len(got) != want {
		t.Fatalf("components = %v, want %d", got, want)
	}
}

// 起動ボタン（StartCluster）の結果は、cluster-progress のイベントで同じストリームに届く。
func TestStartReportsProgressOverEventStream(t *testing.T) {
	base := startApp(t, useFakes())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	events := uiv1connect.NewEventServiceClient(http.DefaultClient, base+"/api")
	stream, err := events.WatchEvents(ctx, connect.NewRequest(&uiv1.WatchEventsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	cluster := uiv1connect.NewClusterServiceClient(http.DefaultClient, base+"/api")
	if _, err := cluster.StartCluster(ctx, connect.NewRequest(&uiv1.StartClusterRequest{})); err != nil {
		t.Fatalf("start: %v", err)
	}
	for stream.Receive() {
		if stream.Msg().GetEvent().GetKind() == "cluster-progress" {
			return
		}
	}
	t.Fatalf("no cluster-progress event: %v", stream.Err())
}

func TestListensOnLocalhostOnly(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:0", ":0", "192.0.2.1:0", "example.com:80"} {
		if ln, err := listenLoopback(addr); err == nil {
			ln.Close()
			t.Errorf("listenLoopback(%q) succeeded", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:0", "localhost:0"} {
		ln, err := listenLoopback(addr)
		if err != nil {
			t.Errorf("listenLoopback(%q): %v", addr, err)
			continue
		}
		ln.Close()
	}
}

// 実装を足す形のテスト: 登録だけで選べ、フェイク実装以外が1つならそれがデフォルトになる。
func TestRegistrySelection(t *testing.T) {
	r := newRegistry[port.Builder]("selection-test")
	env := Env{}
	if _, err := r.Select(env, nil); err == nil {
		t.Error("Select succeeded with nothing registered")
	}
	r.Register(Fake, func(Env) (port.Builder, error) { return nil, nil })
	if _, err := r.defaultName(); err != nil {
		t.Errorf("only the fake: %v", err)
	}
	r.Register("a", func(Env) (port.Builder, error) { return nil, nil })
	if n, err := r.defaultName(); err != nil || n != "a" {
		t.Errorf("fake and one real = %q, %v; want a", n, err)
	}
	r.Register("b", func(Env) (port.Builder, error) { return nil, nil })
	if _, err := r.defaultName(); err == nil {
		t.Error("two real implementations without -use were accepted")
	}
	if _, err := r.Select(env, map[string]string{"selection-test": "b"}); err != nil {
		t.Errorf("explicit choice: %v", err)
	}
	if _, err := r.Select(env, map[string]string{"selection-test": "zzz"}); err == nil {
		t.Error("unknown name was accepted")
	}
	defer func() {
		if recover() == nil {
			t.Error("duplicate registration did not panic")
		}
	}()
	r.Register("a", func(Env) (port.Builder, error) { return nil, nil })
}

func TestUseFlag(t *testing.T) {
	if _, err := parseOptions([]string{"-use", "sourcefetcher=fake", "-workdir", t.TempDir()}, io.Discard); err != nil {
		t.Errorf("valid -use: %v", err)
	}
	for _, bad := range []string{"nothing", "nosuchpoint=fake", "sourcefetcher=nosuch"} {
		if _, err := parseOptions([]string{"-use", bad}, io.Discard); err == nil {
			t.Errorf("-use %q was accepted", bad)
		}
	}
}

// 追跡の方式は、フェイク実装と Delve と（Linux では）eBPF が登録される。作るだけでは dlv も eBPF も動かさない。
// Linux では本物の実装が2つになるので、指定がなければ選べない（-use tracer=<名前> を求める）。
func TestTracerRegistry(t *testing.T) {
	want := []string{"delve", Fake}
	if runtime.GOOS == "linux" {
		want = []string{"delve", "ebpf", Fake}
	}
	if got := tracers.Names(); !slices.Equal(got, want) {
		t.Errorf("tracers = %v, want %v", got, want)
	}
	tr, err := tracers.Select(Env{}, nil)
	if runtime.GOOS == "linux" {
		if err == nil {
			t.Errorf("default tracer is %T, want an error asking for -use tracer=<name>", tr)
		}
		tr, err = tracers.Select(Env{}, map[string]string{"tracer": "delve"})
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tr.(*delve.Tracer); !ok {
		t.Errorf("tracer is %T, want *delve.Tracer", tr)
	}
	if _, err := tracers.Select(Env{}, map[string]string{"tracer": Fake}); err != nil {
		t.Errorf("-use tracer=fake: %v", err)
	}
}

// デバッガは、フェイク実装と Delve が登録され、指定がなければ Delve を選ぶ（作るだけでは dlv を動かさない）。
func TestDebuggerRegistry(t *testing.T) {
	if got := debuggers.Names(); !slices.Equal(got, []string{"delve", Fake}) {
		t.Errorf("debuggers = %v, want [delve fake]", got)
	}
	d, err := debuggers.Select(Env{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.(*delve.Debugger); !ok {
		t.Errorf("default debugger is %T, want *delve.Debugger", d)
	}
	if _, err := debuggers.Select(Env{}, map[string]string{"debugger": Fake}); err != nil {
		t.Errorf("-use debugger=fake: %v", err)
	}
}

// 関連付けのルールは、フェイク実装と組み込みのルールが登録され、指定がなければ組み込みのルールの組を選ぶ。
// ダンプの取り方は、フェイク実装と、Linux では gcore が登録される（コンテナのエージェントが -use dumper= で選ぶ）。
func TestDumperRegistry(t *testing.T) {
	want := []string{Fake}
	if runtime.GOOS == "linux" {
		want = []string{Fake, "gcore"}
	}
	if got := dumpers.Names(); !slices.Equal(got, want) {
		t.Errorf("dumpers = %v, want %v", got, want)
	}
	if _, err := dumpers.Select(Env{}, map[string]string{"dumper": Fake}); err != nil {
		t.Errorf("-use dumper=fake: %v", err)
	}
}

// ダンプの開き方は dlv core が登録される（コンテナのエージェントが -use dumpopener= で選ぶ）。作るだけでは dlv を動かさない。
func TestDumpOpenerRegistry(t *testing.T) {
	if got := dumpOpeners.Names(); !slices.Equal(got, []string{"delve"}) {
		t.Errorf("dumpOpeners = %v, want [delve]", got)
	}
	o, err := dumpOpeners.Select(Env{}, map[string]string{"dumpopener": "delve"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := o.(*delve.CoreOpener); !ok {
		t.Errorf("-use dumpopener=delve gave %T, want *delve.CoreOpener", o)
	}
}

func TestCorrelationRuleRegistry(t *testing.T) {
	if got := correlationRules.Names(); !slices.Equal(got, []string{correlationbuiltin.Name, Fake}) {
		t.Errorf("correlation rules = %v, want [builtin fake]", got)
	}
	rules, err := correlationRules.Select(Env{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 定義のルールと、Service へのアクセスをつなぐコードのルール（service-access と pod-endpoint）。
	if want := len(correlationbuiltin.Definitions()) + 2; len(rules) != want {
		t.Errorf("default correlation rules = %d rules, want the %d built-in ones", len(rules), want)
	}
	if fake, err := correlationRules.Select(Env{}, map[string]string{"correlationrule": Fake}); err != nil || len(fake) != 1 {
		t.Errorf("-use correlationrule=fake: %d rules, %v", len(fake), err)
	}
}

// 観測する箇所の定義は、フェイク実装と組み込みの定義が登録され、指定がなければ組み込みの定義を選ぶ。
func TestProbeCatalogRegistry(t *testing.T) {
	if got := probeCatalogs.Names(); !slices.Equal(got, []string{probebuiltin.Name, Fake}) {
		t.Errorf("probe catalogs = %v, want [%s %s]", got, probebuiltin.Name, Fake)
	}
	c, err := probeCatalogs.Select(Env{WorkDir: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.(*probebuiltin.Catalog); !ok {
		t.Errorf("default probe catalog is %T, want *probebuiltin.Catalog", c)
	}
	if _, err := probeCatalogs.Select(Env{}, map[string]string{"probecatalog": Fake}); err != nil {
		t.Errorf("-use probecatalog=fake: %v", err)
	}
}

// 周辺情報の取得元は、フェイク実装と git が登録され、指定がなければ git を選ぶ（作るだけでは git も通信も動かさない）。
func TestLineInfoSourceRegistry(t *testing.T) {
	if got := lineInfoSources.Names(); !slices.Equal(got, []string{Fake, gitlineinfo.Name}) {
		t.Errorf("lineInfoSources = %v, want [fake git]", got)
	}
	s, err := lineInfoSources.Select(Env{WorkDir: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(*gitlineinfo.Source); !ok {
		t.Errorf("default line info source is %T, want *git.Source", s)
	}
	if _, err := lineInfoSources.Select(Env{}, map[string]string{"lineinfosource": Fake}); err != nil {
		t.Errorf("-use lineinfosource=fake: %v", err)
	}
}

// オブジェクトの種類と送信と変更の受け取りは、フェイク実装と client-go が登録され、指定がなければ client-go を選ぶ
// （作るだけではクラスタに接続しない）。
func TestObjectRegistries(t *testing.T) {
	if got := objectTypeSources.Names(); !slices.Equal(got, []string{Fake, kubetypes.Name}) {
		t.Errorf("objectTypeSources = %v, want [fake kubernetes]", got)
	}
	if got := objectSubmitters.Names(); !slices.Equal(got, []string{Fake, kubesubmitter.Name}) {
		t.Errorf("objectSubmitters = %v, want [fake kubernetes]", got)
	}
	env := Env{WorkDir: t.TempDir()}
	src, err := objectTypeSources.Select(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := src.(*kubetypes.TypeSource); !ok {
		t.Errorf("default object type source is %T, want *kubernetes.TypeSource", src)
	}
	sub, err := objectSubmitters.Select(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sub.(*kubesubmitter.Submitter); !ok {
		t.Errorf("default object submitter is %T, want *kubernetes.Submitter", sub)
	}
	if _, err := objectTypeSources.Select(env, map[string]string{"objecttypesource": Fake}); err != nil {
		t.Errorf("-use objecttypesource=fake: %v", err)
	}
	if _, err := objectSubmitters.Select(env, map[string]string{"objectsubmitter": Fake}); err != nil {
		t.Errorf("-use objectsubmitter=fake: %v", err)
	}
	// 記録の起点の namespace は、送信先の実装が答えられれば、それにそろえる（Issue #948）。
	for name, want := range map[string]bool{kubesubmitter.Name: true, Fake: false} {
		opts := options{use: map[string]string{"objecttypesource": Fake, "objectsubmitter": name}}
		submitter, err := objectSubmitters.Select(env, opts.use)
		if err != nil {
			t.Fatal(err)
		}
		api, err := newObjectAPI(env, opts, submitter)
		if err != nil {
			t.Fatal(err)
		}
		if got := api.Namespaces != nil; got != want {
			t.Errorf("objectsubmitter=%s: resolves namespaces = %v, want %v", name, got, want)
		}
	}
	// 種類を読む実装が httpapi.KindDescriber を満たすときだけ、種類の説明を返せる（Issue #1068）。
	for name, want := range map[string]bool{kubetypes.Name: true, Fake: false} {
		api, err := newObjectAPI(env, options{use: map[string]string{"objecttypesource": name}}, sub)
		if err != nil {
			t.Fatal(err)
		}
		if got := api.Descriptions != nil; got != want {
			t.Errorf("objecttypesource=%s: describes kinds = %v, want %v", name, got, want)
		}
	}
	// 追跡の重さを測るときの変更の受け取りも、同じ kubeconfig を読む。
	if got := objectWatchers.Names(); !slices.Equal(got, []string{Fake, kubewatcher.Name}) {
		t.Errorf("objectWatchers = %v, want [fake kubernetes]", got)
	}
	watcher, err := objectWatchers.Select(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := watcher.(*kubewatcher.ObjectWatcher); !ok {
		t.Errorf("default object watcher is %T, want *kubernetes.ObjectWatcher", watcher)
	}
	if _, err := objectWatchers.Select(env, map[string]string{"objectwatcher": Fake}); err != nil {
		t.Errorf("-use objectwatcher=fake: %v", err)
	}
	// Node の模擬も同じ kubeconfig を読む。
	nodes, err := nodeSimulators.Select(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := nodes.(*kubenodes.NodeSimulator); !ok {
		t.Errorf("default node simulator is %T, want *kubernetes.NodeSimulator", nodes)
	}
	if _, err := nodeSimulators.Select(env, map[string]string{"nodesimulator": Fake}); err != nil {
		t.Errorf("-use nodesimulator=fake: %v", err)
	}
}

// 定義へのジャンプは、フェイク実装と gopls が登録され、指定がなければ gopls を選ぶ（作るだけでは gopls を動かさない）。
func TestCodeNavigatorRegistry(t *testing.T) {
	if got := codeNavigators.Names(); !slices.Equal(got, []string{Fake, "gopls"}) {
		t.Errorf("codeNavigators = %v, want [fake gopls]", got)
	}
	newNavigator, err := codeNavigators.Select(Env{WorkDir: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 参照先の Go のバージョンが分からない作業ツリーでは作らない（gopls に渡す Go がない）。バージョンがあるときは
	// register_codenavigator_gopls_test.go で確かめる。
	if _, err := newNavigator(t.TempDir()); err == nil || !strings.Contains(err.Error(), "Go version") {
		t.Errorf("default code navigator without a Go version: err = %v", err)
	}
	newFake, err := codeNavigators.Select(Env{}, map[string]string{"codenavigator": Fake})
	if err != nil {
		t.Fatalf("-use codenavigator=fake: %v", err)
	}
	if _, err := newFake(""); err != nil {
		t.Errorf("fake code navigator: %v", err)
	}
}

// closeRecorder は、Close を呼ばれたかを覚える実行環境。ほかのメソッドは、埋め込んだ実行環境が答える（nil なら呼ばれない前提）。
type closeRecorder struct {
	port.ComponentRuntime
	closed bool
}

func (c *closeRecorder) Close() error {
	c.closed = true
	return nil
}

// クラスタの組み立てが実行環境を選んだあとで失敗したら、実行環境を閉じる（成功したときだけ app に渡す）。
func TestNewClusterClosesTheRuntimeOnFailure(t *testing.T) {
	use := useFakes()
	use["nodesimulator"] = "no-such-implementation"
	runtime := &closeRecorder{}
	env := Env{WorkDir: t.TempDir(), Use: use}
	if _, err := newCluster(t.Context(), env, options{workDir: env.WorkDir, use: use, runtime: runtime}); err == nil {
		t.Fatal("newCluster succeeded, want the error of selecting the node simulator")
	}
	if !runtime.closed {
		t.Error("the runtime was not closed")
	}
}
