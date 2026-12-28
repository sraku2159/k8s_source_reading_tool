// Package traceproto は、api/trace/v1 のメッセージと domain のトレースの型を行き来する変換を持つ
// （docs/decisions/0012-portable-formats.md）。トレースの保存形式（tracestore/file、バージョン 4）と UI の API（httpapi）のように、
// 同じメッセージを使うアダプターが共有する。アダプターどうしで import しないよう、ここに置く。
//
// どの変換も I/O を持たない純粋な関数で、往復で reflect.DeepEqual が成り立つように、ゼロ値と空の並びを nil に、
// nil をゼロ値に戻す（commonproto と同じ決まり）。
package traceproto

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
)

// ErrUnknownOperation は、送信の操作が作成、更新、削除、patch、apply のどれでもないこと。どの domain のエラーに当てるかは、使う側が決める
// （保存形式では受け付けない入力、UI の API では保存先の中身のエラー）。
var ErrUnknownOperation = errors.New("unknown operation")

var operations = map[domain.Operation]tracev1.Operation{
	domain.OperationCreate: tracev1.Operation_OPERATION_CREATE,
	domain.OperationUpdate: tracev1.Operation_OPERATION_UPDATE,
	domain.OperationDelete: tracev1.Operation_OPERATION_DELETE,
	domain.OperationPatch:  tracev1.Operation_OPERATION_PATCH,
	domain.OperationApply:  tracev1.Operation_OPERATION_APPLY,
}

// OperationToProto は、空の操作を UNSPECIFIED にする。知らない操作なら ErrUnknownOperation を包んだエラーを返す。
func OperationToProto(op domain.Operation) (tracev1.Operation, error) {
	if op == "" {
		return tracev1.Operation_OPERATION_UNSPECIFIED, nil
	}
	p, ok := operations[op]
	if !ok {
		return 0, fmt.Errorf("%w %q", ErrUnknownOperation, op)
	}
	return p, nil
}

// OperationFromProto は OperationToProto の逆。
func OperationFromProto(p tracev1.Operation) (domain.Operation, error) {
	if p == tracev1.Operation_OPERATION_UNSPECIFIED {
		return "", nil
	}
	for op, q := range operations {
		if q == p {
			return op, nil
		}
	}
	return "", fmt.Errorf("%w %v", ErrUnknownOperation, p)
}

// HeaderToProto は、トレースの頭の情報を変換する。知らない操作なら ErrUnknownOperation を包んだエラーを返す。
func HeaderToProto(h domain.TraceHeader) (*tracev1.Header, error) {
	obj, err := SubmittedObjectToProto(h.Object)
	if err != nil {
		return nil, err
	}
	settings := mapEntries(h.Settings, func(name domain.ComponentName, st domain.Settings) (string, *commonv1.Settings) {
		return string(name), commonproto.SettingsToProto(st)
	})
	return &tracev1.Header{
		Object:    obj,
		Source:    commonproto.ResolvedSourceToProto(h.Source),
		Sources:   sourcesToProto(h.Sources),
		Settings:  settings,
		StartedAt: commonproto.TimeToProto(h.StartedAt),
		Edits:     EditsToProto(h.Edits),
		Unplaced:  unplacedToProto(h.Unplaced),
		Startup:   ComponentsToProto(h.Startup),
		Exited:    ComponentsToProto(h.Exited),

		MissingValues: missingToProto(h.MissingValues),
	}, nil
}

// ComponentsToProto は、コンポーネントの名前の並びを変換する。空なら nil を返す。
func ComponentsToProto(names []domain.ComponentName) []string {
	return commonproto.Map(names, func(n domain.ComponentName) string { return string(n) })
}

func componentsFromProto(names []string) []domain.ComponentName {
	return commonproto.Map(names, func(n string) domain.ComponentName { return domain.ComponentName(n) })
}

// unplacedToProto は、コンポーネントの名前ごとの置けなかった定義を変換する。空なら nil を返す。
func unplacedToProto(m map[domain.ComponentName][]domain.UnplacedProbe) map[string]*tracev1.UnplacedProbes {
	return mapEntries(m, func(name domain.ComponentName, us []domain.UnplacedProbe) (string, *tracev1.UnplacedProbes) {
		return string(name), &tracev1.UnplacedProbes{Probes: commonproto.Map(us, UnplacedProbeToProto)}
	})
}

