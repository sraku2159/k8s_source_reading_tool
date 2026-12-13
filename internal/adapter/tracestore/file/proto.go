package file

import (
	"fmt"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
)

// 版 4 の中身（api/trace/v1）と domain の型のあいだの変換。I/O を持たない純粋な関数にし、往復で
// reflect.DeepEqual が成り立つように、ゼロ値と空の並びを nil に、nil をゼロ値に戻す（commonproto と同じ決まり）。

var operations = map[domain.Operation]tracev1.Operation{
	domain.OperationCreate: tracev1.Operation_OPERATION_CREATE,
	domain.OperationUpdate: tracev1.Operation_OPERATION_UPDATE,
	domain.OperationDelete: tracev1.Operation_OPERATION_DELETE,
}

func operationToProto(op domain.Operation) (tracev1.Operation, error) {
	if op == "" {
		return tracev1.Operation_OPERATION_UNSPECIFIED, nil
	}
	p, ok := operations[op]
	if !ok {
		return 0, fmt.Errorf("unknown operation %q: %w", op, domain.ErrInvalidArgument)
	}
	return p, nil
}

func operationFromProto(p tracev1.Operation) (domain.Operation, error) {
	if p == tracev1.Operation_OPERATION_UNSPECIFIED {
		return "", nil
	}
	for op, q := range operations {
		if q == p {
			return op, nil
		}
	}
	return "", fmt.Errorf("unknown operation %v: %w", p, domain.ErrInvalidArgument)
}

func headerToProto(h domain.TraceHeader) (*tracev1.Header, error) {
	op, err := operationToProto(h.Object.Operation)
	if err != nil {
		return nil, err
	}
	var settings map[string]*commonv1.Settings
	if len(h.Settings) > 0 {
		settings = make(map[string]*commonv1.Settings, len(h.Settings))
		for name, s := range h.Settings {
			settings[string(name)] = commonproto.SettingsToProto(s)
		}
	}
	gvk := h.Object.GVK
	return &tracev1.Header{
		Object: &tracev1.SubmittedObject{
			Gvk:       &tracev1.GroupVersionKind{Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind},
			Namespace: h.Object.Namespace,
			Name:      h.Object.Name,
			Operation: op,
		},
		Source:    commonproto.ResolvedSourceToProto(h.Source),
		Settings:  settings,
		StartedAt: commonproto.TimeToProto(h.StartedAt),
	}, nil
}

func headerFromProto(p *tracev1.Header) (domain.TraceHeader, error) {
	op, err := operationFromProto(p.GetObject().GetOperation())
	if err != nil {
		return domain.TraceHeader{}, err
	}
	var settings map[domain.ComponentName]domain.Settings
	if len(p.GetSettings()) > 0 {
		settings = make(map[domain.ComponentName]domain.Settings, len(p.GetSettings()))
		for name, s := range p.GetSettings() {
			settings[domain.ComponentName(name)] = commonproto.SettingsFromProto(s)
		}
	}
	gvk := p.GetObject().GetGvk()
	return domain.TraceHeader{
		Object: domain.SubmittedObject{
			GVK:       domain.GroupVersionKind{Group: gvk.GetGroup(), Version: gvk.GetVersion(), Kind: gvk.GetKind()},
			Namespace: p.GetObject().GetNamespace(),
			Name:      p.GetObject().GetName(),
			Operation: op,
		},
		Source:    commonproto.ResolvedSourceFromProto(p.GetSource()),
		Settings:  settings,
		StartedAt: commonproto.TimeFromProto(p.GetStartedAt()),
	}, nil
}

func keyToProto(k domain.CorrelationKey) *tracev1.CorrelationKey {
	return &tracev1.CorrelationKey{Kind: string(k.Kind), Value: k.Value}
}

func keyFromProto(k *tracev1.CorrelationKey) domain.CorrelationKey {
	return domain.CorrelationKey{Kind: domain.CorrelationKeyKind(k.GetKind()), Value: k.GetValue()}
}

