package agent_test

import (
	"errors"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	capturesfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// laterCaptures は、エージェントがプロセスを起動したあとでフェイク実装を作れるようにする（フェイク実装は、アタッチできる
// プロセスを作るときに受け取るので、PID が決まってから作る）。
type laterCaptures struct{ port.Captures }

type captureFixture struct {
	api  agent.API
	fake *capturesfake.Capturer
	p    domain.Process
}

const captureFunction = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"

func newCaptureFixture(t *testing.T, tr transport) captureFixture {
	t.Helper()
	later := &laterCaptures{}
	a, p := agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}), agent.Config{Captures: later})
	f := captureFixture{fake: capturesfake.New(capturesfake.Process{Process: p, Functions: []string{captureFunction}}), p: p}
	later.Captures = f.fake
	f.api = tr.via(t, a)
	return f
}

func nextCaptureEvent(t *testing.T, events <-chan domain.CaptureEvent) domain.CaptureEvent {
	t.Helper()
	select {
	case e, ok := <-events:
		if !ok {
			t.Fatal("capture events closed")
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no capture event")
	}
	return domain.CaptureEvent{}
}

// アタッチして計画を置き、入口に当たるとスナップショットが届く。スナップショットは一覧にあり、開いてスナップショットと同じ操作で読み、消せる。
func TestCaptureInTheBox(t *testing.T) { eachTransport(t, testCaptureInTheBox) }

func testCaptureInTheBox(t *testing.T, tr transport) {
	f := newCaptureFixture(t, tr)
	ctx := t.Context()
	id, err := f.api.AttachCapture(ctx, f.p)
	if err != nil {
		t.Fatalf("AttachCapture: %v", err)
	}
	if _, err := f.api.AttachCapture(ctx, f.p); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Errorf("attach twice: got %v, want ErrAlreadyExists", err)
	}
	if err := f.api.SetCapturePlan(ctx, id, domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: captureFunction, Limit: 0}}}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("SetCapturePlan with limit 0: got %v, want ErrInvalidArgument", err)
	}
	if err := f.api.SetCapturePlan(ctx, id, domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: captureFunction, Limit: 1}}, MaxBytes: 1 << 30}); err != nil {
		t.Fatalf("SetCapturePlan: %v", err)
	}
	events, err := f.api.CaptureEvents(ctx, id)
	if err != nil {
		t.Fatalf("CaptureEvents: %v", err)
	}
	f.fake.Pause(f.p)
	if e := nextCaptureEvent(t, events.C); e.Kind != domain.CapturePaused {
		t.Errorf("event = %+v, want paused", e)
	}
	f.fake.Resume(f.p)
	if e := nextCaptureEvent(t, events.C); e.Kind != domain.CaptureResumed {
		t.Errorf("event = %+v, want resumed", e)
	}
	f.fake.Hit(f.p, captureFunction, 7)
	e := nextCaptureEvent(t, events.C)
	if e.Kind != domain.CaptureTaken || e.Capture.Function != captureFunction || e.Capture.Goroutine != 7 ||
		e.Capture.Component != f.p.Component || e.Capture.PID != f.p.PID || e.Capture.Paused != time.Millisecond || e.Capture.DiskUsage == 0 {
		t.Fatalf("event = %+v, want a capture of goroutine 7", e)
	}

	list, err := f.api.ListCaptures(ctx)
	if err != nil || len(list) != 1 || list[0].ID != e.Capture.ID || !list[0].At.Equal(e.Capture.At) {
		t.Fatalf("ListCaptures = %+v, %v, want the capture %s", list, err, e.Capture.ID)
	}
	vid, err := f.api.OpenCapture(ctx, e.Capture.ID)
	if err != nil {
		t.Fatalf("OpenCapture: %v", err)
	}
	if frames, _, err := f.api.SnapshotStack(ctx, vid, 7, 0); err != nil || len(frames) == 0 || frames[0].Function != captureFunction {
		t.Errorf("SnapshotStack of the capture = %v, %v, want the entry frame first", frames, err)
	}
	if err := f.api.CloseSnapshot(ctx, vid); err != nil {
		t.Errorf("CloseSnapshot: %v", err)
	}
	if err := f.api.DeleteCapture(ctx, e.Capture.ID); err != nil {
		t.Fatalf("DeleteCapture: %v", err)
	}
	if err := f.api.DeleteCapture(ctx, e.Capture.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete twice: got %v, want ErrNotFound", err)
	}
	if _, err := f.api.OpenCapture(ctx, e.Capture.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("open a deleted capture: got %v, want ErrNotFound", err)
	}

	if err := f.api.DetachCapture(ctx, id); err != nil {
		t.Fatalf("DetachCapture: %v", err)
	}
	for range events.C {
	}
	if err := f.api.DetachCapture(ctx, id); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("detach twice: got %v, want ErrNotFound", err)
	}
	if err := f.api.SetCapturePlan(ctx, id, domain.CapturePlan{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("SetCapturePlan after detach: got %v, want ErrNotFound", err)
	}
}

