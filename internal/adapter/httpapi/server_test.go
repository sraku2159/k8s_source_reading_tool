package httpapi_test

import (
	"bufio"
	"context"
	"errors"
	"google.golang.org/protobuf/proto"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"connectrpc.com/connect"

	componentcatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/eventrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	objectsubmitterfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/fake"
	objecttypesourcefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objecttypesource/fake"
	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	coreport "github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// stubCluster は httpapi.Cluster の、呼ばれたことを覚えるだけの実装。
type stubCluster struct {
	mu      sync.Mutex
	started chan domain.StartSpec
	release chan struct{}
	stops   int
	stopErr error
	sources []usecase.ComponentSource
	// notRestored は NotRestored が返すもの。
	notRestored []usecase.RestoreProblem
	// lastStarted は LastStarted が返すもの。
	lastStarted usecase.LastStart
	// rebuilt は Rebuild に渡された名前と設定値。rebuildErr があればすぐに返し、なければ release まで待つ。
	rebuilt    chan rebuildCall
	rebuildErr error
	// restarting は Restarting が返すもの。
	restarting atomic.Bool
}

type rebuildCall struct {
	name     domain.ComponentName
	settings domain.Settings
	// edit は RebuildEdited に渡したバージョン。Rebuild なら空。
	edit domain.EditVersionID
}

func newStub() *stubCluster {
	return &stubCluster{
		started: make(chan domain.StartSpec, 4),
		release: make(chan struct{}),
		rebuilt: make(chan rebuildCall, 4),
	}
}

func (c *stubCluster) Start(ctx context.Context, spec domain.StartSpec) ([]domain.PreparedSource, error) {
	c.started <- spec
	select {
	case <-c.release:
	case <-ctx.Done():
	}
	return nil, nil
}

func (c *stubCluster) Stop(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stops++
	return c.stopErr
}
func (c *stubCluster) ResetData(context.Context) error { return nil }
func (c *stubCluster) Status(context.Context) ([]usecase.ComponentStateEvent, error) {
	return []usecase.ComponentStateEvent{{Component: "etcd", State: "running", Time: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC), Edit: "e1",
		LaunchArgs: &usecase.LaunchArgsEvent{Mode: "fitted",
			Adjustments: []usecase.ArgAdjustmentEvent{{Action: "added", Arg: "--a=1", Reason: "why"}},
			Undecided:   []usecase.UndecidedArgsEvent{{Action: "kept", Args: []string{"--b"}, Reason: "no help", Cause: "timed-out"}},
			Settings:    &usecase.SettingsEvent{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"A": false}}}}}, nil
}
func (c *stubCluster) Sources() []usecase.ComponentSource { return c.sources }

func (c *stubCluster) LastStarted() usecase.LastStart { return c.lastStarted }

func (c *stubCluster) NotRestored() []usecase.RestoreProblem { return c.notRestored }

func (c *stubCluster) Restarting() bool { return c.restarting.Load() }

func (c *stubCluster) Rebuild(ctx context.Context, name domain.ComponentName, settings domain.Settings) (domain.Process, error) {
	return c.rebuild(ctx, rebuildCall{name: name, settings: settings})
}

func (c *stubCluster) RebuildEdited(ctx context.Context, name domain.ComponentName, settings domain.Settings, edit domain.EditVersionID) (domain.Process, error) {
	return c.rebuild(ctx, rebuildCall{name: name, settings: settings, edit: edit})
}

func (c *stubCluster) rebuild(ctx context.Context, call rebuildCall) (domain.Process, error) {
	name := call.name
	c.rebuilt <- call
	if c.rebuildErr != nil {
		return domain.Process{}, c.rebuildErr
	}
	select {
	case <-c.release:
	case <-ctx.Done():
	}
	return domain.Process{Component: name, PID: 1}, nil
}

// stubSettings は httpapi.SettingsView のフェイク。どの名前にも report と err を返す。
type stubSettings struct {
	report usecase.ComponentSettingsReport
	err    error
}

func (s *stubSettings) Get(context.Context, domain.ComponentName) (usecase.ComponentSettingsReport, error) {
	return s.report, s.err
}

const port = "8765"

