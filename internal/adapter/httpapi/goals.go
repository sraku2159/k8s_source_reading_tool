package httpapi

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/traceproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// Goals は、ゴールを作り、読み、書き換え、消す（usecase.Goals が満たす）。
type Goals interface {
	Create(ctx context.Context, c usecase.GoalChange) (domain.GoalID, error)
	Get(ctx context.Context, id domain.GoalID) (domain.Goal, error)
	List(ctx context.Context) ([]domain.Goal, error)
	Update(ctx context.Context, id domain.GoalID, base usecase.GoalRevision, c usecase.GoalChange) error
	Delete(ctx context.Context, id domain.GoalID) error
	Revision(g domain.Goal) usecase.GoalRevision
	// AddTrace は、ゴールにトレースを足す。送信と記録の開始で goal_id を添えたときと、AddGoalTrace で使う。
	AddTrace(ctx context.Context, id domain.GoalID, trace domain.TraceID) error
}

var _ Goals = (*usecase.Goals)(nil)

// GoalTraces は、記録したトレースをゴールに足すのに使う、Goals の一部。
type GoalTraces interface {
	Get(ctx context.Context, id domain.GoalID) (domain.Goal, error)
	AddTrace(ctx context.Context, id domain.GoalID, trace domain.TraceID) error
}

// GoalCaptures は、ゴールに結んだトレースに付いた、関数の入口で取ったスナップショットを返す（usecase.GoalCaptures が満たす）。
type GoalCaptures interface {
	List(ctx context.Context, goal domain.GoalID) ([]domain.Capture, error)
}

var _ GoalCaptures = (*usecase.GoalCaptures)(nil)

// CurrentGoal は、今のゴールを開き、やめ、返す（usecase.GoalBreakpoints が満たす）。
type CurrentGoal interface {
	Open(ctx context.Context, id domain.GoalID, opts usecase.GoalOpenOptions) (usecase.OpenedGoal, error)
	Leave(ctx context.Context) error
	Current(ctx context.Context) (domain.Goal, bool, error)
}

var _ CurrentGoal = (*usecase.GoalBreakpoints)(nil)

// GoalConfig は、ゴール（GoalService）に使うもの。
type GoalConfig struct {
	// Store は、ゴールを作り、読み、書き換え、消す（usecase.Goals）。nil なら GoalService は failed_precondition を返す。
	// 送信と記録の開始で goal_id を添えたときも、これでトレースをゴールに足す（nil なら failed_precondition）。
	Store Goals
	// Current は、今のゴールを開き、返す（usecase.GoalBreakpoints）。Config.Breakpoints にも同じものを渡すと、置く・外すが
	// 今のゴールに残る。nil なら OpenGoal と LeaveGoal は failed_precondition を返し、GetCurrentGoal はゴールを返さない。
	Current CurrentGoal
	// Captures は、ゴールに結んだトレースに付いた、関数の入口で取ったスナップショットを返す。nil なら、goal_id を添えた
	// ListCaptures は空を返す。
	Captures GoalCaptures
}

// storedTraces は、保存したトレースがあるかを確かめるのに使う、port.TraceStore の一部。
type storedTraces interface {
	Get(ctx context.Context, id domain.TraceID) (domain.Trace, error)
}

// goalService は GoalService の実装。traces は、AddGoalTrace で足すトレースがあるかを確かめるのに使う。
type goalService struct {
	cfg    GoalConfig
	traces storedTraces
}

var errNoCurrentGoal = fmt.Errorf("breakpoints are not configured, so a goal cannot be opened: %w", domain.ErrNotReady)