// スナップショットの ID はパスの1つの要素でなければ断る。エージェントが起動していないプロセスにはアタッチしない。
func TestCaptureRejectsBadInput(t *testing.T) { eachTransport(t, testCaptureRejectsBadInput) }

func testCaptureRejectsBadInput(t *testing.T, tr transport) {
	f := newCaptureFixture(t, tr)
	ctx := t.Context()
	for _, id := range []domain.CaptureID{"", ".", "..", "../x", "a/b"} {
		if _, err := f.api.OpenCapture(ctx, id); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("OpenCapture(%q): got %v, want ErrInvalidArgument", id, err)
		}
		if err := f.api.DeleteCapture(ctx, id); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("DeleteCapture(%q): got %v, want ErrInvalidArgument", id, err)
		}
	}
	other := f.p
	other.PID++
	if _, err := f.api.AttachCapture(ctx, other); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("attach to a process the agent did not start: got %v, want ErrNotFound", err)
	}
	if _, err := f.api.CaptureEvents(ctx, "unknown"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("CaptureEvents of an unknown ID: got %v, want ErrNotFound", err)
	}
}

// スナップショットを取る仕組みのない Box では、スナップショットの操作は ErrNotReady。
func TestNoCapturesInTheBox(t *testing.T) { eachTransport(t, testNoCapturesInTheBox) }

func testNoCapturesInTheBox(t *testing.T, tr transport) {
	a, p := agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}), agent.Config{})
	api := tr.via(t, a)
	ctx := t.Context()
	if _, err := api.AttachCapture(ctx, p); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("AttachCapture: got %v, want ErrNotReady", err)
	}
	if _, err := api.ListCaptures(ctx); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("ListCaptures: got %v, want ErrNotReady", err)
	}
	if _, err := api.OpenCapture(ctx, "c1"); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("OpenCapture: got %v, want ErrNotReady", err)
	}
	if err := api.DeleteCapture(ctx, "c1"); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("DeleteCapture: got %v, want ErrNotReady", err)
	}
}

// Close はスナップショットを取る仕組みのアタッチも外す（Events が閉じる）。
func TestCloseDetachesCaptures(t *testing.T) {
	later := &laterCaptures{}
	a, p := agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}), agent.Config{Captures: later})
	later.Captures = capturesfake.New(capturesfake.Process{Process: p, Functions: []string{captureFunction}})
	ctx := t.Context()
	id, err := a.AttachCapture(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	events, err := a.CaptureEvents(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case _, ok := <-events.C:
		if ok {
			t.Error("an event after Close")
		}
	case <-time.After(5 * time.Second):
		t.Error("capture events not closed by Close")
	}
	if _, err := a.CaptureEvents(ctx, id); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("CaptureEvents after Close: got %v, want ErrNotFound", err)
	}
}
