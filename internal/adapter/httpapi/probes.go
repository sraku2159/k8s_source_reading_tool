package httpapi

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/traceproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// Probes は、観測する箇所の一覧と、足す・外す・戻す（usecase.ProbeEditor が満たす、#399）。
type Probes interface {
	List(ctx context.Context, component domain.ComponentName, build domain.BuildSource) ([]usecase.ListedProbe, error)
	Set(ctx context.Context, p domain.Probe, build domain.BuildSource) error
	Remove(ctx context.Context, component domain.ComponentName, id domain.ProbeID, build domain.BuildSource) error
	Restore(ctx context.Context, component domain.ComponentName, id domain.ProbeID) error
}

var (
	_ Probes = (*usecase.ProbeEditor)(nil)
	_ Probes = (*usecase.GoalProbeEditor)(nil)
)

// probeService は ProbeService の実装。sources は、コンポーネントを最後にビルドした参照先（Cluster.Sources）。
type probeService struct {
	probes  Probes
	sources func() []usecase.ComponentSource
}

var _ uiv1connect.ProbeServiceHandler = probeService{}

var errNoProbes = fmt.Errorf("probe editing is not configured: %w", domain.ErrNotReady)

// ListProbes は uiv1connect.ProbeServiceHandler を満たす。
func (s probeService) ListProbes(ctx context.Context, req *connect.Request[uiv1.ListProbesRequest]) (*connect.Response[uiv1.ListProbesResponse], error) {
	if s.probes == nil {
		return nil, toConnectError(errNoProbes)
	}
	component := domain.ComponentName(req.Msg.GetComponent())
	src, err := s.source(component)
	if err != nil {
		return nil, toConnectError(err)
	}
	listed, err := s.probes.List(ctx, component, src)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListProbesResponse{Probes: commonproto.Map(listed, listedProbeToProto)}), nil
}

// SetProbe は uiv1connect.ProbeServiceHandler を満たす。
func (s probeService) SetProbe(ctx context.Context, req *connect.Request[uiv1.SetProbeRequest]) (*connect.Response[uiv1.SetProbeResponse], error) {
	def := req.Msg.GetDefinition()
	if def == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("definition is required"))
	}
	if s.probes == nil {
		return nil, toConnectError(errNoProbes)
	}
	p := probeFromProto(def)
	src, err := s.source(p.Component)
	if err != nil {
		return nil, toConnectError(err)
	}
	change, err := probeChange(s.probes.Set(ctx, p, src))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.SetProbeResponse{Change: change}), nil
}

// RemoveProbe は uiv1connect.ProbeServiceHandler を満たす。
func (s probeService) RemoveProbe(ctx context.Context, req *connect.Request[uiv1.RemoveProbeRequest]) (*connect.Response[uiv1.RemoveProbeResponse], error) {
	if s.probes == nil {
		return nil, toConnectError(errNoProbes)
	}
	component := domain.ComponentName(req.Msg.GetComponent())
	// まだビルドしていないコンポーネントでも外せるよう、ソースがなければゼロ値で外す（組み込みの ID かだけを確かめる）。
	src, err := s.source(component)
	if err != nil && !errors.Is(err, domain.ErrNotReady) {
		return nil, toConnectError(err)
	}
	change, err := probeChange(s.probes.Remove(ctx, component, domain.ProbeID(req.Msg.GetId()), src))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.RemoveProbeResponse{Change: change}), nil
}

// RestoreProbe は uiv1connect.ProbeServiceHandler を満たす。
func (s probeService) RestoreProbe(ctx context.Context, req *connect.Request[uiv1.RestoreProbeRequest]) (*connect.Response[uiv1.RestoreProbeResponse], error) {
	if s.probes == nil {
		return nil, toConnectError(errNoProbes)
	}
	change, err := probeChange(s.probes.Restore(ctx, domain.ComponentName(req.Msg.GetComponent()), domain.ProbeID(req.Msg.GetId())))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.RestoreProbeResponse{Change: change}), nil
}

// source は、component を最後にビルドしたソース（参照先と、重ねた書き換えのバージョン）を返す。まだビルドしていなければ
// domain.ErrNotReady を包んで返す。
func (s probeService) source(component domain.ComponentName) (domain.BuildSource, error) {
	if component == "" {
		return domain.BuildSource{}, fmt.Errorf("probes: component is required: %w", domain.ErrInvalidArgument)
	}
	var sources []usecase.ComponentSource
	if s.sources != nil {
		sources = s.sources()
	}
	i := slices.IndexFunc(sources, func(c usecase.ComponentSource) bool { return c.Component == component })
	if i < 0 {
		return domain.BuildSource{}, fmt.Errorf("probes of %s: the component has not been built yet: %w", component, domain.ErrNotReady)
	}
	return sources[i].Source.Build, nil
}

// probeChange は、変更の結果 err を応答に直す。変更は持ったが記録の途中のトレースに反映できなかった
// （usecase.ErrProbesNotApplied）なら、エラーにせず probeChangeToProto で返す。ほかのエラーは connect のエラーで返す。
func probeChange(err error) (*uiv1.ProbeChange, error) {
	if err != nil && !errors.Is(err, usecase.ErrProbesNotApplied) {
		return nil, toConnectError(err)
	}
	return probeChangeToProto(err), nil
}