// keyToProtoOrNil は、ゼロ値のキーを nil にする（MergeGroup.Key のように、ないことがありうる項目のため）。
func keyToProtoOrNil(k domain.CorrelationKey) *tracev1.CorrelationKey {
	if k == (domain.CorrelationKey{}) {
		return nil
	}
	return keyToProto(k)
}

func stepToProto(s domain.Step) *tracev1.Step {
	return &tracev1.Step{
		Id:        string(s.ID),
		Probe:     string(s.Probe),
		Component: string(s.Component),
		Kind:      s.Kind,
		Function:  s.Function,
		Goroutine: int64(s.Goroutine),
		Time:      commonproto.TimeToProto(s.Time),
		Stack:     commonproto.FramesToProto(s.Stack),
		Keys:      commonproto.Map(s.Keys, keyToProto),
		Lost:      int64(s.Lost),
	}
}

func stepFromProto(p *tracev1.Step) domain.Step {
	return domain.Step{
		ID:        domain.StepID(p.GetId()),
		Probe:     domain.ProbeID(p.GetProbe()),
		Component: domain.ComponentName(p.GetComponent()),
		Kind:      p.GetKind(),
		Function:  p.GetFunction(),
		Goroutine: domain.GoroutineID(p.GetGoroutine()),
		Time:      commonproto.TimeFromProto(p.GetTime()),
		Stack:     commonproto.FramesFromProto(p.GetStack()),
		Keys:      commonproto.Map(p.GetKeys(), keyFromProto),
		Lost:      int(p.GetLost()),
	}
}

func valuesLineToProto(id domain.StepID, v domain.StepValues) *tracev1.ValuesLine {
	return &tracev1.ValuesLine{Step: string(id), Values: &tracev1.StepValues{Frames: commonproto.FrameValuesToProto(v.Frames)}}
}

func valuesFromProto(p *tracev1.ValuesLine) domain.StepValues {
	return domain.StepValues{Frames: commonproto.FrameValuesFromProto(p.GetValues().GetFrames())}
}

func markToProto(m domain.SnapshotMark) *tracev1.SnapshotMark {
	return &tracev1.SnapshotMark{Id: string(m.ID), TakenAt: commonproto.TimeToProto(m.TakenAt)}
}

func markFromProto(p *tracev1.SnapshotMark) domain.SnapshotMark {
	return domain.SnapshotMark{ID: domain.SnapshotID(p.GetId()), TakenAt: commonproto.TimeFromProto(p.GetTakenAt())}
}

func restartToProto(m domain.RestartMark) *tracev1.RestartMark {
	return &tracev1.RestartMark{Component: string(m.Component), At: commonproto.TimeToProto(m.At), Reason: string(m.Reason)}
}

func restartFromProto(p *tracev1.RestartMark) domain.RestartMark {
	return domain.RestartMark{
		Component: domain.ComponentName(p.GetComponent()),
		At:        commonproto.TimeFromProto(p.GetAt()),
		Reason:    domain.RestartReason(p.GetReason()),
	}
}

func captureToProto(m domain.CaptureMark) *tracev1.CaptureMark {
	return &tracev1.CaptureMark{
		Capture: string(m.Capture), Component: string(m.Component), Function: m.Function, Goroutine: int64(m.Goroutine),
		At: commonproto.TimeToProto(m.At), Paused: durationpb.New(m.Paused), Step: string(m.Step),
	}
}

func captureFromProto(p *tracev1.CaptureMark) domain.CaptureMark {
	return domain.CaptureMark{
		Capture: domain.CaptureID(p.GetCapture()), Component: domain.ComponentName(p.GetComponent()), Function: p.GetFunction(),
		Goroutine: domain.GoroutineID(p.GetGoroutine()), At: commonproto.TimeFromProto(p.GetAt()),
		Paused: durationFromProto(p.GetPaused()), Step: domain.StepID(p.GetStep()),
	}
}

