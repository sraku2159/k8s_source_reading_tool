package httpapi

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// CaptureSpace は、次の記録で要るスナップショットの量の見積もりと、記録を始める直前に上限に足りるまで古いものから消す
// 操作（docs/decisions/0033-capture-space.md）。次の記録でアタッチするプロセスは、満たす側が、いま動いているコンポーネントから
// 決める（cmd で usecase.CaptureSpace を包む）。
type CaptureSpace interface {
	// Estimate は見積もりを返す。何も消さない。知らないゴールには domain.ErrNotFound を返す。
	Estimate(ctx context.Context, goal domain.GoalID) (usecase.CaptureSpaceEstimate, error)
	// Evict は、空きが足りないコンポーネントで、ゴールに結んでいない古いものから消す（usecase.CaptureSpace.Evict）。
	Evict(ctx context.Context, goal domain.GoalID) (usecase.EvictResult, error)
}

// EstimateCaptureSpace は uiv1connect.CaptureServiceHandler を満たす。
func (s captureService) EstimateCaptureSpace(ctx context.Context, req *connect.Request[uiv1.EstimateCaptureSpaceRequest]) (*connect.Response[uiv1.EstimateCaptureSpaceResponse], error) {
	if s.space == nil {
		return connect.NewResponse(&uiv1.EstimateCaptureSpaceResponse{}), nil
	}
	est, err := s.space.Estimate(ctx, domain.GoalID(req.Msg.GetGoalId()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(captureSpaceToProto(est)), nil
}

// evictBeforeRecording は、evict が true で space があれば、記録を始める直前に古いスナップショットを消し、消したものの
// ID を返す。記録の途中なら（始めないので）消さない。見積もりを作れなければエラーを返す（記録を始めない。evict を外して
// 送り直せば、今までどおり、足りない分のスナップショットを取らずに記録する）。消せなかったスナップショットはエラーにしない。
func evictBeforeRecording(ctx context.Context, r Recording, space CaptureSpace, evict bool, goal domain.GoalID) ([]string, error) {
	if !evict || space == nil || r == nil {
		return nil, nil
	}
	if _, ok := r.Current(); ok {
		return nil, nil
	}
	res, err := space.Evict(ctx, goal)
	if err != nil {
		return nil, fmt.Errorf("evict captures before recording: %w", err)
	}
	return commonproto.Map(res.Deleted, func(c domain.Capture) string { return string(c.ID) }), nil
}

// evictedCapturesHeader は、記録の前に消したスナップショットの ID（コンマ区切り）を、エラーのメタデータで運ぶ見出し。消したあとで記録か
// 送信に失敗すると、応答の evicted_captures を返せないので、画面はこれで何が消えたかを出す。
const evictedCapturesHeader = "Kaidoku-Evicted-Captures"

// withEvicted は、Connect のエラー err に、記録の前に消したスナップショット evicted を載せて返す。消していなければそのまま返す。
func withEvicted(err error, evicted []string) error {
	var ce *connect.Error
	if len(evicted) > 0 && errors.As(err, &ce) {
		ce.Meta().Set(evictedCapturesHeader, strings.Join(evicted, ","))
	}
	return err
}

func captureSpaceToProto(e usecase.CaptureSpaceEstimate) *uiv1.EstimateCaptureSpaceResponse {
	return &uiv1.EstimateCaptureSpaceResponse{
		Components: commonproto.Map(e.Components, captureSpaceComponentToProto),
		Functions:  commonproto.Map(e.Functions, captureSpaceFunctionToProto),
		Unreadable: commonproto.Map(e.Unreadable, unreadableToProto),
	}
}

func captureSpaceComponentToProto(c usecase.CaptureComponentEstimate) *uiv1.CaptureSpaceComponent {
	return &uiv1.CaptureSpaceComponent{
		Component:   string(c.Component),
		Budget:      c.Budget,
		Used:        c.Used,
		Free:        c.Free,
		Upper:       c.Upper,
		HasExpected: c.HasExpected,
		Expected:    c.Expected,
		UnknownSize: c.UnknownSize,
		Short:       c.Short(),
		Evict:       commonproto.Map(c.Evict, captureToProto),
		Shortfall:   c.Shortfall,
	}
}

func captureSpaceFunctionToProto(f usecase.CaptureFunctionEstimate) *uiv1.CaptureSpaceFunction {
	return &uiv1.CaptureSpaceFunction{
		Component:    string(f.Component),
		Function:     f.Function,
		SizeMax:      f.SizeMax,
		SizeMean:     f.SizeMean,
		SizeSamples:  int32(f.SizeSamples),
		SizeSource:   captureSizeSourceToProto(f.SizeSource),
		Limit:        int32(f.Limit),
		Processes:    int32(f.Processes),
		Upper:        f.Upper,
		HasExpected:  f.HasExpected(),
		Samples:      int32(f.Samples),
		SameGoal:     f.SameGoal,
		ExpectedHits: f.ExpectedHits,
		Expected:     f.Expected,
	}
}

func captureSizeSourceToProto(s usecase.CaptureSizeSource) uiv1.CaptureSizeSource {
	switch s {
	case usecase.CaptureSizeFromComponent:
		return uiv1.CaptureSizeSource_CAPTURE_SIZE_SOURCE_COMPONENT
	case usecase.CaptureSizeFromOthers:
		return uiv1.CaptureSizeSource_CAPTURE_SIZE_SOURCE_OTHER_COMPONENTS
	}
	return uiv1.CaptureSizeSource_CAPTURE_SIZE_SOURCE_UNSPECIFIED
}
