// Package commonproto は、api/common/v1 のメッセージと domain の型を行き来する変換を持つ
// （docs/decisions/0012-portable-formats.md の決めたこと3）。エージェントの API（agentrpc）とトレースの保存形式
// （tracestore/file）のように、同じメッセージを使うアダプターが共有する。
//
// どの変換も、ゼロ値と空の並びを nil に、nil をゼロ値に戻し、変換の前と後で reflect.DeepEqual が成り立つようにする。
package commonproto

import (
	"maps"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
)

// TimeToProto は、ゼロの時刻を nil にする（ゼロのまま戻すため）。
func TimeToProto(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// TimeFromProto は、nil をゼロの時刻にする。
func TimeFromProto(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

// CloneMap は m のコピーを返す。nil は nil のまま。
func CloneMap[K comparable, V any](m map[K]V) map[K]V {
	if m == nil {
		return nil
	}
	return maps.Clone(m)
}

// Map は、xs の各要素を f で変換した並びを返す。空の並びは nil にする。
func Map[S ~[]E, E, T any](xs S, f func(E) T) []T {
	if len(xs) == 0 {
		return nil
	}
	out := make([]T, len(xs))
	for i, x := range xs {
		out[i] = f(x)
	}
	return out
}

// SourceSpecToProto は domain.SourceSpec を変換する。
func SourceSpecToProto(s domain.SourceSpec) *commonv1.SourceSpec {
	return &commonv1.SourceSpec{Location: s.Location, Ref: s.Ref, WorkingTree: s.WorkingTree}
}

// SourceSpecFromProto は SourceSpecToProto の逆。
func SourceSpecFromProto(s *commonv1.SourceSpec) domain.SourceSpec {
	return domain.SourceSpec{Location: s.GetLocation(), Ref: s.GetRef(), WorkingTree: s.GetWorkingTree()}
}

// ResolvedSourceToProto は domain.ResolvedSource を変換する。
func ResolvedSourceToProto(r domain.ResolvedSource) *commonv1.ResolvedSource {
	return &commonv1.ResolvedSource{
		Spec:      SourceSpecToProto(r.Spec),
		Commit:    r.Commit,
		RemoteUrl: r.RemoteURL,
		WorkTree:  r.WorkTree,
		Dirty:     r.Dirty,
	}
}

// ResolvedSourceFromProto は ResolvedSourceToProto の逆。
func ResolvedSourceFromProto(r *commonv1.ResolvedSource) domain.ResolvedSource {
	return domain.ResolvedSource{
		Spec:      SourceSpecFromProto(r.GetSpec()),
		Commit:    r.GetCommit(),
		RemoteURL: r.GetRemoteUrl(),
		WorkTree:  r.GetWorkTree(),
		Dirty:     r.GetDirty(),
	}
}

// SettingsToProto は domain.Settings を変換する。
func SettingsToProto(s domain.Settings) *commonv1.Settings {
	return &commonv1.Settings{Flags: CloneMap(s.Flags), FeatureGates: CloneMap(s.FeatureGates)}
}

// SettingsFromProto は SettingsToProto の逆。
func SettingsFromProto(s *commonv1.Settings) domain.Settings {
	return domain.Settings{Flags: CloneMap(s.GetFlags()), FeatureGates: CloneMap(s.GetFeatureGates())}
}

// FrameToProto は domain.Frame を変換する。
func FrameToProto(f domain.Frame) *commonv1.Frame {
	return &commonv1.Frame{Function: f.Function, File: f.File, Line: int64(f.Line)}
}

// FrameFromProto は FrameToProto の逆。
func FrameFromProto(f *commonv1.Frame) domain.Frame {
	return domain.Frame{Function: f.GetFunction(), File: f.GetFile(), Line: int(f.GetLine())}
}

// FramesToProto は domain.Frame の並びを変換する。
func FramesToProto(fs []domain.Frame) []*commonv1.Frame { return Map(fs, FrameToProto) }

// FramesFromProto は FramesToProto の逆。
func FramesFromProto(fs []*commonv1.Frame) []domain.Frame { return Map(fs, FrameFromProto) }

// ValueToProto は domain.Value を、子の値も含めて変換する。
func ValueToProto(v domain.Value) *commonv1.Value {
	return &commonv1.Value{
		Name:         v.Name,
		Type:         v.Type,
		ConcreteType: v.ConcreteType,
		Text:         v.Text,
		Children:     ValuesToProto(v.Children),
		Ref:          string(v.Ref),
		Unreadable:   v.Unreadable,
		Space:        SpaceToProto(v.Space),
		Address:      v.Address,
		PointsTo:     SpaceToProto(v.PointsTo),
		Doubt:        doubts[v.Doubt],
	}
}

// ValueFromProto は ValueToProto の逆。
func ValueFromProto(v *commonv1.Value) domain.Value {
	return domain.Value{
		Name:         v.GetName(),
		Type:         v.GetType(),
		ConcreteType: v.GetConcreteType(),
		Text:         v.GetText(),
		Children:     ValuesFromProto(v.GetChildren()),
		Ref:          domain.ValueRef(v.GetRef()),
		Unreadable:   v.GetUnreadable(),
		Space:        SpaceFromProto(v.GetSpace()),
		Address:      v.GetAddress(),
		PointsTo:     SpaceFromProto(v.GetPointsTo()),
		Doubt:        keyOf(doubts, v.GetDoubt()),
	}
}

var spaces = map[domain.Space]commonv1.Space{
	domain.SpaceRegister: commonv1.Space_SPACE_REGISTER,
	domain.SpaceStack:    commonv1.Space_SPACE_STACK,
	domain.SpaceHeap:     commonv1.Space_SPACE_HEAP,
	domain.SpaceData:     commonv1.Space_SPACE_DATA,
	domain.SpaceBSS:      commonv1.Space_SPACE_BSS,
	domain.SpaceRodata:   commonv1.Space_SPACE_RODATA,
	domain.SpaceText:     commonv1.Space_SPACE_TEXT,
	domain.SpaceOther:    commonv1.Space_SPACE_OTHER,
}

// SpaceToProto は domain.Space を変換する。SpaceUnknown と知らない空間は SPACE_UNSPECIFIED にする
// （空間は値の付け足しの情報なので、分からなければ分からないとして値は残す。決まりは domain.Value.CheckSpaces が確かめる）。
func SpaceToProto(s domain.Space) commonv1.Space { return spaces[s] }

// SpaceFromProto は SpaceToProto の逆。SPACE_UNSPECIFIED と知らない番号（新しいバージョンの記録）は SpaceUnknown にする。
func SpaceFromProto(p commonv1.Space) domain.Space {
	return keyOf(spaces, p)
}

// doubts と points は、知らない値を UNSPECIFIED と空にする（どちらも値の付け足しの情報なので、値は残す）。
var (
	doubts = map[domain.ValueDoubt]commonv1.ValueDoubt{
		domain.DoubtNoSource: commonv1.ValueDoubt_VALUE_DOUBT_NO_SOURCE,
		domain.DoubtSameName: commonv1.ValueDoubt_VALUE_DOUBT_SAME_NAME,
	}
	points = map[domain.ProbePoint]commonv1.ObservedPoint{
		domain.ProbeEntry:  commonv1.ObservedPoint_OBSERVED_POINT_ENTRY,
		domain.ProbeLine:   commonv1.ObservedPoint_OBSERVED_POINT_LINE,
		domain.ProbeReturn: commonv1.ObservedPoint_OBSERVED_POINT_RETURN,
	}
)

// keyOf は、対応の表 m で value になるキー。なければゼロ値。
func keyOf[K, V comparable](m map[K]V, value V) K {
	for k, v := range m {
		if v == value {
			return k
		}
	}
	var zero K
	return zero
}

// ValuesToProto は domain.Value の並びを変換する。
func ValuesToProto(vs []domain.Value) []*commonv1.Value { return Map(vs, ValueToProto) }

// ValuesFromProto は ValuesToProto の逆。
func ValuesFromProto(vs []*commonv1.Value) []domain.Value { return Map(vs, ValueFromProto) }

// FrameValuesToProto は domain.FrameValues の並びを変換する。
func FrameValuesToProto(fvs []domain.FrameValues) []*commonv1.FrameValues {
	return Map(fvs, func(fv domain.FrameValues) *commonv1.FrameValues {
		return &commonv1.FrameValues{Args: ValuesToProto(fv.Args), Locals: ValuesToProto(fv.Locals), Point: points[fv.Point]}
	})
}

// FrameValuesFromProto は FrameValuesToProto の逆。
func FrameValuesFromProto(fvs []*commonv1.FrameValues) []domain.FrameValues {
	return Map(fvs, func(fv *commonv1.FrameValues) domain.FrameValues {
		return domain.FrameValues{Args: ValuesFromProto(fv.GetArgs()), Locals: ValuesFromProto(fv.GetLocals()), Point: keyOf(points, fv.GetPoint())}
	})
}
