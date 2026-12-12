package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/sse"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// stubCluster は httpapi.Cluster の、呼ばれたことを覚えるだけの実装。
type stubCluster struct {
	mu      sync.Mutex
	started chan map[domain.SourceName]domain.SourceSpec
	release chan struct{}
	stops   int
	stopErr error
}

func newStub() *stubCluster {
	return &stubCluster{started: make(chan map[domain.SourceName]domain.SourceSpec, 4), release: make(chan struct{})}
}

func (c *stubCluster) Start(ctx context.Context, pins map[domain.SourceName]domain.SourceSpec) ([]domain.PreparedSource, error) {
	c.started <- pins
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
	return []usecase.ComponentStateEvent{{Component: "etcd", State: "running"}}, nil
}
func (c *stubCluster) Sources() []usecase.ComponentSource { return nil }

const port = "8765"

type fixture struct {
	srv     *httptest.Server
	cluster *stubCluster
	events  *sse.Publisher
	server  *httpapi.Server
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	f := &fixture{cluster: newStub(), events: sse.New()}
	var err error
	f.server, err = httpapi.New(httpapi.Config{
		Cluster:   f.cluster,
		Events:    f.events.Handler(),
		Publisher: f.events,
		UI:        fstest.MapFS{"index.html": {Data: []byte("<html>index</html>")}, "assets/app.js": {Data: []byte("js")}},
		Port:      port,
		Context:   ctx,
	})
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

// do は、Host と Origin を指定してリクエストを送る。空なら、その欄は送らない。
func (f *fixture) do(t *testing.T, method, path, host, origin, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, f.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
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
			resp := f.do(t, http.MethodGet, "/api/cluster/status", c.host, c.origin, "")
			if resp.StatusCode != c.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, c.want)
			}
		})
	}
	// 検査は状態を変える操作にも効く。
	resp := f.do(t, http.MethodPost, "/api/cluster/start", "localhost:"+port, "https://evil.example", "")
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin start: status = %d, want 403", resp.StatusCode)
	}
	select {
	case <-f.cluster.started:
		t.Error("a forbidden request started the cluster")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestStartPassesPinsAndIsNotReentrant(t *testing.T) {
	f := newFixture(t)
	host := "localhost:" + port
	resp := f.do(t, http.MethodPost, "/api/cluster/start", host, "http://"+host,
		`{"pins":{"kubernetes":{"location":"/src/k8s","workingTree":true}}}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("start: status = %d, want 202", resp.StatusCode)
	}
	select {
	case pins := <-f.cluster.started:
		want := domain.SourceSpec{Location: "/src/k8s", WorkingTree: true}
		if pins["kubernetes"] != want {
			t.Errorf("pins = %+v, want kubernetes: %+v", pins, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start was not called")
	}
	// 進行中の操作があるあいだは、重ねて始めない。
	for _, p := range []string{"/api/cluster/start", "/api/cluster/stop"} {
		if resp := f.do(t, http.MethodPost, p, host, "", ""); resp.StatusCode != http.StatusConflict {
			t.Errorf("%s while busy: status = %d, want 409", p, resp.StatusCode)
		}
	}
}

func TestStartRejectsBadJSON(t *testing.T) {
	f := newFixture(t)
	resp := f.do(t, http.MethodPost, "/api/cluster/start", "localhost:"+port, "", "{")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
}

func TestStartRejectsUnknownFields(t *testing.T) {
	f := newFixture(t)
	resp := f.do(t, http.MethodPost, "/api/cluster/start", "localhost:"+port, "", `{"pin":{}}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", resp.StatusCode)
	}
}

func TestStatus(t *testing.T) {
	f := newFixture(t)
	resp := f.do(t, http.MethodGet, "/api/cluster/status", "localhost:"+port, "", "")
	var got struct {
		Components []struct{ Component, State string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Components) != 1 || got.Components[0].Component != "etcd" || got.Components[0].State != "running" {
		t.Errorf("status = %+v", got)
	}
}

func TestEventsAreStreamedByKind(t *testing.T) {
	f := newFixture(t)
	resp := f.do(t, http.MethodGet, "/api/events", "localhost:"+port, "", "")
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if _, err := f.events.Publish(context.Background(), domain.UIEventComponentState, []byte(`{"component":"etcd"}`)); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("stream closed before the event")
			}
			if l == "event: component-state" {
				return
			}
		case <-deadline:
			t.Fatal("no component-state event")
		}
	}
}

// 手順に入る前の失敗も、UI には cluster-progress の失敗として届く。
func TestFailedOperationIsPublished(t *testing.T) {
	f := newFixture(t)
	f.cluster.stopErr = errors.New("boom")
	host := "localhost:" + port
	resp := f.do(t, http.MethodGet, "/api/events", host, "", "")
	if r := f.do(t, http.MethodPost, "/api/cluster/stop", host, "", ""); r.StatusCode != http.StatusAccepted {
		t.Fatalf("stop: status = %d, want 202", r.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sawEvent := false
	for sc.Scan() {
		line := sc.Text()
		if line == "event: cluster-progress" {
			sawEvent = true
		}
		if sawEvent && strings.HasPrefix(line, "data: ") {
			if !strings.Contains(line, `"status":"failed"`) || !strings.Contains(line, "boom") {
				t.Fatalf("event = %s, want a failed stop with the reason", line)
			}
			return
		}
	}
	t.Fatalf("no failure event: %v", sc.Err())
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
	if resp := f.do(t, http.MethodGet, "/api/nothing", host, "", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown API path: status = %d, want 404", resp.StatusCode)
	}
}

func TestUIBeforeBuild(t *testing.T) {
	ctx := t.Context()
	s, err := httpapi.New(httpapi.Config{Cluster: newStub(), Events: sse.New().Handler(), Publisher: sse.New(), UI: fstest.MapFS{}, Port: port, Context: ctx})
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