// OpenGoal は uiv1connect.GoalServiceHandler を満たす。
func (s goalService) OpenGoal(ctx context.Context, req *connect.Request[uiv1.OpenGoalRequest]) (*connect.Response[uiv1.OpenGoalResponse], error) {
	if err := requireGoalID(req.Msg.GetId()); err != nil {
		return nil, err
	}
	if s.cfg.Current == nil {
		return nil, toConnectError(errNoCurrentGoal)
	}
	opts := usecase.GoalOpenOptions{DiscardUnsavedProbes: req.Msg.GetDiscardUnsavedProbes()}
	opened, err := s.cfg.Current.Open(ctx, domain.GoalID(req.Msg.GetId()), opts)
	if unsaved := (*usecase.UnsavedProbesError)(nil); errors.As(err, &unsaved) {
		return nil, unsavedProbesError(unsaved)
	}
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.OpenGoalResponse{
		Goal:        s.goalToProto(opened.Goal),
		Breakpoints: commonproto.Map(opened.Breakpoints, breakpointToProto),
		Failures: commonproto.Map(opened.Failed, func(f usecase.BreakpointPlaceError) *uiv1.GoalBreakpointFailure {
			return &uiv1.GoalBreakpointFailure{Breakpoint: goalBreakpointToProto(f.Place), Message: f.Err.Error(),
				Reason: string(usecase.BreakpointFailureReasonOf(f.Err))}
		}),
		ProbeChange: probeChangeToProto(opened.ProbesNotApplied),
	}), nil
}

// LeaveGoal は uiv1connect.GoalServiceHandler を満たす。
func (s goalService) LeaveGoal(ctx context.Context, _ *connect.Request[uiv1.LeaveGoalRequest]) (*connect.Response[uiv1.LeaveGoalResponse], error) {
	if s.cfg.Current == nil {
		return nil, toConnectError(errNoCurrentGoal)
	}
	err := s.cfg.Current.Leave(ctx)
	if err != nil && !errors.Is(err, usecase.ErrProbesNotApplied) {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.LeaveGoalResponse{ProbeChange: probeChangeToProto(err)}), nil
}

// unsavedProbesError は、ゴールを開くと外れる観測する箇所の変更があるので開かなかったことを、failed_precondition の
// Connect のエラーにし、外れる分（uiv1.UnsavedProbes）をエラーの詳細に付ける。
func unsavedProbesError(e *usecase.UnsavedProbesError) error {
	ce := connect.NewError(connect.CodeFailedPrecondition, e)
	detail := &uiv1.UnsavedProbes{
		Added: commonproto.Map(e.Probes.Added, func(a domain.AddedProbe) *uiv1.ProbeDefinition { return probeToProto(a.Probe) }),
		Removed: commonproto.Map(e.Probes.Removed, func(r domain.ProbeRef) *uiv1.ProbeRef {
			return &uiv1.ProbeRef{Component: string(r.Component), Id: string(r.ID)}
		}),
	}
	if d, err := connect.NewErrorDetail(detail); err == nil {
		ce.AddDetail(d)
	}
	return ce
}