func captureSkipToProto(m domain.CaptureSkipMark) *tracev1.CaptureSkipMark {
	return &tracev1.CaptureSkipMark{
		Component: string(m.Component), Function: m.Function, Goroutine: int64(m.Goroutine),
		At: commonproto.TimeToProto(m.At), Reason: string(m.Reason), Step: string(m.Step),
	}
}

func captureSkipFromProto(p *tracev1.CaptureSkipMark) domain.CaptureSkipMark {
	return domain.CaptureSkipMark{
		Component: domain.ComponentName(p.GetComponent()), Function: p.GetFunction(), Goroutine: domain.GoroutineID(p.GetGoroutine()),
		At: commonproto.TimeFromProto(p.GetAt()), Reason: domain.CaptureSkipReason(p.GetReason()), Step: domain.StepID(p.GetStep()),
	}
}

func stepIDs(ids []domain.StepID) []string {
	return commonproto.Map(ids, func(id domain.StepID) string { return string(id) })
}

func stepIDsFromProto(ids []string) []domain.StepID {
	return commonproto.Map(ids, func(id string) domain.StepID { return domain.StepID(id) })
}

func resultToProto(r domain.TraceResult) *tracev1.Result {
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
			return &tracev1.Link{From: string(l.From), To: string(l.To), Rule: l.Rule, Basis: commonproto.Map(l.Basis, keyToProto)}
		}),
		Merges: commonproto.Map(r.Merges, func(m domain.MergeGroup) *tracev1.MergeGroup {
			return &tracev1.MergeGroup{Steps: stepIDs(m.Steps), Key: keyToProtoOrNil(m.Key)}
		}),
		Uncorrelated: stepIDs(r.Uncorrelated),
		Unrelated:    stepIDs(r.Unrelated),
		Captures:     commonproto.Map(r.Captures, captureToProto),
		CaptureSkips: commonproto.Map(r.CaptureSkips, captureSkipToProto),
		Overhead:     overhead,
		FinishedAt:   commonproto.TimeToProto(r.FinishedAt),
	}
}

func resultFromProto(p *tracev1.Result) domain.TraceResult {
	var overhead *domain.Overhead
	if o := p.GetOverhead(); o != nil {
		overhead = &domain.Overhead{
			WithTracing:    durationFromProto(o.GetWithTracing()),
			WithoutTracing: durationFromProto(o.GetWithoutTracing()),
			Runs: commonproto.Map(o.GetRuns(), func(run *tracev1.OverheadRun) domain.OverheadRun {
				return domain.OverheadRun{WithTracing: durationFromProto(run.GetWithTracing()), WithoutTracing: durationFromProto(run.GetWithoutTracing())}
			}),
		}
	}
	return domain.TraceResult{
		Links: commonproto.Map(p.GetLinks(), func(l *tracev1.Link) domain.Link {
			return domain.Link{From: domain.StepID(l.GetFrom()), To: domain.StepID(l.GetTo()), Rule: l.GetRule(), Basis: commonproto.Map(l.GetBasis(), keyFromProto)}
		}),
		Merges: commonproto.Map(p.GetMerges(), func(m *tracev1.MergeGroup) domain.MergeGroup {
			return domain.MergeGroup{Steps: stepIDsFromProto(m.GetSteps()), Key: keyFromProto(m.GetKey())}
		}),
		Uncorrelated: stepIDsFromProto(p.GetUncorrelated()),
		Unrelated:    stepIDsFromProto(p.GetUnrelated()),
		Captures:     commonproto.Map(p.GetCaptures(), captureFromProto),
		CaptureSkips: commonproto.Map(p.GetCaptureSkips(), captureSkipFromProto),
		Overhead:     overhead,
		FinishedAt:   commonproto.TimeFromProto(p.GetFinishedAt()),
	}
}

// durationFromProto は、nil を 0 にする。
func durationFromProto(d *durationpb.Duration) time.Duration {
	if d == nil {
		return 0
	}
	return d.AsDuration()
}