// UnplacedProbeToProto は、1つの観測しなかった定義を変換する。
func UnplacedProbeToProto(u domain.UnplacedProbe) *tracev1.UnplacedProbe {
	return &tracev1.UnplacedProbe{
		Id:        string(u.Probe.ID),
		Function:  u.Probe.Function,
		File:      u.Probe.File,
		StepKind:  u.Probe.StepKind,
		Point:     string(u.Point),
		Reason:    string(u.Reason),
		Lines:     commonproto.Map(u.Lines, func(n int) int64 { return int64(n) }),
		Variables: slices.Clone(u.Variables),
		Detail:    u.Detail,
		Cause:     string(u.Cause),
		Since:     commonproto.TimeToProto(u.Since),
		Until:     commonproto.TimeToProto(u.Until),
		Removed:   u.Removed,
	}
}

// unplacedFromProto は unplacedToProto の逆。定義は、保存した項目（ID、コンポーネント、関数、ファイル、ステップの種類）
// だけを持つ。
func unplacedFromProto(m map[string]*tracev1.UnplacedProbes) map[domain.ComponentName][]domain.UnplacedProbe {
	return mapEntries(m, func(name string, ps *tracev1.UnplacedProbes) (domain.ComponentName, []domain.UnplacedProbe) {
		var out []domain.UnplacedProbe
		for _, p := range ps.GetProbes() {
			out = append(out, domain.UnplacedProbe{
				Probe: domain.Probe{
					ID: domain.ProbeID(p.GetId()), Component: domain.ComponentName(name), Function: p.GetFunction(),
					File: p.GetFile(), StepKind: p.GetStepKind(),
				},
				Point:     domain.ProbePoint(p.GetPoint()),
				Reason:    domain.UnplacedReason(p.GetReason()),
				Lines:     commonproto.Map(p.GetLines(), func(n int64) int { return int(n) }),
				Variables: slices.Clone(p.GetVariables()),
				Detail:    p.GetDetail(),
				Cause:     domain.RejectCause(p.GetCause()),
				Since:     commonproto.TimeFromProto(p.GetSince()),
				Until:     commonproto.TimeFromProto(p.GetUntil()),
				Removed:   p.GetRemoved(),
			})
		}
		return domain.ComponentName(name), out
	})
}

// missingToProto は、コンポーネントの名前ごとの取り出さなかった値を変換する。空なら nil を返す。
func missingToProto(m map[domain.ComponentName][]domain.MissingValue) map[string]*tracev1.MissingValues {
	return mapEntries(m, func(name domain.ComponentName, vs []domain.MissingValue) (string, *tracev1.MissingValues) {
		return string(name), &tracev1.MissingValues{Values: commonproto.Map(vs, MissingValueToProto)}
	})
}

// MissingValueToProto は、1つの取り出さなかった値を変換する。
func MissingValueToProto(v domain.MissingValue) *tracev1.MissingValue {
	return &tracev1.MissingValue{ProbeId: string(v.Probe), Name: v.Name, Expr: v.Expr, Fact: string(v.Fact)}
}

// missingFromProto は missingToProto の逆。
func missingFromProto(m map[string]*tracev1.MissingValues) map[domain.ComponentName][]domain.MissingValue {
	return mapEntries(m, func(name string, vs *tracev1.MissingValues) (domain.ComponentName, []domain.MissingValue) {
		return domain.ComponentName(name), commonproto.Map(vs.GetValues(), func(v *tracev1.MissingValue) domain.MissingValue {
			return domain.MissingValue{Probe: domain.ProbeID(v.GetProbeId()), Name: v.GetName(), Expr: v.GetExpr(), Fact: domain.FactKey(v.GetFact())}
		})
	})
}

// sourcesToProto は、コンポーネントの名前ごとの参照先を変換する。空なら nil を返す。
func sourcesToProto(m map[domain.ComponentName]domain.ResolvedSource) map[string]*commonv1.ResolvedSource {
	return mapEntries(m, func(name domain.ComponentName, s domain.ResolvedSource) (string, *commonv1.ResolvedSource) {
		return string(name), commonproto.ResolvedSourceToProto(s)
	})
}

