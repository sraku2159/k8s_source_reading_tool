package httpapi_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	capturefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/connecterr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	coreport "github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func (f *fixture) captureClient() uiv1connect.CaptureServiceClient {
	return uiv1connect.NewCaptureServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

// takenCaptures は、kube-controller-manager の goroutine 9 と 12 が syncDeployment の入口に当たったスナップショットを
// 2つ取った Capturer を返す。goroutine 9 の呼び出し元には、まだ開いていない値 r1 がある。
func takenCaptures(t *testing.T) *capturefake.Capturer {
	t.Helper()
	kcm := domain.Process{Component: "kube-controller-manager", PID: 30}
	worker := domain.Frame{Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).processNextWorkItem", File: "pkg/controller/deployment/deployment_controller.go", Line: 495}
	key := domain.Value{Name: "key", Type: "string", Text: `"default/web"`}
	dc := domain.Value{Name: "dc", Type: "*deployment.DeploymentController", Ref: "r1"}
	c := capturefake.New(capturefake.Process{Process: kcm, Functions: []string{syncDeployment}, Goroutines: []capturefake.Goroutine{
		{Goroutine: domain.Goroutine{ID: 9, Current: worker, Start: "k8s.io/apimachinery/pkg/util/wait.JitterUntil"}, Stack: []domain.Frame{worker},
			Values: []domain.FrameValues{{Args: []domain.Value{dc, key}}},
			Refs:   map[domain.ValueRef]domain.Value{"r1": {Name: "dc", Type: "*deployment.DeploymentController", Children: []domain.Value{{Name: "queue", Type: "workqueue.TypedRateLimitingInterface"}}}}},
		{Goroutine: domain.Goroutine{ID: 1, Current: domain.Frame{Function: "main.main"}, Start: "runtime.main"}, Stack: []domain.Frame{{Function: "main.main"}}},
	}})
	s, err := c.Capture(t.Context(), kcm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	if err := s.SetPlan(t.Context(), domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: syncDeployment, Limit: 3}}}); err != nil {
		t.Fatal(err)
	}
	c.Hit(kcm, syncDeployment, 9)
	c.Hit(kcm, syncDeployment, 12)
	return c
}

// countingStore は、スナップショットを開いた回数と閉じた回数を数える port.CaptureStore。
type countingStore struct {
	coreport.CaptureStore
	mu             sync.Mutex
	opened, closed int
	// closeDelay は、閉じるのにかかる時間（コンテナのエージェントに閉じさせる往復と、dlv が終わるのを待つ時間）。
	closeDelay time.Duration
}

func (s *countingStore) Open(ctx context.Context, id domain.CaptureID) (coreport.SnapshotView, error) {
	v, err := s.CaptureStore.Open(ctx, id)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.opened++
	s.mu.Unlock()
	return countingCaptureView{SnapshotView: v, s: s}, nil
}

// List は、2つ目のバイナリがもう残っていないことにして返す。
func (s *countingStore) List(ctx context.Context) ([]domain.Capture, error) {
	list, err := s.CaptureStore.List(ctx)
	if len(list) == 2 {
		list[0].Binary, list[0].BinaryDiskUsage = "1:42", 149<<20
		list[1].Missing = true
	}
	return list, err
}

func (s *countingStore) counts() (opened, closed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opened, s.closed
}

type countingCaptureView struct {
	coreport.SnapshotView
	s *countingStore
}

func (v countingCaptureView) Close(ctx context.Context) error {
	time.Sleep(v.s.closeDelay)
	v.s.mu.Lock()
	v.s.closed++
	v.s.mu.Unlock()
	return v.SnapshotView.Close(ctx)
}

