package httpapi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// captureService は CaptureService の実装。詳しく記録する関数の入口で取ったスナップショット
// （docs/decisions/0019-detailed-functions.md の案G）の一覧、開いて読む操作、消す操作。
type captureService struct {
	// store は、スナップショットの目録と、開く・消す操作。nil なら一覧は空、ほかは failed_precondition を返す。
	store port.CaptureStore
	// goals は、ゴールに結んだトレースに付いたスナップショットを返す。nil なら goal_id を添えた一覧は空。
	goals GoalCaptures
	// views は、開いたスナップショット。store が nil でなければ nil でない。
	views *openViews[domain.CaptureID]
	// space は、次の記録で要る量の見積もり。nil なら EstimateCaptureSpace は空を返す。
	space CaptureSpace
}

var _ uiv1connect.CaptureServiceHandler = captureService{}

var errNoCaptures = fmt.Errorf("captures are not configured: %w", domain.ErrNotReady)

// newCaptureService は、cfg の目録を使う captureService を返す。goal_id を添えた一覧は goals に任せる。開いたスナップショットは、
// どの要求にも使われないまま cfg.ViewIdle が過ぎるか、消すか、ctx が終わったら閉じる。終わったときに閉じ終えるまでを
// pending に数える。
func newCaptureService(ctx context.Context, pending *sync.WaitGroup, cfg SnapshotConfig, goals GoalCaptures) captureService {
	if cfg.Captures == nil {
		return captureService{}
	}
	s := captureService{store: cfg.Captures, goals: goals, space: cfg.space(), views: newOpenViews(cfg.Captures.Open, cfg.ViewIdle)}
	s.views.closeWhenDone(ctx, pending)
	return s
}

// ListCaptures は uiv1connect.CaptureServiceHandler を満たす。goal_id を添えると、そのゴールに結んだトレースに付いたもの
// だけを返す（docs/decisions/0031-goal-store.md の「関数の入口のスナップショットをゴールに出す」）。
func (s captureService) ListCaptures(ctx context.Context, req *connect.Request[uiv1.ListCapturesRequest]) (*connect.Response[uiv1.ListCapturesResponse], error) {
	if s.store == nil {
		return connect.NewResponse(&uiv1.ListCapturesResponse{}), nil
	}
	list, unreadable, err := domain.SplitUnreadable(s.list(ctx, domain.GoalID(req.Msg.GetGoalId())))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListCapturesResponse{
		Captures: commonproto.Map(list, captureToProto), Unreadable: commonproto.Map(unreadable, unreadableToProto),
	}), nil
}

// list は、goal が空なら目録のすべてを、空でなければそのゴールに結んだトレースに付いたものを返す。
func (s captureService) list(ctx context.Context, goal domain.GoalID) ([]domain.Capture, error) {
	switch {
	case goal == "":
		return s.store.List(ctx)
	case s.goals == nil:
		return nil, nil
	}
	return s.goals.List(ctx, goal)
}