// GetCurrentGoal は uiv1connect.GoalServiceHandler を満たす。
func (s goalService) GetCurrentGoal(ctx context.Context, _ *connect.Request[uiv1.GetCurrentGoalRequest]) (*connect.Response[uiv1.GetCurrentGoalResponse], error) {
	if s.cfg.Current == nil {
		return connect.NewResponse(&uiv1.GetCurrentGoalResponse{}), nil
	}
	g, ok, err := s.cfg.Current.Current(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	if !ok {
		return connect.NewResponse(&uiv1.GetCurrentGoalResponse{}), nil
	}
	return connect.NewResponse(&uiv1.GetCurrentGoalResponse{Goal: s.goalToProto(g)}), nil
}

var _ uiv1connect.GoalServiceHandler = goalService{}

var errNoGoals = fmt.Errorf("goal store is not configured: %w", domain.ErrNotReady)

// ready は、ゴールの保存先がなければ failed_precondition を返す。
func (s goalService) ready() error {
	if s.cfg.Store == nil {
		return toConnectError(errNoGoals)
	}
	return nil
}

// requireGoalID は、空の ID を invalid_argument にする。
func requireGoalID(id string) error {
	if id == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	return nil
}

// CreateGoal は uiv1connect.GoalServiceHandler を満たす。
func (s goalService) CreateGoal(ctx context.Context, req *connect.Request[uiv1.CreateGoalRequest]) (*connect.Response[uiv1.CreateGoalResponse], error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	id, err := s.cfg.Store.Create(ctx, goalChangeFromProto(req.Msg.GetGoal()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.CreateGoalResponse{Id: string(id)}), nil
}

// GetGoal は uiv1connect.GoalServiceHandler を満たす。
func (s goalService) GetGoal(ctx context.Context, req *connect.Request[uiv1.GetGoalRequest]) (*connect.Response[uiv1.GetGoalResponse], error) {
	if err := requireGoalID(req.Msg.GetId()); err != nil {
		return nil, err
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	g, err := s.cfg.Store.Get(ctx, domain.GoalID(req.Msg.GetId()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetGoalResponse{Goal: s.goalToProto(g)}), nil
}

// ListGoals は uiv1connect.GoalServiceHandler を満たす。
func (s goalService) ListGoals(ctx context.Context, _ *connect.Request[uiv1.ListGoalsRequest]) (*connect.Response[uiv1.ListGoalsResponse], error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	gs, unreadable, err := domain.SplitUnreadable(s.cfg.Store.List(ctx))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListGoalsResponse{
		Goals: commonproto.Map(gs, s.goalToProto), Unreadable: commonproto.Map(unreadable, unreadableToProto),
	}), nil
}

// UpdateGoal は uiv1connect.GoalServiceHandler を満たす。
func (s goalService) UpdateGoal(ctx context.Context, req *connect.Request[uiv1.UpdateGoalRequest]) (*connect.Response[uiv1.UpdateGoalResponse], error) {
	g := req.Msg.GetGoal()
	if err := requireGoalID(g.GetId()); err != nil {
		return nil, err
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	rev := req.Msg.GetRevision()
	if rev == "" {
		return nil, toConnectError(fmt.Errorf("goal %q: a revision is required: %w", g.GetId(), domain.ErrInvalidArgument))
	}
	if err := s.cfg.Store.Update(ctx, domain.GoalID(g.GetId()), usecase.GoalRevision(rev), goalChangeFromProto(g)); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.UpdateGoalResponse{}), nil
}

// AddGoalTrace は uiv1connect.GoalServiceHandler を満たす。
func (s goalService) AddGoalTrace(ctx context.Context, req *connect.Request[uiv1.AddGoalTraceRequest]) (*connect.Response[uiv1.AddGoalTraceResponse], error) {
	goal, trace := domain.GoalID(req.Msg.GetGoalId()), domain.TraceID(req.Msg.GetTraceId())
	if goal == "" || trace == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("goal_id and trace_id are required"))
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	if _, err := s.traces.Get(ctx, trace); err != nil {
		return nil, toConnectError(fmt.Errorf("trace %s: %w", trace, err))
	}
	if err := addTrace(ctx, s.cfg.Store, goal, trace); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.AddGoalTraceResponse{}), nil
}

// DeleteGoal は uiv1connect.GoalServiceHandler を満たす。
func (s goalService) DeleteGoal(ctx context.Context, req *connect.Request[uiv1.DeleteGoalRequest]) (*connect.Response[uiv1.DeleteGoalResponse], error) {
	if err := requireGoalID(req.Msg.GetId()); err != nil {
		return nil, err
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	if err := s.cfg.Store.Delete(ctx, domain.GoalID(req.Msg.GetId())); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.DeleteGoalResponse{}), nil
}

// goalChangeFromProto は、作るか書き換えるゴールの中身を読む。ID と時刻は読まない（usecase.GoalChange は見ない）。
func goalChangeFromProto(g *uiv1.Goal) usecase.GoalChange {
	return usecase.GoalChange{
		Goal: domain.Goal{
			Title:      g.GetTitle(),
			Object:     g.GetObject(),
			Note:       g.GetNote(),
			Conclusion: g.GetConclusion(),
			Subgoals: commonproto.Map(g.GetSubgoals(), func(s *uiv1.GoalSubgoal) domain.Subgoal {
				return domain.Subgoal{ID: domain.SubgoalID(s.GetId()), Title: s.GetTitle(), Done: s.GetDone(), Note: s.GetNote(), Steps: stepRangeFromProto(s.GetSteps())}
			}),
			Traces: commonproto.Map(g.GetTraces(), func(id string) domain.TraceID { return domain.TraceID(id) }),
			StepNotes: commonproto.Map(g.GetStepNotes(), func(n *uiv1.GoalStepNote) domain.StepNote {
				return domain.StepNote{Trace: domain.TraceID(n.GetTrace()), Step: domain.StepID(n.GetStep()), Note: n.GetNote()}
			}),
			Breakpoints: commonproto.Map(g.GetBreakpoints(), func(b *uiv1.GoalBreakpoint) domain.GoalBreakpoint {
				return domain.GoalBreakpoint{Component: domain.ComponentName(b.GetComponent()), Location: locationFromProto(b.GetLocation())}
			}),
			Snapshots: commonproto.Map(g.GetSnapshots(), func(id string) domain.SnapshotID { return domain.SnapshotID(id) }),
		},
		Closed: g.GetClosed(),
	}
}

// goalToProto は g を画面の API の形にし、読み手が UpdateGoal に添えるバージョンを入れる。ゴールの操作がない起動のしかたでは、
// バージョンを入れない（UpdateGoal も failed_precondition を返すので、添える先がない）。
func (s goalService) goalToProto(g domain.Goal) *uiv1.Goal {
	m := goalToProto(g)
	if s.cfg.Store != nil {
		m.Revision = string(s.cfg.Store.Revision(g))
	}
	return m
}

func goalToProto(g domain.Goal) *uiv1.Goal {
	return &uiv1.Goal{
		Id:         string(g.ID),
		Title:      g.Title,
		Object:     g.Object,
		Note:       g.Note,
		Conclusion: g.Conclusion,
		Closed:     g.Closed(),
		ClosedAt:   commonproto.TimeToProto(g.ClosedAt),
		Subgoals: commonproto.Map(g.Subgoals, func(s domain.Subgoal) *uiv1.GoalSubgoal {
			return &uiv1.GoalSubgoal{Id: string(s.ID), Title: s.Title, Done: s.Done, Note: s.Note, Steps: stepRangeToProto(s.Steps)}
		}),
		Traces: commonproto.Map(g.Traces, func(id domain.TraceID) string { return string(id) }),
		StepNotes: commonproto.Map(g.StepNotes, func(n domain.StepNote) *uiv1.GoalStepNote {
			return &uiv1.GoalStepNote{Trace: string(n.Trace), Step: string(n.Step), Note: n.Note}
		}),
		Breakpoints: commonproto.Map(g.Breakpoints, goalBreakpointToProto),
		Snapshots:   commonproto.Map(g.Snapshots, func(id domain.SnapshotID) string { return string(id) }),
		CreatedAt:   commonproto.TimeToProto(g.CreatedAt),
		UpdatedAt:   commonproto.TimeToProto(g.UpdatedAt),
		NotesMoved:  g.NotesMoved,
	}
}

func goalBreakpointToProto(b domain.GoalBreakpoint) *uiv1.GoalBreakpoint {
	return &uiv1.GoalBreakpoint{Component: string(b.Component), Location: locationToProto(b.Location)}
}

// stepRangeToProto は、サブゴールのステップの範囲を画面の API の形にする。範囲がなければ持たない。
func stepRangeToProto(r domain.StepRange) *uiv1.GoalStepRange {
	if r.IsZero() {
		return nil
	}
	return &uiv1.GoalStepRange{Trace: string(r.Trace), From: string(r.From), To: string(r.To), StepIds: traceproto.StepIDsToProto(r.StepIDs)}
}

func stepRangeFromProto(m *uiv1.GoalStepRange) domain.StepRange {
	return domain.StepRange{Trace: domain.TraceID(m.GetTrace()), From: domain.StepID(m.GetFrom()), To: domain.StepID(m.GetTo()), StepIDs: traceproto.StepIDsFromProto(m.GetStepIds())}
}