type fixture struct {
	srv       *httptest.Server
	cluster   *stubCluster
	settings  *stubSettings
	logs      *stubLogs
	objects   *objecttypesourcefake.Source
	submitter *objectsubmitterfake.Submitter
	traces    *tracestorefake.Store
	events    *eventrpc.Publisher
	server    *httpapi.Server
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, nil)
}

// newFixtureWith は送信先を submitter に差し替えた fixture を返す。nil ならフェイクの送信先を使う。opts は、サーバーを作る
// 前に設定を変える（記録の操作を足すときなど）。
func newFixtureWith(t *testing.T, submitter coreport.ObjectSubmitter, opts ...func(*httpapi.Config)) *fixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	f := &fixture{cluster: newStub(), settings: &stubSettings{}, logs: newStubLogs(), objects: objecttypesourcefake.New(), submitter: objectsubmitterfake.New(), traces: tracestorefake.New(), events: eventrpc.New(eventrpc.Config{})}
	if submitter == nil {
		submitter = f.submitter
	}
	var err error
	catalog, err := componentcatalogfake.New(
		domain.ComponentDefinition{Name: "etcd"},
		domain.ComponentDefinition{
			Name:        "kube-apiserver",
			DependsOn:   []domain.ComponentName{"etcd"},
			Connections: []domain.Connection{{To: "etcd", Label: "watch"}},
		},
		// 定義だけで足した試験用のコンポーネントも全体図に出る（拡張性の受入条件）。
		domain.ComponentDefinition{
			Name:        "test-component",
			DependsOn:   []domain.ComponentName{"kube-apiserver"},
			Connections: []domain.Connection{{To: "kube-apiserver"}},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	// テストは f.traces に書き、サーバーはそれを開き直したものから読む（保存してから開き直しても同じに読める。
	// 拡張性の受入条件のうち API の部分）。
	sources, err := sourcecatalogfake.New(
		domain.SourceDefinition{Name: "kubernetes", Default: domain.SourceSpec{Location: "https://example.com/k8s", Ref: "v1.36.0"}},
		domain.SourceDefinition{Name: "etcd", Follow: &domain.DependencyRule{From: "kubernetes", Reader: "kubernetes", Name: "etcd", Location: "https://example.com/etcd", RefPrefix: "v"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	cfg := httpapi.Config{
		Cluster: httpapi.ClusterConfig{
			Operations: f.cluster, Components: catalog, SourceCatalog: sources,
			Settings: f.settings, Logs: f.logs, LogHeartbeat: 20 * time.Millisecond,
		},
		Objects:   httpapi.ObjectConfig{Types: f.objects, Submitter: submitter},
		Recording: httpapi.RecordingConfig{Traces: f.traces.Reopen()},
		Events:    httpapi.EventConfig{Handler: f.events, Publisher: f.events},
		UI:        fstest.MapFS{"index.html": {Data: []byte("<html>index</html>")}, "assets/app.js": {Data: []byte("js")}},
		Port:      port,
		Context:   ctx,
	}
	for _, o := range opts {
		o(&cfg)
	}
	f.server, err = httpapi.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.srv = httptest.NewServer(f.server.Handler())
	t.Cleanup(func() {
		close(f.cluster.release)
		cancel()
		f.server.Wait()
		f.srv.Close()
	})
	return f
}

// requiredConfig は、要る項目だけをフェイク実装で埋めた設定を返す。
func requiredConfig(t *testing.T, components coreport.ComponentCatalog) httpapi.Config {
	t.Helper()
	events := eventrpc.New(eventrpc.Config{})
	return httpapi.Config{
		Cluster:   httpapi.ClusterConfig{Operations: newStub(), Components: components, Settings: &stubSettings{}, Logs: newStubLogs()},
		Objects:   httpapi.ObjectConfig{Types: objecttypesourcefake.New(), Submitter: objectsubmitterfake.New()},
		Recording: httpapi.RecordingConfig{Traces: tracestorefake.New()},
		Events:    httpapi.EventConfig{Handler: events, Publisher: events},
		UI:        fstest.MapFS{},
		Port:      port,
		Context:   t.Context(),
	}
}

// 要る項目が1つでも欠けていれば、作るときに断り、欠けている項目の名前を出す。
func TestNewRequiresTheseInputs(t *testing.T) {
	if _, err := httpapi.New(requiredConfig(t, failingCatalog{})); err != nil {
		t.Fatalf("New with only the required inputs: %v", err)
	}
	for name, drop := range map[string]func(*httpapi.Config){
		"Cluster.Operations": func(c *httpapi.Config) { c.Cluster.Operations = nil },
		"Cluster.Components": func(c *httpapi.Config) { c.Cluster.Components = nil },
		"Cluster.Settings":   func(c *httpapi.Config) { c.Cluster.Settings = nil },
		"Cluster.Logs":       func(c *httpapi.Config) { c.Cluster.Logs = nil },
		"Objects.Types":      func(c *httpapi.Config) { c.Objects.Types = nil },
		"Objects.Submitter":  func(c *httpapi.Config) { c.Objects.Submitter = nil },
		"Recording.Traces":   func(c *httpapi.Config) { c.Recording.Traces = nil },
		"Events.Handler":     func(c *httpapi.Config) { c.Events.Handler = nil },
		"Events.Publisher":   func(c *httpapi.Config) { c.Events.Publisher = nil },
		"UI":                 func(c *httpapi.Config) { c.UI = nil },
		"Port":               func(c *httpapi.Config) { c.Port = "" },
		"Context":            func(c *httpapi.Config) { c.Context = nil },
	} {
		cfg := requiredConfig(t, failingCatalog{})
		drop(&cfg)
		if _, err := httpapi.New(cfg); err == nil || !strings.Contains(err.Error(), name+" is required") {
			t.Errorf("New without %s: err = %v, want it to name the input", name, err)
		}
	}
}

// hostRewriter は、リクエストの Host を、待ち受けているポート（port）の localhost にする。
// httptest のポートは毎回変わるので、Host の検査を通すために使う。
type hostRewriter struct{ next http.RoundTripper }

func (h hostRewriter) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = "localhost:" + port
	return h.next.RoundTrip(r)
}

func (f *fixture) httpClient() *http.Client {
	return &http.Client{Transport: hostRewriter{next: f.srv.Client().Transport}}
}

// clusterClient と eventsClient は、UI と同じく生成したクライアントで API を呼ぶ。
func (f *fixture) clusterClient() uiv1connect.ClusterServiceClient {
	return uiv1connect.NewClusterServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

func (f *fixture) eventsClient() uiv1connect.EventServiceClient {
	return uiv1connect.NewEventServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

const statusPath = httpapi.APIPrefix + "/" + uiv1connect.ClusterServiceName + "/GetStatus"

// do は、Host と Origin を指定して、Connect のプロトコル（JSON）でリクエストを送る。空なら、そのヘッダーは送らない。
func (f *fixture) do(t *testing.T, method, path, host, origin, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, f.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestHostAndOriginAreChecked(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		name         string
		host, origin string
		want         int
	}{
		{"localhost", "localhost:" + port, "", 200},
		{"127.0.0.1", "127.0.0.1:" + port, "", 200},
		{"ipv6 loopback", "[::1]:" + port, "", 200},
		{"same origin", "localhost:" + port, "http://localhost:" + port, 200},
		{"dns rebinding host", "evil.example:" + port, "", 403},
		{"other port", "localhost:9999", "", 403},
		{"no port", "localhost", "", 403},
		{"other site origin", "localhost:" + port, "https://evil.example", 403},
		{"other port origin", "localhost:" + port, "http://localhost:9999", 403},
		{"null origin", "localhost:" + port, "null", 403},
		{"lookalike origin", "localhost:" + port, "http://localhost.evil.example:" + port, 403},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp := f.do(t, http.MethodPost, statusPath, c.host, c.origin, "{}")
			if resp.StatusCode != c.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, c.want)
			}
		})
	}
	// 検査は状態を変える操作と、イベントのストリームにも効く。
	for _, method := range []string{"StartCluster", "StopCluster", "ResetData"} {
		path := httpapi.APIPrefix + "/" + uiv1connect.ClusterServiceName + "/" + method
		if resp := f.do(t, http.MethodPost, path, "localhost:"+port, "https://evil.example", "{}"); resp.StatusCode != http.StatusForbidden {
			t.Errorf("cross-origin %s: status = %d, want 403", method, resp.StatusCode)
		}
	}
	watchPath := httpapi.APIPrefix + "/" + uiv1connect.EventServiceName + "/WatchEvents"
	if resp := f.do(t, http.MethodPost, watchPath, "evil.example:"+port, "", "{}"); resp.StatusCode != http.StatusForbidden {
		t.Errorf("WatchEvents from another host: status = %d, want 403", resp.StatusCode)
	}
	select {
	case <-f.cluster.started:
		t.Error("a forbidden request started the cluster")
	case <-time.After(100 * time.Millisecond):
	}
	f.cluster.mu.Lock()
	defer f.cluster.mu.Unlock()
	if f.cluster.stops != 0 {
		t.Error("a forbidden request stopped the cluster")
	}
}

func TestStartPassesPinsAndIsNotReentrant(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	client := f.clusterClient()
	_, err := client.StartCluster(ctx, connect.NewRequest(&uiv1.StartClusterRequest{
		Pins:          map[string]*commonv1.SourceSpec{"kubernetes": {Location: "/src/k8s", WorkingTree: true}},
		ComponentPins: map[string]*commonv1.SourceSpec{"kube-scheduler": {Ref: "v1.35.0"}},
		LaunchMode:    uiv1.LaunchMode_LAUNCH_MODE_FITTED,
		ResetData:     true,
		ResetSettings: []string{"kube-proxy"},
	}))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	select {
	case spec := <-f.cluster.started:
		pins := spec.Pins
		if spec.Launch != domain.LaunchFitted {
			t.Errorf("launch = %q, want %q", spec.Launch, domain.LaunchFitted)
		}
		if want := []domain.ComponentName{"kube-proxy"}; !slices.Equal(spec.ResetSettings, want) {
			t.Errorf("ResetSettings = %v, want %v", spec.ResetSettings, want)
		}
		if !spec.ResetData {
			t.Error("ResetData = false, want true")
		}
		want := domain.SourceSpec{Location: "/src/k8s", WorkingTree: true}
		if len(pins.Sources) != 1 || pins.Sources["kubernetes"] != want {
			t.Errorf("pins = %+v, want kubernetes: %+v", pins, want)
		}
		if len(pins.Components) != 1 || pins.Components["kube-scheduler"] != (domain.SourceSpec{Ref: "v1.35.0"}) {
			t.Errorf("component pins = %+v, want kube-scheduler at v1.35.0", pins.Components)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start was not called")
	}
	// 進行中の操作があるあいだは、重ねて始めない。
	_, errStart := client.StartCluster(ctx, connect.NewRequest(&uiv1.StartClusterRequest{}))
	_, errStop := client.StopCluster(ctx, connect.NewRequest(&uiv1.StopClusterRequest{}))
	_, errReset := client.ResetData(ctx, connect.NewRequest(&uiv1.ResetDataRequest{}))
	for name, err := range map[string]error{"start": errStart, "stop": errStop, "reset-data": errReset} {
		if connect.CodeOf(err) != connect.CodeAborted {
			t.Errorf("%s while busy: err = %v, want aborted", name, err)
		}
	}
}

func TestStartWithoutPinsUsesDefaults(t *testing.T) {
	f := newFixture(t)
	resp := f.do(t, http.MethodPost, httpapi.APIPrefix+"/"+uiv1connect.ClusterServiceName+"/StartCluster", "localhost:"+port, "", "{}")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	select {
	case spec := <-f.cluster.started:
		if len(spec.Pins.Sources) != 0 || len(spec.Pins.Components) != 0 || spec.Launch != "" {
			t.Errorf("spec = %+v, want none", spec)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start was not called")
	}
}

// 知らない渡し方は、起動せずに断る。
func TestStartRejectsUnknownLaunchMode(t *testing.T) {
	f := newFixture(t)
	_, err := f.clusterClient().StartCluster(t.Context(), connect.NewRequest(&uiv1.StartClusterRequest{LaunchMode: 99}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("err = %v, want invalid_argument", err)
	}
}

func TestStartRejectsBadJSON(t *testing.T) {
	f := newFixture(t)
	resp := f.do(t, http.MethodPost, httpapi.APIPrefix+"/"+uiv1connect.ClusterServiceName+"/StartCluster", "localhost:"+port, "", "{")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
	select {
	case <-f.cluster.started:
		t.Error("a malformed request started the cluster")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestStatus(t *testing.T) {
	f := newFixture(t)
	resp, err := f.clusterClient().GetStatus(t.Context(), connect.NewRequest(&uiv1.GetStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	got := resp.Msg.GetComponents()
	if len(got) != 1 || got[0].GetComponent() != "etcd" || got[0].GetState() != "running" || got[0].GetEdit() != "e1" ||
		!got[0].GetTime().AsTime().Equal(time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("status = %v", got)
	}
	want := &uiv1.LaunchArgs{Mode: "fitted",
		Adjustments: []*uiv1.ArgAdjustment{{Action: "added", Arg: "--a=1", Reason: "why"}},
		Undecided:   []*uiv1.UndecidedArgs{{Action: "kept", Args: []string{"--b"}, Reason: "no help", Cause: "timed-out"}},
		Settings:    &commonv1.Settings{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"A": false}}}
	if args := got[0].GetLaunchArgs(); !proto.Equal(args, want) {
		t.Errorf("launch arguments = %v, want %v", args, want)
	}
}

func TestStatusTellsTheOperationInProgress(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	client := f.clusterClient()
	operation := func() string {
		t.Helper()
		resp, err := client.GetStatus(ctx, connect.NewRequest(&uiv1.GetStatusRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return resp.Msg.GetOperation()
	}
	if got := operation(); got != "" {
		t.Fatalf("operation before start = %q, want empty", got)
	}
	if _, err := client.StartCluster(ctx, connect.NewRequest(&uiv1.StartClusterRequest{})); err != nil {
		t.Fatalf("start: %v", err)
	}
	// StartCluster が返った時点で、起動が終わるまで start が見える（Start が呼ばれる前も含む）。
	if got := operation(); got != "start" {
		t.Errorf("operation right after StartCluster = %q, want start", got)
	}
	select {
	case <-f.cluster.started:
	case <-time.After(5 * time.Second):
		t.Fatal("Start was not called")
	}
	if got := operation(); got != "start" {
		t.Errorf("operation while starting = %q, want start", got)
	}
}

// 画面から始めた操作がなくても、バックエンドがコンポーネントを起動し直しているあいだは、それを進行中の操作として返す。画面から始めた
// 操作があれば、そちらを返す。
func TestStatusTellsThatTheBackendIsRestartingAComponent(t *testing.T) {
	f := newFixture(t)
	client := f.clusterClient()
	expect := func(want string) {
		t.Helper()
		resp, err := client.GetStatus(t.Context(), connect.NewRequest(&uiv1.GetStatusRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if got := resp.Msg.GetOperation(); got != want {
			t.Errorf("operation = %q, want %q", got, want)
		}
	}
	expect("")
	f.cluster.restarting.Store(true)
	expect("restart")
	if _, err := client.StartCluster(t.Context(), connect.NewRequest(&uiv1.StartClusterRequest{})); err != nil {
		t.Fatal(err)
	}
	expect("start")
}

func TestStatusOperationIsEmptyAfterTheOperationEnds(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	client := f.clusterClient()
	if _, err := client.StopCluster(ctx, connect.NewRequest(&uiv1.StopClusterRequest{})); err != nil {
		t.Fatalf("stop: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := client.GetStatus(ctx, connect.NewRequest(&uiv1.GetStatusRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if resp.Msg.GetOperation() == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("operation = %q after stop ended, want empty", resp.Msg.GetOperation())
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.cluster.mu.Lock()
	defer f.cluster.mu.Unlock()
	if f.cluster.stops != 1 {
		t.Errorf("stops = %d, want 1", f.cluster.stops)
	}
}

func TestListComponents(t *testing.T) {
	f := newFixture(t)
	resp, err := f.clusterClient().ListComponents(t.Context(), connect.NewRequest(&uiv1.ListComponentsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	type conn struct{ to, label string }
	type comp struct {
		name  string
		deps  []string
		conns []conn
	}
	got := commonproto.Map(resp.Msg.GetComponents(), func(c *uiv1.Component) comp {
		return comp{c.GetName(), c.GetDependsOn(), commonproto.Map(c.GetConnections(), func(x *uiv1.Connection) conn {
			return conn{x.GetTo(), x.GetLabel()}
		})}
	})
	want := []comp{
		{"etcd", nil, nil},
		{"kube-apiserver", []string{"etcd"}, []conn{{"etcd", "watch"}}},
		{"test-component", []string{"kube-apiserver"}, []conn{{"kube-apiserver", ""}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("components = %+v, want %+v", got, want)
	}
}

// failingCatalog は、定義を読めない ComponentCatalog。
type failingCatalog struct{}

func (failingCatalog) List(context.Context) ([]domain.ComponentDefinition, error) {
	return nil, errors.New("catalog broken")
}
func (failingCatalog) Get(context.Context, domain.ComponentName) (domain.ComponentDefinition, error) {
	return domain.ComponentDefinition{}, errors.New("catalog broken")
}

func TestListComponentsReportsCatalogErrors(t *testing.T) {
	s, err := httpapi.New(requiredConfig(t, failingCatalog{}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.ListComponents(t.Context(), connect.NewRequest(&uiv1.ListComponentsRequest{}))
	if err == nil || !strings.Contains(err.Error(), "catalog broken") {
		t.Errorf("err = %v, want the catalog error", err)
	}
}

func TestListSources(t *testing.T) {
	f := newFixture(t)
	f.cluster.sources = []usecase.ComponentSource{{
		Component: "kube-apiserver",
		Source: domain.PreparedSource{
			Name: "kubernetes",
			Rule: domain.SourceFollowed,
			Build: domain.BuildSource{
				Resolved:  domain.ResolvedSource{Spec: domain.SourceSpec{Location: "https://example.com/k8s", Ref: "v1.36.0"}, Commit: "abc"},
				Dir:       "/work/k8s",
				GoVersion: "1.26.2",
			},
			Dependency: &domain.DependencyEvidence{
				From:     "etcd",
				Version:  domain.DependencyVersion{Name: "k8s.io/api", Version: "v0.36.0", File: "go.mod", Line: 12},
				Expected: domain.SourceSpec{Location: "https://example.com/k8s", Ref: "v1.36.0"},
				Differs:  true,
			},
		},
	}}
	f.cluster.lastStarted = usecase.LastStart{Launch: domain.LaunchFitted, Sources: []usecase.ComponentSource{{
		Component: "etcd",
		Source:    domain.PreparedSource{Name: "etcd", Build: domain.BuildSource{Resolved: domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v3.4.13"}}}},
	}}}
	f.cluster.notRestored = []usecase.RestoreProblem{{Component: "etcd", Cause: usecase.RestoreOtherProcess, Detail: "process 7"}}
	resp, err := f.clusterClient().ListSources(t.Context(), connect.NewRequest(&uiv1.ListSourcesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if want := (&uiv1.RestoreProblem{Component: "etcd", Cause: "other-process", Detail: "process 7"}); len(resp.Msg.GetNotRestored()) != 1 || !proto.Equal(resp.Msg.GetNotRestored()[0], want) {
		t.Errorf("not restored = %v, want %v", resp.Msg.GetNotRestored(), want)
	}
	if last := resp.Msg.GetLastStarted(); len(last) != 1 || last[0].GetComponent() != "etcd" || last[0].GetSource().GetBuild().GetResolved().GetSpec().GetRef() != "v3.4.13" {
		t.Errorf("last started = %v, want etcd v3.4.13", last)
	}
	if got := resp.Msg.GetLastLaunchMode(); got != uiv1.LaunchMode_LAUNCH_MODE_FITTED {
		t.Errorf("last launch mode = %v, want fitted", got)
	}
	got := resp.Msg.GetSources()
	if len(got) != 1 {
		t.Fatalf("sources = %v, want 1", got)
	}
	s := got[0]
	if s.GetComponent() != "kube-apiserver" || s.GetSource().GetName() != "kubernetes" || s.GetSource().GetRule() != "followed" ||
		s.GetSource().GetBuild().GetResolved().GetCommit() != "abc" || s.GetSource().GetBuild().GetGoVersion() != "1.26.2" ||
		s.GetSource().GetDependency().GetVersion().GetLine() != 12 || !s.GetSource().GetDependency().GetDiffers() ||
		s.GetSource().GetDependency().GetExpected().GetRef() != "v1.36.0" {
		t.Errorf("source = %v", s)
	}
}

// 指定しなければ使う参照先は、デフォルトを持つソースだけを返す。依存に従うソースは、起動するまで決まらない。
func TestListSourcesDefaults(t *testing.T) {
	f := newFixture(t)
	resp, err := f.clusterClient().ListSources(t.Context(), connect.NewRequest(&uiv1.ListSourcesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	got := resp.Msg.GetDefaults()
	if len(got) != 1 || got["kubernetes"].GetRef() != "v1.36.0" {
		t.Errorf("defaults = %v, want only kubernetes at v1.36.0", got)
	}
}

// watch は、イベントのストリームを開き、Heartbeat を除いたメッセージを順にチャネルに流す。
func watch(t *testing.T, client uiv1connect.EventServiceClient) <-chan *uiv1.WatchEventsResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	stream, err := client.WatchEvents(ctx, connect.NewRequest(&uiv1.WatchEventsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	// 最初の Heartbeat が来たら、ストリームは始まっている。
	if !stream.Receive() {
		t.Fatalf("watch: %v", stream.Err())
	}
	out := make(chan *uiv1.WatchEventsResponse, 64)
	go func() {
		defer close(out)
		defer stream.Close()
		for stream.Receive() {
			if stream.Msg().GetHeartbeat() == nil {
				out <- stream.Msg()
			}
		}
	}()
	return out
}

func TestEventsAreStreamedByKind(t *testing.T) {
	f := newFixture(t)
	msgs := watch(t, f.eventsClient())
	if _, err := f.events.Publish(context.Background(), domain.UIEventComponentState, []byte(`{"component":"etcd"}`)); err != nil {
		t.Fatal(err)
	}
	m, ok := <-msgs
	if !ok {
		t.Fatal("stream closed before the event")
	}
	if e := m.GetEvent(); e.GetKind() != "component-state" || e.GetData() != `{"component":"etcd"}` {
		t.Errorf("event = %v, want the component-state event", m)
	}
}

// 手順に入る前の失敗も、UI には cluster-progress の失敗として届く。
func TestFailedOperationIsPublished(t *testing.T) {
	f := newFixture(t)
	f.cluster.stopErr = errors.New("boom")
	msgs := watch(t, f.eventsClient())
	if _, err := f.clusterClient().StopCluster(t.Context(), connect.NewRequest(&uiv1.StopClusterRequest{})); err != nil {
		t.Fatalf("stop: %v", err)
	}
	m, ok := <-msgs
	if !ok {
		t.Fatal("stream closed before the failure")
	}
	e := m.GetEvent()
	if e.GetKind() != "cluster-progress" || !strings.Contains(e.GetData(), `"status":"failed"`) || !strings.Contains(e.GetData(), "boom") {
		t.Fatalf("event = %v, want a failed stop with the reason", m)
	}
}

func TestUIIsServedWithFallbackToIndex(t *testing.T) {
	f := newFixture(t)
	host := "localhost:" + port
	for path, want := range map[string]string{"/": "index", "/assets/app.js": "js", "/overview/etcd": "index"} {
		resp := f.do(t, http.MethodGet, path, host, "", "")
		var b strings.Builder
		_, _ = bufio.NewReader(resp.Body).WriteTo(&b)
		if resp.StatusCode != 200 || !strings.Contains(b.String(), want) {
			t.Errorf("GET %s = %d %q, want 200 containing %q", path, resp.StatusCode, b.String(), want)
		}
	}
	for _, p := range []string{"/api/nothing", "/api/" + uiv1connect.ClusterServiceName + "/Nothing"} {
		if resp := f.do(t, http.MethodPost, p, host, "", "{}"); resp.StatusCode != http.StatusNotFound {
			t.Errorf("unknown API path %s: status = %d, want 404", p, resp.StatusCode)
		}
	}
}

func TestUIBeforeBuild(t *testing.T) {
	catalog, err := componentcatalogfake.New()
	if err != nil {
		t.Fatal(err)
	}
	s, err := httpapi.New(requiredConfig(t, catalog))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://localhost:"+port+"/", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}