// DeleteCapture は uiv1connect.CaptureServiceHandler を満たす。開いているスナップショットは、使っている要求が
// あっても閉じる（その要求の読み取りは domain.ErrNotReady になる）。
func (s captureService) DeleteCapture(ctx context.Context, req *connect.Request[uiv1.DeleteCaptureRequest]) (*connect.Response[uiv1.DeleteCaptureResponse], error) {
	id, err := captureID(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if s.store == nil {
		return nil, toConnectError(errNoCaptures)
	}
	if err := s.store.Delete(ctx, id); err != nil {
		return nil, toConnectError(err)
	}
	s.closeViews([]domain.CaptureID{id})
	return connect.NewResponse(&uiv1.DeleteCaptureResponse{}), nil
}

// closeViews は、消したスナップショット ids を開いていれば閉じる。スナップショットを使わない起動では何もしない。
func (s captureService) closeViews(ids []domain.CaptureID) {
	if s.views == nil || len(ids) == 0 {
		return
	}
	s.views.closeMatching(func(k domain.CaptureID) bool { return slices.Contains(ids, k) })
}

// ListCaptureGoroutines は uiv1connect.CaptureServiceHandler を満たす。
func (s captureService) ListCaptureGoroutines(ctx context.Context, req *connect.Request[uiv1.ListCaptureGoroutinesRequest]) (*connect.Response[uiv1.ListCaptureGoroutinesResponse], error) {
	id, err := captureID(req.Msg.GetCaptureId())
	if err != nil {
		return nil, err
	}
	var gs []domain.Goroutine
	if err := s.inCapture(ctx, id, func(v port.SnapshotView) (err error) {
		gs, err = v.Goroutines(ctx)
		return err
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.ListCaptureGoroutinesResponse{Goroutines: commonproto.Map(gs, goroutineToProto)}), nil
}

// GetCaptureStack は uiv1connect.CaptureServiceHandler を満たす。すべてのフレームを返す。
func (s captureService) GetCaptureStack(ctx context.Context, req *connect.Request[uiv1.GetCaptureStackRequest]) (*connect.Response[uiv1.GetCaptureStackResponse], error) {
	id, err := captureID(req.Msg.GetCaptureId())
	if err != nil {
		return nil, err
	}
	if req.Msg.GetGoroutine() <= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("goroutine must be positive"))
	}
	var (
		frames []domain.Frame
		values []domain.FrameValues
	)
	if err := s.inCapture(ctx, id, func(v port.SnapshotView) (err error) {
		frames, values, err = v.Stack(ctx, domain.GoroutineID(req.Msg.GetGoroutine()), 0)
		return err
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.GetCaptureStackResponse{
		Frames: commonproto.FramesToProto(frames),
		Values: commonproto.FrameValuesToProto(values),
	}), nil
}

// LoadCaptureValue は uiv1connect.CaptureServiceHandler を満たす。参照は、同じスナップショットの GetCaptureStack か
// LoadCaptureValue が返したもの。開き直したあとは、前の参照に not_found を返す。
func (s captureService) LoadCaptureValue(ctx context.Context, req *connect.Request[uiv1.LoadCaptureValueRequest]) (*connect.Response[uiv1.LoadCaptureValueResponse], error) {
	id, err := captureID(req.Msg.GetCaptureId())
	if err != nil {
		return nil, err
	}
	if req.Msg.GetRef() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("ref is required"))
	}
	var value domain.Value
	if err := s.inCapture(ctx, id, func(v port.SnapshotView) (err error) {
		value, err = v.LoadValue(ctx, domain.ValueRef(req.Msg.GetRef()))
		return err
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.LoadCaptureValueResponse{Value: commonproto.ValueToProto(value)}), nil
}

// inCapture は、スナップショット id を開いて（開いていれば使い回して）f を呼ぶ。
func (s captureService) inCapture(ctx context.Context, id domain.CaptureID, f func(port.SnapshotView) error) error {
	if s.store == nil {
		return toConnectError(errNoCaptures)
	}
	if err := s.views.use(ctx, id, f); err != nil {
		return toConnectError(err)
	}
	return nil
}

// captureID は、スナップショットを指す要求の ID を検査する。
func captureID(id string) (domain.CaptureID, error) {
	if id == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("capture id is required"))
	}
	return domain.CaptureID(id), nil
}

func captureToProto(c domain.Capture) *uiv1.Capture {
	return &uiv1.Capture{
		Id:              string(c.ID),
		Component:       string(c.Component),
		Pid:             int64(c.PID),
		Function:        c.Function,
		Goroutine:       int64(c.Goroutine),
		At:              commonproto.TimeToProto(c.At),
		Paused:          durationpb.New(c.Paused),
		DiskUsage:       c.DiskUsage,
		BinaryDiskUsage: c.BinaryDiskUsage,
		Missing:         c.Missing,
	}
}
