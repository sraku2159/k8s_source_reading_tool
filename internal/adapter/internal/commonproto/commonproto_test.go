package commonproto

import (
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// roundTrip は、変換して戻した値が元と reflect.DeepEqual で等しいことを確かめる。
func roundTrip[T any](t *testing.T, name string, in T, round func(T) T) {
	t.Helper()
	if got := round(in); !reflect.DeepEqual(got, in) {
		t.Errorf("%s: round trip = %#v, want %#v", name, got, in)
	}
}

func TestRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 13, 10, 0, 0, 123, time.UTC)
	value := domain.Value{Name: "x", Type: "T", ConcreteType: "*T", Text: "{...}", Ref: "r1",
		Children: []domain.Value{{Name: "a", Type: "int", Text: "1"}, {Name: "b", Unreadable: "gone"}}}
	source := domain.ResolvedSource{
		Spec:   domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "v1.36.0", WorkingTree: true},
		Commit: "abc", RemoteURL: "https://example.invalid/k.git", WorkTree: "/src/k", Dirty: true,
	}

	roundTrip(t, "time", at, func(v time.Time) time.Time { return TimeFromProto(TimeToProto(v)) })
	roundTrip(t, "zero time", time.Time{}, func(v time.Time) time.Time { return TimeFromProto(TimeToProto(v)) })
	roundTrip(t, "ResolvedSource", source, func(v domain.ResolvedSource) domain.ResolvedSource {
		return ResolvedSourceFromProto(ResolvedSourceToProto(v))
	})
	roundTrip(t, "zero ResolvedSource", domain.ResolvedSource{}, func(v domain.ResolvedSource) domain.ResolvedSource {
		return ResolvedSourceFromProto(ResolvedSourceToProto(v))
	})
	roundTrip(t, "Settings", domain.Settings{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"G": true}},
		func(v domain.Settings) domain.Settings { return SettingsFromProto(SettingsToProto(v)) })
	roundTrip(t, "zero Settings", domain.Settings{}, func(v domain.Settings) domain.Settings { return SettingsFromProto(SettingsToProto(v)) })
	roundTrip(t, "Frames", []domain.Frame{{Function: "f", File: "a.go", Line: 3}, {}},
		func(v []domain.Frame) []domain.Frame { return FramesFromProto(FramesToProto(v)) })
	roundTrip(t, "no Frames", []domain.Frame(nil), func(v []domain.Frame) []domain.Frame { return FramesFromProto(FramesToProto(v)) })
	roundTrip(t, "Value", value, func(v domain.Value) domain.Value { return ValueFromProto(ValueToProto(v)) })
	roundTrip(t, "FrameValues", []domain.FrameValues{{Args: []domain.Value{value}}, {Locals: []domain.Value{{Name: "l"}}}, {}},
		func(v []domain.FrameValues) []domain.FrameValues { return FrameValuesFromProto(FrameValuesToProto(v)) })
}

// TestMapMakesEmptyNil は、空の並びを nil にすることを確かめる（変換して戻したときに nil で比べられるように）。
func TestMapMakesEmptyNil(t *testing.T) {
	if got := Map([]int{}, func(i int) int { return i }); got != nil {
		t.Errorf("Map(empty) = %#v, want nil", got)
	}
	if got := Map([]int{1, 2}, func(i int) int { return i * 2 }); !reflect.DeepEqual(got, []int{2, 4}) {
		t.Errorf("Map([1 2]) = %v, want [2 4]", got)
	}
}
