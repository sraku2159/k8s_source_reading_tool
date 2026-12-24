package agentrpc

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	agentv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1"
)

// スナップショットの計画、スナップショット、通知は、行き帰りで同じ値に戻る。
func TestCaptureRoundTrip(t *testing.T) {
	capture := domain.Capture{
		ID: "c1", Component: "kube-controller-manager", PID: 42, Function: "main.f", Goroutine: 7,
		At: at, Paused: 1500 * time.Microsecond, DiskUsage: 29 << 20,
		Binary: "1:42", BinaryDiskUsage: 149 << 20, Missing: true,
	}
	plans := []domain.CapturePlan{
		{},
		{Targets: []domain.CaptureTarget{{Function: "main.f", Limit: 3}, {Function: "main.g", Limit: 1}}, MaxBytes: 2 << 30},
	}
	for _, p := range plans {
		if got := capturePlanFromProto(capturePlanToProto(p)); !reflect.DeepEqual(got, p) {
			t.Errorf("plan round trip = %+v, want %+v", got, p)
		}
	}
	for _, c := range []domain.Capture{{}, capture} {
		if got := captureFromProto(captureToProto(c)); !reflect.DeepEqual(got, c) {
			t.Errorf("capture round trip = %+v, want %+v", got, c)
		}
	}
	if got := capturesFromProto(capturesToProto([]domain.Capture{capture})); !reflect.DeepEqual(got, []domain.Capture{capture}) {
		t.Errorf("captures round trip = %+v", got)
	}
	events := []domain.CaptureEvent{
		{Kind: domain.CaptureTaken, At: at, Capture: capture},
		{Kind: domain.CaptureSkipped, At: at, Function: "main.f", Goroutine: 7, Reason: domain.CaptureOverBudget},
		{Kind: domain.CaptureSkipped, At: at, Function: "main.f", Goroutine: 8, Reason: domain.CaptureFailed, Err: "clone failed"},
		{Kind: domain.CapturePaused, At: at},
		{Kind: domain.CaptureResumed, At: at},
	}
	for _, e := range events {
		pe, err := captureEventToProto(e)
		if err != nil {
			t.Fatalf("captureEventToProto(%+v): %v", e, err)
		}
		got, err := captureEventFromProto(pe)
		if err != nil || !reflect.DeepEqual(got, e) {
			t.Errorf("event round trip = %+v, %v, want %+v", got, err, e)
		}
	}
}

func TestCaptureUnknownValues(t *testing.T) {
	if _, err := captureEventToProto(domain.CaptureEvent{Kind: "bogus"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("unknown kind: got %v, want ErrInvalidArgument", err)
	}
	if _, err := captureEventToProto(domain.CaptureEvent{Kind: domain.CaptureSkipped, Reason: "bogus"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("unknown reason: got %v, want ErrInvalidArgument", err)
	}
	if _, err := captureEventFromProto(&agentv1.CaptureEvent{}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("event without a kind: got %v, want ErrInvalidArgument", err)
	}
	bad := &agentv1.CaptureEvent{Kind: &agentv1.CaptureEvent_Skipped{Skipped: &agentv1.CaptureSkip{Reason: 99}}}
	if _, err := captureEventFromProto(bad); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("unknown enum reason: got %v, want ErrInvalidArgument", err)
	}
}
