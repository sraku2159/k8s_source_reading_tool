package traceproto

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
)

// TestOperationRoundTrip は、操作の変換が往復で元に戻り、空の操作が UNSPECIFIED になることを確かめる。
func TestOperationRoundTrip(t *testing.T) {
	for _, op := range []domain.Operation{"", domain.OperationCreate, domain.OperationUpdate, domain.OperationDelete, domain.OperationPatch, domain.OperationApply} {
		p, err := OperationToProto(op)
		if err != nil {
			t.Fatalf("OperationToProto(%q) = %v", op, err)
		}
		if got, err := OperationFromProto(p); err != nil || got != op {
			t.Errorf("OperationFromProto(%v) = %q, %v, want %q", p, got, err, op)
		}
	}
	if p, _ := OperationToProto(""); p != tracev1.Operation_OPERATION_UNSPECIFIED {
		t.Errorf(`OperationToProto("") = %v, want UNSPECIFIED`, p)
	}
}

// TestUnknownOperation は、知らない操作が ErrUnknownOperation になり、domain のエラーを含まないことを確かめる
// （どの domain のエラーに当てるかは使う側が決めるため）。
func TestUnknownOperation(t *testing.T) {
	_, err := SubmittedObjectToProto(domain.SubmittedObject{Operation: "scale"})
	if !errors.Is(err, ErrUnknownOperation) || errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("SubmittedObjectToProto(scale) = %v, want ErrUnknownOperation only", err)
	}
	_, err = HeaderFromProto(&tracev1.Header{Object: &tracev1.SubmittedObject{Operation: tracev1.Operation(99)}})
	if !errors.Is(err, ErrUnknownOperation) {
		t.Errorf("HeaderFromProto(99) = %v, want ErrUnknownOperation", err)
	}
}

// TestHeaderAndObjectRoundTrip は、頭の情報と送信したオブジェクトが往復で元に戻ることを確かめる（ゼロ値も含む）。
func TestHeaderAndObjectRoundTrip(t *testing.T) {
	h := domain.TraceHeader{
		Object: domain.SubmittedObject{
			GVK:       domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
			Namespace: "default", Name: "sample", Operation: domain.OperationUpdate,
		},
		Settings:  map[domain.ComponentName]domain.Settings{"etcd": {Flags: map[string]string{"quota-backend-bytes": "1"}}},
		Edits:     map[domain.ComponentName]domain.EditVersionID{"kube-apiserver": "e1"},
		StartedAt: time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC),
		MissingValues: map[domain.ComponentName][]domain.MissingValue{
			"kube-scheduler": {{Probe: "scheduler-bind", Name: "parentGoroutine", Expr: "runtime.curg.parentGoid", Fact: "dwarf-field:runtime.g#parentGoid"}},
		},
	}
	for _, want := range []domain.TraceHeader{h, {Startup: []domain.ComponentName{"etcd", "kube-apiserver"}}, {Exited: []domain.ComponentName{"kube-proxy"}}, {}} {
		p, err := HeaderToProto(want)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := HeaderFromProto(p); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("header round trip = %#v, %v, want %#v", got, err, want)
		}
		o, err := SubmittedObjectToProto(want.Object)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := SubmittedObjectFromProto(o); err != nil || got != want.Object {
			t.Errorf("object round trip = %#v, %v, want %#v", got, err, want.Object)
		}
	}
}

// TestStepValuesRoundTrip は、値の変換が往復で元に戻ることを確かめる。
func TestStepValuesRoundTrip(t *testing.T) {
	v := domain.StepValues{Frames: []domain.FrameValues{{Args: []domain.Value{{Name: "key", Type: "string", Text: `"default/a"`}}}}}
	for _, want := range []domain.StepValues{v, {}} {
		if got := StepValuesFromProto(StepValuesToProto(want)); !reflect.DeepEqual(got, want) {
			t.Errorf("values round trip = %#v, want %#v", got, want)
		}
	}
}