// sourcesFromProto は sourcesToProto の逆。
func sourcesFromProto(m map[string]*commonv1.ResolvedSource) map[domain.ComponentName]domain.ResolvedSource {
	return mapEntries(m, func(name string, s *commonv1.ResolvedSource) (domain.ComponentName, domain.ResolvedSource) {
		return domain.ComponentName(name), commonproto.ResolvedSourceFromProto(s)
	})
}

// EditsToProto は、コンポーネントの名前ごとの書き換えのバージョンの ID を、名前から ID への map に変換する。空なら nil を返す。
func EditsToProto(edits map[domain.ComponentName]domain.EditVersionID) map[string]string {
	return mapEntries(edits, func(name domain.ComponentName, id domain.EditVersionID) (string, string) {
		return string(name), string(id)
	})
}

// editsFromProto は EditsToProto の逆。
func editsFromProto(edits map[string]string) map[domain.ComponentName]domain.EditVersionID {
	return mapEntries(edits, func(name, id string) (domain.ComponentName, domain.EditVersionID) {
		return domain.ComponentName(name), domain.EditVersionID(id)
	})
}

// mapEntries は、m の項目を1つずつ f で変換した新しい map を返す。m が空なら nil を返す（保存した形と比べるときに、
// 空の map と nil を区別しないため）。
func mapEntries[K1, K2 comparable, V1, V2 any](m map[K1]V1, f func(K1, V1) (K2, V2)) map[K2]V2 {
	if len(m) == 0 {
		return nil
	}
	out := make(map[K2]V2, len(m))
	for k, v := range m {
		k2, v2 := f(k, v)
		out[k2] = v2
	}
	return out
}

// SubmittedObjectToProto は、送信したオブジェクトを変換する。知らない操作なら ErrUnknownOperation を包んだエラーを返す。
func SubmittedObjectToProto(o domain.SubmittedObject) (*tracev1.SubmittedObject, error) {
	op, err := OperationToProto(o.Operation)
	if err != nil {
		return nil, err
	}
	return &tracev1.SubmittedObject{
		Gvk:       &tracev1.GroupVersionKind{Group: o.GVK.Group, Version: o.GVK.Version, Kind: o.GVK.Kind},
		Namespace: o.Namespace,
		Name:      o.Name,
		Operation: op,
	}, nil
}

// HeaderFromProto は HeaderToProto の逆。知らない操作なら ErrUnknownOperation を包んだエラーを返す。
func HeaderFromProto(p *tracev1.Header) (domain.TraceHeader, error) {
	obj, err := SubmittedObjectFromProto(p.GetObject())
	if err != nil {
		return domain.TraceHeader{}, err
	}
	settings := mapEntries(p.GetSettings(), func(name string, st *commonv1.Settings) (domain.ComponentName, domain.Settings) {
		return domain.ComponentName(name), commonproto.SettingsFromProto(st)
	})
	return domain.TraceHeader{
		Object:   obj,
		Source:   commonproto.ResolvedSourceFromProto(p.GetSource()),
		Sources:  sourcesFromProto(p.GetSources()),
		Settings: settings,
		Edits:    editsFromProto(p.GetEdits()),
		Unplaced: unplacedFromProto(p.GetUnplaced()),

		Startup:       componentsFromProto(p.GetStartup()),
		Exited:        componentsFromProto(p.GetExited()),
		MissingValues: missingFromProto(p.GetMissingValues()),
		StartedAt:     commonproto.TimeFromProto(p.GetStartedAt()),
	}, nil
}

// SubmittedObjectFromProto は SubmittedObjectToProto の逆。
func SubmittedObjectFromProto(p *tracev1.SubmittedObject) (domain.SubmittedObject, error) {
	op, err := OperationFromProto(p.GetOperation())
	if err != nil {
		return domain.SubmittedObject{}, err
	}
	gvk := p.GetGvk()
	return domain.SubmittedObject{
		GVK:       domain.GroupVersionKind{Group: gvk.GetGroup(), Version: gvk.GetVersion(), Kind: gvk.GetKind()},
		Namespace: p.GetNamespace(),
		Name:      p.GetName(),
		Operation: op,
	}, nil
}

