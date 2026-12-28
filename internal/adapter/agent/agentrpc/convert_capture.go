package agentrpc

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	agentv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1"
)

// 詳しく記録する関数の入口でスナップショットを取る仕組み（port.Captures、0019 の案G）の変換。

var captureSkipReasons = enumTable[domain.CaptureSkipReason, agentv1.CaptureSkipReason]{
	domain.CaptureOverBudget: agentv1.CaptureSkipReason_CAPTURE_SKIP_REASON_OVER_BUDGET,
	domain.CaptureBusy:       agentv1.CaptureSkipReason_CAPTURE_SKIP_REASON_BUSY,
	domain.CaptureFailed:     agentv1.CaptureSkipReason_CAPTURE_SKIP_REASON_FAILED,
}

func capturePlanToProto(p domain.CapturePlan) *agentv1.CapturePlan {
	targets := make([]*agentv1.CaptureTarget, 0, len(p.Targets))
	for _, t := range p.Targets {
		targets = append(targets, &agentv1.CaptureTarget{Function: t.Function, Limit: int64(t.Limit)})
	}
	return &agentv1.CapturePlan{Targets: targets, MaxBytes: p.MaxBytes}
}

func capturePlanFromProto(p *agentv1.CapturePlan) domain.CapturePlan {
	var targets []domain.CaptureTarget
	for _, t := range p.GetTargets() {
		targets = append(targets, domain.CaptureTarget{Function: t.GetFunction(), Limit: int(t.GetLimit())})
	}
	return domain.CapturePlan{Targets: targets, MaxBytes: p.GetMaxBytes()}
}

func captureToProto(c domain.Capture) *agentv1.Capture {
	return &agentv1.Capture{
		Id:              string(c.ID),
		Component:       string(c.Component),
		Pid:             int64(c.PID),
		Function:        c.Function,
		Goroutine:       int64(c.Goroutine),
		At:              commonproto.TimeToProto(c.At),
		Paused:          durationpb.New(c.Paused),
		DiskUsage:       c.DiskUsage,
		Binary:          c.Binary,
		BinaryDiskUsage: c.BinaryDiskUsage,
		Missing:         c.Missing,
	}
}

func captureFromProto(c *agentv1.Capture) domain.Capture {
	return domain.Capture{
		ID:              domain.CaptureID(c.GetId()),
		Component:       domain.ComponentName(c.GetComponent()),
		PID:             int(c.GetPid()),
		Function:        c.GetFunction(),
		Goroutine:       domain.GoroutineID(c.GetGoroutine()),
		At:              commonproto.TimeFromProto(c.GetAt()),
		Paused:          c.GetPaused().AsDuration(),
		DiskUsage:       c.GetDiskUsage(),
		Binary:          c.GetBinary(),
		BinaryDiskUsage: c.GetBinaryDiskUsage(),
		Missing:         c.GetMissing(),
	}
}

func capturesToProto(cs []domain.Capture) []*agentv1.Capture {
	out := make([]*agentv1.Capture, 0, len(cs))
	for _, c := range cs {
		out = append(out, captureToProto(c))
	}
	return out
}

func capturesFromProto(cs []*agentv1.Capture) []domain.Capture {
	var out []domain.Capture
	for _, c := range cs {
		out = append(out, captureFromProto(c))
	}
	return out
}

func unreadableCaptureToProto(u domain.Unreadable) *agentv1.UnreadableCapture {
	return &agentv1.UnreadableCapture{CaptureId: u.ID, Path: u.Path, Error: u.Err.Error()}
}

func unreadableCaptureFromProto(u *agentv1.UnreadableCapture) domain.Unreadable {
	return domain.Unreadable{Kind: domain.UnreadableCapture, ID: u.GetCaptureId(), Path: u.GetPath(), Err: errors.New(u.GetError())}
}

func captureEventToProto(e domain.CaptureEvent) (*agentv1.CaptureEvent, error) {
	out := &agentv1.CaptureEvent{At: commonproto.TimeToProto(e.At)}
	switch e.Kind {
	case domain.CaptureTaken:
		out.Kind = &agentv1.CaptureEvent_Taken{Taken: captureToProto(e.Capture)}
	case domain.CaptureSkipped:
		reason, err := captureSkipReasons.toProto(e.Reason)
		if err != nil {
			return nil, err
		}
		out.Kind = &agentv1.CaptureEvent_Skipped{Skipped: &agentv1.CaptureSkip{
			Function: e.Function, Goroutine: int64(e.Goroutine), Reason: reason, Error: e.Err,
		}}
	case domain.CapturePaused:
		out.Kind = &agentv1.CaptureEvent_Paused{Paused: &agentv1.CapturePause{}}
	case domain.CaptureResumed:
		out.Kind = &agentv1.CaptureEvent_Resumed{Resumed: &agentv1.CaptureResume{}}
	default:
		return nil, fmt.Errorf("unknown capture event kind %q: %w", e.Kind, domain.ErrInvalidArgument)
	}
	return out, nil
}

func captureEventFromProto(e *agentv1.CaptureEvent) (domain.CaptureEvent, error) {
	out := domain.CaptureEvent{At: commonproto.TimeFromProto(e.GetAt())}
	switch k := e.GetKind().(type) {
	case *agentv1.CaptureEvent_Taken:
		out.Kind, out.Capture = domain.CaptureTaken, captureFromProto(k.Taken)
	case *agentv1.CaptureEvent_Skipped:
		reason, err := captureSkipReasons.fromProto(k.Skipped.GetReason())
		if err != nil {
			return domain.CaptureEvent{}, err
		}
		out.Kind, out.Function, out.Goroutine, out.Reason, out.Err = domain.CaptureSkipped,
			k.Skipped.GetFunction(), domain.GoroutineID(k.Skipped.GetGoroutine()), reason, k.Skipped.GetError()
	case *agentv1.CaptureEvent_Paused:
		out.Kind = domain.CapturePaused
	case *agentv1.CaptureEvent_Resumed:
		out.Kind = domain.CaptureResumed
	default:
		return domain.CaptureEvent{}, fmt.Errorf("capture event without a kind: %w", domain.ErrInvalidArgument)
	}
	return out, nil
}
