package httpapi

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// Snapshots は、スナップショットを取り（usecase.Snapshotting）、目録を一覧し、消す（usecase.SnapshotCatalog）。
// goal が空でなければ、そのゴールに足し、そのゴールのものだけを一覧する。
type Snapshots interface {
	Take(ctx context.Context, goal domain.GoalID) (usecase.TakenSnapshot, error)
	List(ctx context.Context, goal domain.GoalID) ([]domain.Snapshot, error)
	Delete(ctx context.Context, id domain.SnapshotID) error
}

// SnapshotConfig は、スナップショット（SnapshotService）と、詳しく記録する関数の入口で取ったスナップショット（CaptureService）に
// 使うもの。
type SnapshotConfig struct {
	// Control は、スナップショットを取り、一覧し、消す。nil なら取ると消すは failed_precondition、一覧は空を返す。
	Control Snapshots
	// Reader は、スナップショットのダンプを開いて中を見る。nil ならダンプの中を見る要求は
	// failed_precondition を返す。開いたダンプは、どの要求にも使われないまま ViewIdle が過ぎるか、
	// スナップショットを消すか、Config.Context が終わったら閉じる。
	Reader port.SnapshotReader
	// ViewIdle は、開いたダンプ（Captures で開いたスナップショットも）を使われないまま開いておく時間。0 なら DefaultSnapshotViewIdle。
	ViewIdle time.Duration
	// Captures は、詳しく記録する関数の入口で取ったスナップショットの目録と、開く・消す操作。nil なら一覧は空、
	// ほかは failed_precondition を返す。開いたスナップショットは、どの要求にも使われないまま ViewIdle が
	// 過ぎるか、消すか、Config.Context が終わったら閉じる。
	Captures port.CaptureStore
	// CaptureSpace は、次の記録で要るスナップショットの量の見積もりと、記録を始める直前に古いものから消す操作
	// （docs/decisions/0033-capture-space.md）。nil か Captures が nil なら、EstimateCaptureSpace は空を返し、
	// 送信と記録の開始の evict_captures は何もしない。
	CaptureSpace CaptureSpace
}

// space は CaptureSpace を返す。見積もりと、記録の前に消す操作は、スナップショットの目録（Captures）があるときだけ使う。
func (c SnapshotConfig) space() CaptureSpace {
	if c.Captures == nil {
		return nil
	}
	return c.CaptureSpace
}

// snapshotService は SnapshotService の実装。
type snapshotService struct {
	snapshots Snapshots
	// views は、ダンプの中を見るために開いたダンプ。nil ならダンプの中を見る要求は failed_precondition を返す。
	views *openViews[viewKey]
}

var _ uiv1connect.SnapshotServiceHandler = snapshotService{}

// newSnapshotService は、cfg を使う snapshotService を返す。開いたダンプは、ctx が終わったら閉じ、閉じ終えるまでを pending に数える。
func newSnapshotService(ctx context.Context, pending *sync.WaitGroup, cfg SnapshotConfig) snapshotService {
	s := snapshotService{snapshots: cfg.Control}
	if cfg.Reader != nil {
		s.views = newOpenViews(openSnapshotDump(cfg.Reader), cfg.ViewIdle)
		s.views.closeWhenDone(ctx, pending)
	}
	return s
}

var errNoSnapshots = fmt.Errorf("snapshots are not configured: %w", domain.ErrNotReady)

