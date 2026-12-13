package file

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/traceproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
)

// TestProtoRoundTrip は、版 4 の変換で、変換して戻した値が元と reflect.DeepEqual で等しいことを確かめる。
func TestProtoRoundTrip(t *testing.T) {
	header, steps, values, result := sampleTrace()
	at := time.Date(2026, 12, 13, 1, 2, 3, 4, time.UTC)

	for _, h := range []domain.TraceHeader{header, {}} {
		p, err := traceproto.HeaderToProto(h)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := traceproto.HeaderFromProto(p); err != nil || !reflect.DeepEqual(got, h) {
			t.Errorf("header round trip = %#v, %v, want %#v", got, err, h)
		}
	}
	lost := domain.Step{ID: "lost-1", Component: "kube-apiserver", Time: at, Lost: 7}
	for _, s := range append(steps, lost, domain.Step{}) {
		if got := traceproto.StepFromProto(traceproto.StepToProto(s)); !reflect.DeepEqual(got, s) {
			t.Errorf("step round trip = %#v, want %#v", got, s)
		}
	}
	for _, v := range append(values, domain.StepValues{}) {
		if got := valuesFromProto(valuesLineToProto("s", v)); !reflect.DeepEqual(got, v) {
			t.Errorf("values round trip = %#v, want %#v", got, v)
		}
	}
	for _, m := range append(sampleMarks(), domain.SnapshotMark{}) {
		if got := traceproto.SnapshotMarkFromProto(traceproto.SnapshotMarkToProto(m)); !reflect.DeepEqual(got, m) {
			t.Errorf("mark round trip = %#v, want %#v", got, m)
		}
	}
	for _, m := range append(sampleRestarts(), domain.RestartMark{}) {
		if got := traceproto.RestartMarkFromProto(traceproto.RestartMarkToProto(m)); !reflect.DeepEqual(got, m) {
			t.Errorf("restart round trip = %#v, want %#v", got, m)
		}
	}
	full := result
	full.Merges = []domain.MergeGroup{
		{Steps: []domain.StepID{"s1", "s2"}, Key: domain.CorrelationKey{Kind: domain.KeyWorkqueueKey, Value: "default/sample"}},
		{Steps: []domain.StepID{"s3"}},
	}
	full.Uncorrelated = []domain.StepID{"lost-1"}
	full.Unrelated = []domain.StepID{"lease-1"}
	full.Captures = []domain.CaptureMark{
		{Capture: "kube-controller-manager-1-1", Component: "kube-controller-manager", Function: "pkg.f", Goroutine: 21,
			At: time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC), Paused: 3 * time.Millisecond, Step: "s1"},
		{Capture: "kube-controller-manager-2-2", Component: "kube-controller-manager", Function: "pkg.f", Goroutine: 22},
	}
	full.CaptureSkips = []domain.CaptureSkipMark{
		{Component: "kube-controller-manager", Function: "pkg.f", Goroutine: 23,
			At: time.Date(2026, 12, 13, 15, 0, 1, 0, time.UTC), Reason: domain.CaptureOverBudget, Step: "s3"},
	}
	for _, r := range []domain.TraceResult{result, full, {}} {
		if got := traceproto.ResultFromProto(traceproto.ResultToProto(r)); !reflect.DeepEqual(got, r) {
			t.Errorf("result round trip = %#v, want %#v", got, r)
		}
	}
}

func TestUnknownOperation(t *testing.T) {
	m := meta{Header: domain.TraceHeader{Object: domain.SubmittedObject{Operation: "patch"}}}
	if _, err := metaToProto(m); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("metaToProto(patch) = %v, want ErrInvalidArgument", err)
	}
	p := &tracev1.Meta{Header: &tracev1.Header{Object: &tracev1.SubmittedObject{Operation: tracev1.Operation(99)}}}
	if _, err := metaFromProto(p); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("metaFromProto(99) = %v, want ErrInvalidArgument", err)
	}
}