// スナップショットは、取った時刻の古い順に並び、goroutine の一覧、入口に当たった goroutine のスタックと値、まだ開いて
// いない値の順に見られ、そのあいだ1回だけ開く。消すと、開いたスナップショットを閉じて目録から除き、そのあとの要求は
// not_found。
func TestCaptureService(t *testing.T) {
	store := &countingStore{CaptureStore: takenCaptures(t)}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Snapshots.Captures = store }).captureClient()
	ctx := t.Context()

	list, err := client.ListCaptures(ctx, connect.NewRequest(&uiv1.ListCapturesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	cs := list.Msg.GetCaptures()
	if len(cs) != 2 || cs[0].GetGoroutine() != 9 || cs[1].GetGoroutine() != 12 {
		t.Fatalf("captures = %v, want goroutine 9 then 12", cs)
	}
	first := cs[0]
	if first.GetId() == "" || first.GetComponent() != "kube-controller-manager" || first.GetPid() != 30 || first.GetFunction() != syncDeployment ||
		first.GetAt() == nil || first.GetPaused().AsDuration() <= 0 || first.GetDiskUsage() != 1<<20 {
		t.Errorf("first capture = %v, want every field of the capture", first)
	}
	if first.GetBinaryDiskUsage() != 149<<20 || first.GetMissing() || !cs[1].GetMissing() {
		t.Errorf("captures = %v, want the binary of the first and the second missing", cs)
	}
	id := first.GetId()

	gs, err := client.ListCaptureGoroutines(ctx, connect.NewRequest(&uiv1.ListCaptureGoroutinesRequest{CaptureId: id}))
	if err != nil {
		t.Fatal(err)
	}
	if got := gs.Msg.GetGoroutines(); len(got) != 2 || got[0].GetId() != 1 || got[1].GetId() != 9 || got[1].GetCurrent().GetFunction() != syncDeployment {
		t.Errorf("goroutines = %v, want 1 and 9 in order, 9 at the entry of syncDeployment", got)
	}

	stack, err := client.GetCaptureStack(ctx, connect.NewRequest(&uiv1.GetCaptureStackRequest{CaptureId: id, Goroutine: first.GetGoroutine()}))
	if err != nil {
		t.Fatal(err)
	}
	if fr := stack.Msg.GetFrames(); len(fr) != 2 || fr[0].GetFunction() != syncDeployment || fr[1].GetLine() != 495 {
		t.Errorf("frames = %v, want syncDeployment then the worker", fr)
	}
	vals := stack.Msg.GetValues()
	if len(vals) != 2 || len(vals[1].GetArgs()) != 2 || vals[1].GetArgs()[0].GetRef() != "r1" || vals[1].GetArgs()[1].GetText() != `"default/web"` {
		t.Fatalf("values = %v, want dc (ref r1) and key in the caller", vals)
	}

	loaded, err := client.LoadCaptureValue(ctx, connect.NewRequest(&uiv1.LoadCaptureValueRequest{CaptureId: id, Ref: "r1"}))
	if err != nil {
		t.Fatal(err)
	}
	if ch := loaded.Msg.GetValue().GetChildren(); len(ch) != 1 || ch[0].GetName() != "queue" {
		t.Errorf("loaded value = %v, want the queue field", loaded.Msg.GetValue())
	}
	if opened, _ := store.counts(); opened != 1 {
		t.Errorf("opened the capture %d times, want once", opened)
	}

	for name, call := range map[string]func() error{
		"unknown goroutine": func() error {
			_, err := client.GetCaptureStack(ctx, connect.NewRequest(&uiv1.GetCaptureStackRequest{CaptureId: id, Goroutine: 99}))
			return err
		},
		"unknown ref": func() error {
			_, err := client.LoadCaptureValue(ctx, connect.NewRequest(&uiv1.LoadCaptureValueRequest{CaptureId: id, Ref: "nope"}))
			return err
		},
		"unknown capture": func() error {
			_, err := client.ListCaptureGoroutines(ctx, connect.NewRequest(&uiv1.ListCaptureGoroutinesRequest{CaptureId: "nope"}))
			return err
		},
	} {
		if err := call(); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("%s: %v, want not_found", name, err)
		}
	}

	if _, err := client.DeleteCapture(ctx, connect.NewRequest(&uiv1.DeleteCaptureRequest{Id: id})); err != nil {
		t.Fatal(err)
	}
	if _, closed := store.counts(); closed != 1 {
		t.Errorf("closed %d captures after deleting, want 1", closed)
	}
	list, err = client.ListCaptures(ctx, connect.NewRequest(&uiv1.ListCapturesRequest{}))
	if err != nil || len(list.Msg.GetCaptures()) != 1 || list.Msg.GetCaptures()[0].GetId() == id {
		t.Errorf("ListCaptures after delete = %v, %v, want only the second capture", list, err)
	}
	if _, err := client.ListCaptureGoroutines(ctx, connect.NewRequest(&uiv1.ListCaptureGoroutinesRequest{CaptureId: id})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("ListCaptureGoroutines after delete = %v, want not_found", err)
	}
	if _, err := client.DeleteCapture(ctx, connect.NewRequest(&uiv1.DeleteCaptureRequest{Id: id})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("second DeleteCapture = %v, want not_found", err)
	}
}