// KeyToProto は、関連付けのキーを変換する。
func KeyToProto(k domain.CorrelationKey) *tracev1.CorrelationKey {
	return &tracev1.CorrelationKey{Kind: string(k.Kind), Value: k.Value}
}

// KeyFromProto は KeyToProto の逆。nil はゼロ値にする。
func KeyFromProto(k *tracev1.CorrelationKey) domain.CorrelationKey {
	return domain.CorrelationKey{Kind: domain.CorrelationKeyKind(k.GetKind()), Value: k.GetValue()}
}

// KeyToProtoOrNil は、ゼロ値のキーを nil にする（MergeGroup.Key のように、ないことがありうる項目のため）。
func KeyToProtoOrNil(k domain.CorrelationKey) *tracev1.CorrelationKey {
	if k == (domain.CorrelationKey{}) {
		return nil
	}
	return KeyToProto(k)
}

// extractedCopy は、取り出した値のコピーを返す。空なら nil を返す。
func extractedCopy(m map[string]string) map[string]string {
	return mapEntries(m, func(name, value string) (string, string) { return name, value })
}

// StepToProto は、ステップを変換する（値は含めない）。
func StepToProto(s domain.Step) *tracev1.Step {
	return &tracev1.Step{
		Id:        string(s.ID),
		Probe:     string(s.Probe),
		Component: string(s.Component),
		Kind:      s.Kind,
		Function:  s.Function,
		Goroutine: int64(s.Goroutine),
		Time:      commonproto.TimeToProto(s.Time),
		Stack:     commonproto.FramesToProto(s.Stack),
		Keys:      commonproto.Map(s.Keys, KeyToProto),
		Extracted: extractedCopy(s.Extracted),
	}
}

// StepFromProto は StepToProto の逆。バージョン 4 までの捨てた数のステップ（lost）は読まない（StepLostFromProto で読む）。
func StepFromProto(p *tracev1.Step) domain.Step {
	return domain.Step{
		ID:        domain.StepID(p.GetId()),
		Probe:     domain.ProbeID(p.GetProbe()),
		Component: domain.ComponentName(p.GetComponent()),
		Kind:      p.GetKind(),
		Function:  p.GetFunction(),
		Goroutine: domain.GoroutineID(p.GetGoroutine()),
		Time:      commonproto.TimeFromProto(p.GetTime()),
		Stack:     commonproto.FramesFromProto(p.GetStack()),
		Keys:      commonproto.Map(p.GetKeys(), KeyFromProto),
		Extracted: extractedCopy(p.GetExtracted()),
	}
}

// StepLostFromProto は、バージョン 4 までの捨てた数のステップ（lost が 0 より大きい Step）を、捨てた数の通知にして返す。
// 捨てた数のステップでなければ false を返す。
func StepLostFromProto(p *tracev1.Step) (domain.TraceLoss, bool) {
	// バージョン 4 までの記録を読むために、使わなくなった項目を読む。
	n := p.GetLost()
	if n <= 0 {
		return domain.TraceLoss{}, false
	}
	return domain.TraceLoss{
		ID:   domain.StepID(p.GetId()),
		Lost: domain.LostEvents{Component: domain.ComponentName(p.GetComponent()), Time: commonproto.TimeFromProto(p.GetTime()), Count: int(n)},
	}, true
}

// LossToProto は、トレースの中の捨てた数の通知を変換する。
func LossToProto(l domain.TraceLoss) *tracev1.Loss {
	return &tracev1.Loss{
		Id:        string(l.ID),
		Component: string(l.Lost.Component),
		Time:      commonproto.TimeToProto(l.Lost.Time),
		Count:     int64(l.Lost.Count),
	}
}

// LossFromProto は LossToProto の逆。
func LossFromProto(p *tracev1.Loss) domain.TraceLoss {
	return domain.TraceLoss{
		ID: domain.StepID(p.GetId()),
		Lost: domain.LostEvents{
			Component: domain.ComponentName(p.GetComponent()),
			Time:      commonproto.TimeFromProto(p.GetTime()),
			Count:     int(p.GetCount()),
		},
	}
}

// SnapshotMarkToProto は、スナップショットのマークを変換する。
func SnapshotMarkToProto(m domain.SnapshotMark) *tracev1.SnapshotMark {
	return &tracev1.SnapshotMark{Id: string(m.ID), TakenAt: commonproto.TimeToProto(m.TakenAt)}
}