// TakeSnapshot は uiv1connect.SnapshotServiceHandler を満たす。スナップショットを取れたがトレースにマークを足せなかったときと、
// ゴールに足せなかったときは、エラーを返す（スナップショットは目録に残り、ListSnapshots で見える）。
func (s snapshotService) TakeSnapshot(ctx context.Context, req *connect.Request[uiv1.TakeSnapshotRequest]) (*connect.Response[uiv1.TakeSnapshotResponse], error) {
	if s.snapshots == nil {
		return nil, toConnectError(errNoSnapshots)
	}
	taken, err := s.snapshots.Take(ctx, domain.GoalID(req.Msg.GetGoalId()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.TakeSnapshotResponse{Snapshot: snapshotToProto(taken.Snapshot), TraceId: string(taken.Trace)}), nil
}

// ListSnapshots は uiv1connect.SnapshotServiceHandler を満たす。
func (s snapshotService) ListSnapshots(ctx context.Context, req *connect.Request[uiv1.ListSnapshotsRequest]) (*connect.Response[uiv1.ListSnapshotsResponse], error) {
	if s.snapshots == nil {
		return connect.NewResponse(&uiv1.ListSnapshotsResponse{}), nil
	}
	list, err := s.snapshots.List(ctx, domain.GoalID(req.Msg.GetGoalId()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListSnapshotsResponse{Snapshots: commonproto.Map(list, snapshotToProto)}), nil
}

// DeleteSnapshot は uiv1connect.SnapshotServiceHandler を満たす。
func (s snapshotService) DeleteSnapshot(ctx context.Context, req *connect.Request[uiv1.DeleteSnapshotRequest]) (*connect.Response[uiv1.DeleteSnapshotResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if s.snapshots == nil {
		return nil, toConnectError(errNoSnapshots)
	}
	id := domain.SnapshotID(req.Msg.GetId())
	if err := s.snapshots.Delete(ctx, id); err != nil {
		return nil, toConnectError(err)
	}
	if s.views != nil {
		// 使っている要求があっても閉じる（その要求の読み取りは domain.ErrNotReady になる）。
		s.views.closeMatching(func(k viewKey) bool { return k.snapshot == id })
	}
	return connect.NewResponse(&uiv1.DeleteSnapshotResponse{}), nil
}

var errNoSnapshotReader = fmt.Errorf("snapshot reader is not configured: %w", domain.ErrNotReady)

// dumpKey は、ダンプを指す要求の項目を検査して viewKey にする。
func dumpKey(snapshotID, component string) (viewKey, error) {
	if snapshotID == "" || component == "" {
		return viewKey{}, connect.NewError(connect.CodeInvalidArgument, errors.New("snapshot_id and component are required"))
	}
	return viewKey{snapshot: domain.SnapshotID(snapshotID), component: domain.ComponentName(component)}, nil
}

// inDump は、key のダンプを開いて（開いていれば使い回して）f を呼ぶ。
func (s snapshotService) inDump(ctx context.Context, key viewKey, f func(port.SnapshotView) error) error {
	if s.views == nil {
		return toConnectError(errNoSnapshotReader)
	}
	if err := s.views.use(ctx, key, f); err != nil {
		return toConnectError(err)
	}
	return nil
}

// ListSnapshotGoroutines は uiv1connect.SnapshotServiceHandler を満たす。
func (s snapshotService) ListSnapshotGoroutines(ctx context.Context, req *connect.Request[uiv1.ListSnapshotGoroutinesRequest]) (*connect.Response[uiv1.ListSnapshotGoroutinesResponse], error) {
	key, err := dumpKey(req.Msg.GetSnapshotId(), req.Msg.GetComponent())
	if err != nil {
		return nil, err
	}
	var gs []domain.Goroutine
	if err := s.inDump(ctx, key, func(v port.SnapshotView) (err error) {
		gs, err = v.Goroutines(ctx)
		return err
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.ListSnapshotGoroutinesResponse{Goroutines: commonproto.Map(gs, goroutineToProto)}), nil
}

// GetSnapshotStack は uiv1connect.SnapshotServiceHandler を満たす。すべてのフレームを返す。
func (s snapshotService) GetSnapshotStack(ctx context.Context, req *connect.Request[uiv1.GetSnapshotStackRequest]) (*connect.Response[uiv1.GetSnapshotStackResponse], error) {
	key, err := dumpKey(req.Msg.GetSnapshotId(), req.Msg.GetComponent())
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
	if err := s.inDump(ctx, key, func(v port.SnapshotView) (err error) {
		frames, values, err = v.Stack(ctx, domain.GoroutineID(req.Msg.GetGoroutine()), 0)
		return err
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.GetSnapshotStackResponse{
		Frames: commonproto.FramesToProto(frames),
		Values: commonproto.FrameValuesToProto(values),
	}), nil
}

// LoadSnapshotValue は uiv1connect.SnapshotServiceHandler を満たす。参照は、同じダンプの GetSnapshotStack か
// LoadSnapshotValue が返したもの。ダンプを開き直したあとは、前の参照に not_found を返す。
func (s snapshotService) LoadSnapshotValue(ctx context.Context, req *connect.Request[uiv1.LoadSnapshotValueRequest]) (*connect.Response[uiv1.LoadSnapshotValueResponse], error) {
	key, err := dumpKey(req.Msg.GetSnapshotId(), req.Msg.GetComponent())
	if err != nil {
		return nil, err
	}
	if req.Msg.GetRef() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("ref is required"))
	}
	var value domain.Value
	if err := s.inDump(ctx, key, func(v port.SnapshotView) (err error) {
		value, err = v.LoadValue(ctx, domain.ValueRef(req.Msg.GetRef()))
		return err
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.LoadSnapshotValueResponse{Value: commonproto.ValueToProto(value)}), nil
}

func goroutineToProto(g domain.Goroutine) *uiv1.SnapshotGoroutine {
	return &uiv1.SnapshotGoroutine{Id: int64(g.ID), Current: commonproto.FrameToProto(g.Current), Start: g.Start}
}

func snapshotToProto(s domain.Snapshot) *uiv1.Snapshot {
	out := &uiv1.Snapshot{
		Id:        string(s.ID),
		TakenAt:   commonproto.TimeToProto(s.TakenAt),
		Dumps:     commonproto.Map(s.Dumps, dumpToProto),
		Recovered: s.Recovered,
	}
	if !s.Recovered {
		out.Paused = durationpb.New(s.Paused)
	}
	return out
}

func dumpToProto(d domain.ComponentDump) *uiv1.SnapshotDump {
	return &uiv1.SnapshotDump{Component: string(d.Component), Pid: int64(d.PID), Size: d.Size, DiskUsage: d.DiskUsage, Missing: d.Missing}
}