// 項目が欠けていれば invalid_argument。スナップショットの操作がなければ、一覧は空、ほかは failed_precondition。
func TestCaptureServiceInvalid(t *testing.T) {
	ctx := t.Context()
	configured := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Snapshots.Captures = takenCaptures(t) }).captureClient()
	none := newFixture(t).captureClient()
	type call struct {
		name string
		do   func() error
		want connect.Code
	}
	calls := []call{
		{"delete without id", func() error {
			_, err := configured.DeleteCapture(ctx, connect.NewRequest(&uiv1.DeleteCaptureRequest{}))
			return err
		}, connect.CodeInvalidArgument},
		{"goroutines without capture_id", func() error {
			_, err := configured.ListCaptureGoroutines(ctx, connect.NewRequest(&uiv1.ListCaptureGoroutinesRequest{}))
			return err
		}, connect.CodeInvalidArgument},
		{"stack of goroutine 0", func() error {
			_, err := configured.GetCaptureStack(ctx, connect.NewRequest(&uiv1.GetCaptureStackRequest{CaptureId: "fake-capture-1"}))
			return err
		}, connect.CodeInvalidArgument},
		{"value without ref", func() error {
			_, err := configured.LoadCaptureValue(ctx, connect.NewRequest(&uiv1.LoadCaptureValueRequest{CaptureId: "fake-capture-1"}))
			return err
		}, connect.CodeInvalidArgument},
		{"delete without captures", func() error {
			_, err := none.DeleteCapture(ctx, connect.NewRequest(&uiv1.DeleteCaptureRequest{Id: "fake-capture-1"}))
			return err
		}, connect.CodeFailedPrecondition},
		{"goroutines without captures", func() error {
			_, err := none.ListCaptureGoroutines(ctx, connect.NewRequest(&uiv1.ListCaptureGoroutinesRequest{CaptureId: "fake-capture-1"}))
			return err
		}, connect.CodeFailedPrecondition},
	}
	for _, c := range calls {
		err := c.do()
		if connect.CodeOf(err) != c.want {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		// エラーの種類の名前は、HTTP を通ってもエラーのメタデータに残る（画面はこれで見分ける）。
		if c.want != connect.CodeFailedPrecondition {
			continue
		}
		var ce *connect.Error
		if !errors.As(err, &ce) {
			t.Errorf("%s: %T, want *connect.Error", c.name, err)
		} else if name := ce.Meta().Get(connecterr.Header); name != "not-ready" {
			t.Errorf("%s: %s = %q, want %q", c.name, connecterr.Header, name, "not-ready")
		}
	}
	list, err := none.ListCaptures(ctx, connect.NewRequest(&uiv1.ListCapturesRequest{}))
	if err != nil || len(list.Msg.GetCaptures()) != 0 {
		t.Errorf("ListCaptures without captures = %v, %v, want empty", list, err)
	}
}

// バックエンドを終えるとき、開いたスナップショットを閉じ終えるまで Wait が待つ。待たずにプロセスが終わると、コンテナに
// dlv core と伸ばしたコアダンプが残る（#975）。
func TestWaitClosesOpenCaptures(t *testing.T) {
	store := &countingStore{CaptureStore: takenCaptures(t), closeDelay: 50 * time.Millisecond}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	f := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Context, c.Snapshots.Captures = ctx, store })
	client := f.captureClient()
	list, err := client.ListCaptures(t.Context(), connect.NewRequest(&uiv1.ListCapturesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list.Msg.GetCaptures() {
		if _, err := client.ListCaptureGoroutines(t.Context(), connect.NewRequest(&uiv1.ListCaptureGoroutinesRequest{CaptureId: c.GetId()})); err != nil {
			t.Fatal(err)
		}
	}
	stop()
	f.server.Wait()
	if opened, closed := store.counts(); opened != 2 || closed != 2 {
		t.Errorf("after Wait: opened %d and closed %d captures, want 2 and 2", opened, closed)
	}
}