// SnapshotMarkFromProto は SnapshotMarkToProto の逆。
func SnapshotMarkFromProto(p *tracev1.SnapshotMark) domain.SnapshotMark {
	return domain.SnapshotMark{ID: domain.SnapshotID(p.GetId()), TakenAt: commonproto.TimeFromProto(p.GetTakenAt())}
}

// RestartMarkToProto は、起動し直したことのマークを変換する。
func RestartMarkToProto(m domain.RestartMark) *tracev1.RestartMark {
	return &tracev1.RestartMark{Component: string(m.Component), At: commonproto.TimeToProto(m.At), Reason: string(m.Reason)}
}

// RestartMarkFromProto は RestartMarkToProto の逆。
func RestartMarkFromProto(p *tracev1.RestartMark) domain.RestartMark {
	return domain.RestartMark{
		Component: domain.ComponentName(p.GetComponent()),
		At:        commonproto.TimeFromProto(p.GetAt()),
		Reason:    domain.RestartReason(p.GetReason()),
	}
}

// AccessToProto は、トレースの中の Service へのアクセスを変換する。
func AccessToProto(a domain.TraceAccess) *tracev1.Access {
	return &tracev1.Access{
		Id:        string(a.ID),
		Component: string(a.Access.Component),
		Time:      commonproto.TimeToProto(a.Access.Time),
		Flow:      FlowFactsToProto(a.Access.Flow),
	}
}

// AccessFromProto は AccessToProto の逆。
func AccessFromProto(p *tracev1.Access) domain.TraceAccess {
	return domain.TraceAccess{
		ID: domain.StepID(p.GetId()),
		Access: domain.Access{
			Component: domain.ComponentName(p.GetComponent()),
			Time:      commonproto.TimeFromProto(p.GetTime()),
			Flow:      FlowFactsFromProto(p.GetFlow()),
		},
	}
}

// FlowFactsToProto は、宛先が書き換わった接続の組を変換する（トレースの保存とエージェントの API で同じ形）。
func FlowFactsToProto(f domain.FlowFacts) *tracev1.FlowFacts {
	return &tracev1.FlowFacts{
		Protocol: string(f.Protocol),
		Hook:     string(f.Hook),
		Original: flowTupleToProto(f.Original),
		Reply:    flowTupleToProto(f.Reply),
	}
}

// FlowFactsFromProto は FlowFactsToProto の逆。
func FlowFactsFromProto(p *tracev1.FlowFacts) domain.FlowFacts {
	return domain.FlowFacts{
		Protocol: domain.FlowProtocol(p.GetProtocol()),
		Hook:     domain.FlowHook(p.GetHook()),
		Original: flowTupleFromProto(p.GetOriginal()),
		Reply:    flowTupleFromProto(p.GetReply()),
	}
}

func flowTupleToProto(t domain.FlowTuple) *tracev1.FlowTuple {
	return &tracev1.FlowTuple{SrcIp: t.SrcIP, SrcPort: int32(t.SrcPort), DstIp: t.DstIP, DstPort: int32(t.DstPort)}
}

func flowTupleFromProto(p *tracev1.FlowTuple) domain.FlowTuple {
	return domain.FlowTuple{SrcIP: p.GetSrcIp(), SrcPort: int(p.GetSrcPort()), DstIP: p.GetDstIp(), DstPort: int(p.GetDstPort())}
}

// CaptureMarkToProto は、記録中に取ったコピーのマークを変換する。
func CaptureMarkToProto(m domain.CaptureMark) *tracev1.CaptureMark {
	return &tracev1.CaptureMark{
		Capture: string(m.Capture), Component: string(m.Component), Function: m.Function, Goroutine: int64(m.Goroutine),
		At: commonproto.TimeToProto(m.At), Paused: durationpb.New(m.Paused), Step: string(m.Step),
	}
}