// probeChangeToProto は、記録の途中のトレースに反映できなかったエラー err（なければ nil）を変換する。元のエラーの文と、新しく観測
// しなくなった定義と値（usecase.NotObservedError）を分けて入れる。
func probeChangeToProto(err error) *uiv1.ProbeChange {
	if err == nil {
		return &uiv1.ProbeChange{}
	}
	change := &uiv1.ProbeChange{NotApplied: err.Error(), OtherFailure: true}
	var notObserved *usecase.NotObservedError
	if errors.As(err, &notObserved) {
		change.Unplaced = commonproto.Map(notObserved.Unplaced, traceproto.UnplacedProbeToProto)
		change.MissingValues = commonproto.Map(notObserved.Missing, traceproto.MissingValueToProto)
		change.OtherFailure = notObserved.Other != nil
	}
	return change
}

func listedProbeToProto(l usecase.ListedProbe) *uiv1.ListedProbe {
	return &uiv1.ListedProbe{
		Definition:        probeToProto(l.Probe),
		Added:             l.Origin == usecase.ProbeAdded,
		Removed:           l.Removed,
		Replaces:          l.Replaces,
		Inactive:          l.Inactive,
		NotInEdit:         l.NotInEdit,
		Missing:           l.Missing,
		Unplaced:          unplacedReasonToProto(l.Unplaced),
		UnplacedLines:     commonproto.Map(l.UnplacedLines, func(n int) int64 { return int64(n) }),
		UnplacedVariables: slices.Clone(l.UnplacedVariables),
	}
}

// unplacedReasons は、置けなかった理由と ui.proto の値の対応。
var unplacedReasons = map[domain.UnplacedReason]uiv1.UnplacedReason{
	domain.UnplacedFileMissing:        uiv1.UnplacedReason_UNPLACED_REASON_FILE_MISSING,
	domain.UnplacedFunctionMissing:    uiv1.UnplacedReason_UNPLACED_REASON_FUNCTION_MISSING,
	domain.UnplacedLineNotFound:       uiv1.UnplacedReason_UNPLACED_REASON_LINE_NOT_FOUND,
	domain.UnplacedLineAmbiguous:      uiv1.UnplacedReason_UNPLACED_REASON_LINE_AMBIGUOUS,
	domain.UnplacedVariableMissing:    uiv1.UnplacedReason_UNPLACED_REASON_VARIABLE_MISSING,
	domain.UnplacedUncommittedChanges: uiv1.UnplacedReason_UNPLACED_REASON_UNCOMMITTED_CHANGES,
	domain.UnplacedSourceUnreadable:   uiv1.UnplacedReason_UNPLACED_REASON_SOURCE_UNREADABLE,
}

// unplacedReasonToProto は、置けなかった理由を ui.proto の値にする。空なら UNSPECIFIED。知らない理由は、置けなかった
// ことを隠さないように SOURCE_UNREADABLE にする。
func unplacedReasonToProto(r domain.UnplacedReason) uiv1.UnplacedReason {
	if r == "" {
		return uiv1.UnplacedReason_UNPLACED_REASON_UNSPECIFIED
	}
	if v, ok := unplacedReasons[r]; ok {
		return v
	}
	return uiv1.UnplacedReason_UNPLACED_REASON_SOURCE_UNREADABLE
}

func probeToProto(p domain.Probe) *uiv1.ProbeDefinition {
	return &uiv1.ProbeDefinition{
		Id:        string(p.ID),
		Component: string(p.Component),
		Function:  p.Function,
		File:      p.File,
		Line:      int64(p.Line),
		Return:    p.Return,
		Condition: p.Condition,
		Extract: commonproto.Map(p.Extract, func(e domain.Extraction) *uiv1.ProbeExtraction {
			return &uiv1.ProbeExtraction{Name: e.Name, Expr: e.Expr}
		}),
		StepKind:    p.StepKind,
		Description: p.Description,
	}
}

// probeFromProto は、UI の定義を domain.Probe に直す。詳しさはいつもステップだけ（詳しく記録するかは
// DetailedFunctionService で関数ごとに選ぶ。組み込みの probes.yaml と同じ）。行が int の範囲を超えるなら -1 にし、
// 検査（domain.Probe.Validate）でエラーにする。
func probeFromProto(p *uiv1.ProbeDefinition) domain.Probe {
	line := p.GetLine()
	if line != int64(int(line)) {
		line = -1
	}
	return domain.Probe{
		ID:        domain.ProbeID(p.GetId()),
		Component: domain.ComponentName(p.GetComponent()),
		Function:  p.GetFunction(),
		File:      p.GetFile(),
		Line:      int(line),
		Return:    p.GetReturn(),
		Condition: p.GetCondition(),
		Extract: commonproto.Map(p.GetExtract(), func(e *uiv1.ProbeExtraction) domain.Extraction {
			return domain.Extraction{Name: e.GetName(), Expr: e.GetExpr()}
		}),
		StepKind:    p.GetStepKind(),
		Description: p.GetDescription(),
		Detail:      domain.DetailStep,
	}
}