// CaptureMarkFromProto は CaptureMarkToProto の逆。
func CaptureMarkFromProto(p *tracev1.CaptureMark) domain.CaptureMark {
	return domain.CaptureMark{
		Capture: domain.CaptureID(p.GetCapture()), Component: domain.ComponentName(p.GetComponent()), Function: p.GetFunction(),
		Goroutine: domain.GoroutineID(p.GetGoroutine()), At: commonproto.TimeFromProto(p.GetAt()),
		Paused: DurationFromProto(p.GetPaused()), Step: domain.StepID(p.GetStep()),
	}
}

// CaptureDeletionToProto は、マークが指すスナップショットを消した記録を変換する。
func CaptureDeletionToProto(d domain.CaptureDeletion) *tracev1.CaptureDeletion {
	return &tracev1.CaptureDeletion{Capture: string(d.Capture), At: commonproto.TimeToProto(d.At), Reason: string(d.Reason)}
}

// CaptureDeletionFromProto は CaptureDeletionToProto の逆。
func CaptureDeletionFromProto(p *tracev1.CaptureDeletion) domain.CaptureDeletion {
	return domain.CaptureDeletion{
		Capture: domain.CaptureID(p.GetCapture()), At: commonproto.TimeFromProto(p.GetAt()),
		Reason: domain.CaptureDeletionReason(p.GetReason()),
	}
}

// CaptureSkipMarkToProto は、コピーしなかったマークを変換する。
func CaptureSkipMarkToProto(m domain.CaptureSkipMark) *tracev1.CaptureSkipMark {
	return &tracev1.CaptureSkipMark{
		Component: string(m.Component), Function: m.Function, Goroutine: int64(m.Goroutine),
		At: commonproto.TimeToProto(m.At), Reason: string(m.Reason), Step: string(m.Step),
	}
}

// CaptureSkipMarkFromProto は CaptureSkipMarkToProto の逆。
func CaptureSkipMarkFromProto(p *tracev1.CaptureSkipMark) domain.CaptureSkipMark {
	return domain.CaptureSkipMark{
		Component: domain.ComponentName(p.GetComponent()), Function: p.GetFunction(), Goroutine: domain.GoroutineID(p.GetGoroutine()),
		At: commonproto.TimeFromProto(p.GetAt()), Reason: domain.CaptureSkipReason(p.GetReason()), Step: domain.StepID(p.GetStep()),
	}
}

// StepIDsToProto は、ステップの ID の並びを変換する。
func StepIDsToProto(ids []domain.StepID) []string {
	return commonproto.Map(ids, func(id domain.StepID) string { return string(id) })
}

// StepIDsFromProto は StepIDsToProto の逆。
func StepIDsFromProto(ids []string) []domain.StepID {
	return commonproto.Map(ids, func(id string) domain.StepID { return domain.StepID(id) })
}

// originToProto は、分ける基準にしたオブジェクトを変換する。なければ nil を返す。
func originToProto(o *domain.TraceOrigin) *tracev1.Origin {
	if o == nil {
		return nil
	}
	return &tracev1.Origin{Step: string(o.Step), Namespace: o.Namespace, Name: o.Name}
}

func originFromProto(p *tracev1.Origin) *domain.TraceOrigin {
	if p == nil {
		return nil
	}
	return &domain.TraceOrigin{Step: domain.StepID(p.GetStep()), Namespace: p.GetNamespace(), Name: p.GetName()}
}

// ResultToProto は、関連付けの結果を変換する。
func ResultToProto(r domain.TraceResult) *tracev1.Result {
	var overhead *tracev1.Overhead
	if r.Overhead != nil {
		overhead = &tracev1.Overhead{
			WithTracing:    durationpb.New(r.Overhead.WithTracing),
			WithoutTracing: durationpb.New(r.Overhead.WithoutTracing),
			Runs: commonproto.Map(r.Overhead.Runs, func(run domain.OverheadRun) *tracev1.OverheadRun {
				return &tracev1.OverheadRun{WithTracing: durationpb.New(run.WithTracing), WithoutTracing: durationpb.New(run.WithoutTracing)}
			}),
		}
	}
	return &tracev1.Result{
		Links: commonproto.Map(r.Links, func(l domain.Link) *tracev1.Link {
			return &tracev1.Link{From: string(l.From), To: string(l.To), Rule: l.Rule, Basis: commonproto.Map(l.Basis, KeyToProto)}
		}),
		Merges: commonproto.Map(r.Merges, func(m domain.MergeGroup) *tracev1.MergeGroup {
			return &tracev1.MergeGroup{Steps: StepIDsToProto(m.Steps), Key: KeyToProtoOrNil(m.Key)}
		}),
		Uncorrelated:  StepIDsToProto(r.Uncorrelated),
		Unrelated:     StepIDsToProto(r.Unrelated),
		Origin:        originToProto(r.Origin),
		Captures:      commonproto.Map(r.Captures, CaptureMarkToProto),
		CaptureSkips:  commonproto.Map(r.CaptureSkips, CaptureSkipMarkToProto),
		Overhead:      overhead,
		StartError:    r.StartError,
		SubmitFailure: submitFailureToProto(r.SubmitFailure),
		Unplaced:      unplacedToProto(r.Unplaced),
		Interrupted:   r.Interrupted,
		FinishedAt:    commonproto.TimeToProto(r.FinishedAt),
	}
}

// ResultFromProto は ResultToProto の逆。
func ResultFromProto(p *tracev1.Result) domain.TraceResult {
	var overhead *domain.Overhead
	if o := p.GetOverhead(); o != nil {
		overhead = &domain.Overhead{
			WithTracing:    DurationFromProto(o.GetWithTracing()),
			WithoutTracing: DurationFromProto(o.GetWithoutTracing()),
			Runs: commonproto.Map(o.GetRuns(), func(run *tracev1.OverheadRun) domain.OverheadRun {
				return domain.OverheadRun{WithTracing: DurationFromProto(run.GetWithTracing()), WithoutTracing: DurationFromProto(run.GetWithoutTracing())}
			}),
		}
	}
	return domain.TraceResult{
		Links: commonproto.Map(p.GetLinks(), func(l *tracev1.Link) domain.Link {
			return domain.Link{From: domain.StepID(l.GetFrom()), To: domain.StepID(l.GetTo()), Rule: l.GetRule(), Basis: commonproto.Map(l.GetBasis(), KeyFromProto)}
		}),
		Merges: commonproto.Map(p.GetMerges(), func(m *tracev1.MergeGroup) domain.MergeGroup {
			return domain.MergeGroup{Steps: StepIDsFromProto(m.GetSteps()), Key: KeyFromProto(m.GetKey())}
		}),
		Uncorrelated:  StepIDsFromProto(p.GetUncorrelated()),
		Unrelated:     StepIDsFromProto(p.GetUnrelated()),
		Origin:        originFromProto(p.GetOrigin()),
		Captures:      commonproto.Map(p.GetCaptures(), CaptureMarkFromProto),
		CaptureSkips:  commonproto.Map(p.GetCaptureSkips(), CaptureSkipMarkFromProto),
		Overhead:      overhead,
		StartError:    p.GetStartError(),
		SubmitFailure: submitFailureFromProto(p.GetSubmitFailure()),
		Unplaced:      unplacedFromProto(p.GetUnplaced()),
		Interrupted:   p.GetInterrupted(),
		FinishedAt:    commonproto.TimeFromProto(p.GetFinishedAt()),
	}
}

func submitFailureToProto(f *domain.SubmitFailure) *tracev1.SubmitFailure {
	if f == nil {
		return nil
	}
	return &tracev1.SubmitFailure{Reason: f.Reason, OutcomeUnknown: f.OutcomeUnknown}
}

func submitFailureFromProto(f *tracev1.SubmitFailure) *domain.SubmitFailure {
	if f == nil {
		return nil
	}
	return &domain.SubmitFailure{Reason: f.GetReason(), OutcomeUnknown: f.GetOutcomeUnknown()}
}

// DurationFromProto は、nil を 0 にする。
func DurationFromProto(d *durationpb.Duration) time.Duration {
	if d == nil {
		return 0
	}
	return d.AsDuration()
}

// StepValuesToProto は、ステップの各フレームの値を変換する。
func StepValuesToProto(v domain.StepValues) *tracev1.StepValues {
	return &tracev1.StepValues{Frames: commonproto.FrameValuesToProto(v.Frames)}
}

// StepValuesFromProto は StepValuesToProto の逆。
func StepValuesFromProto(p *tracev1.StepValues) domain.StepValues {
	return domain.StepValues{Frames: commonproto.FrameValuesFromProto(p.GetFrames())}
}
