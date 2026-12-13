// Package agentrpc は、エージェントの API（agent.API）を Connect で運ぶ（docs/decisions/0010-agent-api.md の
// 「決めたこと」の1）。.proto から生成した型（internal/gen/agent/v1）と domain の型のあいだの変換、誤りの写し方、
// サーバーとクライアントを持つ。
//
// 変換の関数は I/O を持たない純粋な関数にし、表で確かめる（docs/development/code-style.md）。domain の文字列の
// 定数は .proto の enum に写し、空の文字列は UNSPECIFIED に、UNSPECIFIED は空の文字列に戻す。知らない値は
// domain.ErrInvalidArgument にする。
package agentrpc

import (
	"fmt"
	"maps"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	agentv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
)

// enumTable は、domain の文字列の定数と .proto の enum の対応。空の文字列と 0（UNSPECIFIED）は表に入れない。
type enumTable[D ~string, P ~int32] map[D]P

func (t enumTable[D, P]) toProto(v D) (P, error) {
	if v == "" {
		return 0, nil
	}
	p, ok := t[v]
	if !ok {
		return 0, fmt.Errorf("unknown %T %q: %w", v, v, domain.ErrInvalidArgument)
	}
	return p, nil
}

func (t enumTable[D, P]) fromProto(p P) (D, error) {
	if p == 0 {
		return "", nil
	}
	for d, q := range t {
		if q == p {
			return d, nil
		}
	}
	var zero D
	return zero, fmt.Errorf("unknown %T %d: %w", p, p, domain.ErrInvalidArgument)
}

var (
	buildPhases = enumTable[domain.BuildPhase, agentv1.BuildPhase]{
		domain.BuildNone:      agentv1.BuildPhase_BUILD_PHASE_NONE,
		domain.BuildRunning:   agentv1.BuildPhase_BUILD_PHASE_BUILDING,
		domain.BuildSucceeded: agentv1.BuildPhase_BUILD_PHASE_SUCCEEDED,
		domain.BuildFailed:    agentv1.BuildPhase_BUILD_PHASE_FAILED,
	}
	componentStates = enumTable[domain.ComponentState, agentv1.ComponentState]{
		domain.StateStopped:      agentv1.ComponentState_COMPONENT_STATE_STOPPED,
		domain.StateBuilding:     agentv1.ComponentState_COMPONENT_STATE_BUILDING,
		domain.StateInitializing: agentv1.ComponentState_COMPONENT_STATE_INITIALIZING,
		domain.StateRunning:      agentv1.ComponentState_COMPONENT_STATE_RUNNING,
		domain.StateShuttingDown: agentv1.ComponentState_COMPONENT_STATE_SHUTTING_DOWN,
		domain.StateFailed:       agentv1.ComponentState_COMPONENT_STATE_FAILED,
	}
	logKinds = enumTable[domain.LogKind, agentv1.LogKind]{
		domain.LogBuild: agentv1.LogKind_LOG_KIND_BUILD,
		domain.LogRun:   agentv1.LogKind_LOG_KIND_RUN,
	}
	detailLevels = enumTable[domain.DetailLevel, agentv1.DetailLevel]{
		domain.DetailStep: agentv1.DetailLevel_DETAIL_LEVEL_STEP,
		domain.DetailFull: agentv1.DetailLevel_DETAIL_LEVEL_FULL,
	}
)

// timeToProto は、ゼロの時刻を nil にする（ゼロのまま戻すため）。
func timeToProto(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// timeFromProto は、nil をゼロの時刻にする。
func timeFromProto(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

func cloneMap[K comparable, V any](m map[K]V) map[K]V {
	if m == nil {
		return nil
	}
	return maps.Clone(m)
}

func buildPlanToProto(p domain.BuildPlan) *agentv1.BuildPlan {
	r := p.Source.Resolved
	return &agentv1.BuildPlan{
		Source: &agentv1.BuildSource{
			Resolved: &commonv1.ResolvedSource{
				Spec:      &commonv1.SourceSpec{Location: r.Spec.Location, Ref: r.Spec.Ref, WorkingTree: r.Spec.WorkingTree},
				Commit:    r.Commit,
				RemoteUrl: r.RemoteURL,
				WorkTree:  r.WorkTree,
				Dirty:     r.Dirty,
			},
			Dir:       p.Source.Dir,
			GoVersion: p.Source.GoVersion,
		},
		Target:  p.Target,
		Command: &agentv1.Command{Args: p.Command.Args, Env: p.Command.Env, Dir: p.Command.Dir},
		Binary:  p.Binary,
	}
}

func buildPlanFromProto(p *agentv1.BuildPlan) domain.BuildPlan {
	r := p.GetSource().GetResolved()
	return domain.BuildPlan{
		Source: domain.BuildSource{
			Resolved: domain.ResolvedSource{
				Spec: domain.SourceSpec{
					Location:    r.GetSpec().GetLocation(),
					Ref:         r.GetSpec().GetRef(),
					WorkingTree: r.GetSpec().GetWorkingTree(),
				},
				Commit:    r.GetCommit(),
				RemoteURL: r.GetRemoteUrl(),
				WorkTree:  r.GetWorkTree(),
				Dirty:     r.GetDirty(),
			},
			Dir:       p.GetSource().GetDir(),
			GoVersion: p.GetSource().GetGoVersion(),
		},
		Target:  p.GetTarget(),
		Command: domain.Command{Args: p.GetCommand().GetArgs(), Env: p.GetCommand().GetEnv(), Dir: p.GetCommand().GetDir()},
		Binary:  p.GetBinary(),
	}
}

func settingsToProto(s domain.Settings) *commonv1.Settings {
	return &commonv1.Settings{Flags: cloneMap(s.Flags), FeatureGates: cloneMap(s.FeatureGates)}
}

func settingsFromProto(s *commonv1.Settings) domain.Settings {
	return domain.Settings{Flags: cloneMap(s.GetFlags()), FeatureGates: cloneMap(s.GetFeatureGates())}
}

func buildStatusToProto(s domain.BuildStatus) (*agentv1.BuildStatus, error) {
	phase, err := buildPhases.toProto(s.Phase)
	if err != nil {
		return nil, err
	}
	return &agentv1.BuildStatus{Phase: phase, Time: timeToProto(s.Time), Reason: s.Reason, StartedAfter: s.StartedAfter}, nil
}

func buildStatusFromProto(s *agentv1.BuildStatus) (domain.BuildStatus, error) {
	phase, err := buildPhases.fromProto(s.GetPhase())
	if err != nil {
		return domain.BuildStatus{}, err
	}
	return domain.BuildStatus{Phase: phase, Time: timeFromProto(s.GetTime()), Reason: s.GetReason(), StartedAfter: s.GetStartedAfter()}, nil
}

func processToProto(p domain.Process) *agentv1.Process {
	return &agentv1.Process{Component: string(p.Component), Pid: int64(p.PID), BinaryPath: p.BinaryPath}
}

func processFromProto(p *agentv1.Process) domain.Process {
	return domain.Process{Component: domain.ComponentName(p.GetComponent()), PID: int(p.GetPid()), BinaryPath: p.GetBinaryPath()}
}

func stateChangeToProto(c domain.StateChange) (*agentv1.StateChange, error) {
	state, err := componentStates.toProto(c.State)
	if err != nil {
		return nil, err
	}
	build, err := buildStatusToProto(c.Build)
	if err != nil {
		return nil, err
	}
	return &agentv1.StateChange{Component: string(c.Component), State: state, Build: build, Time: timeToProto(c.Time), Reason: c.Reason}, nil
}

func stateChangeFromProto(c *agentv1.StateChange) (domain.StateChange, error) {
	state, err := componentStates.fromProto(c.GetState())
	if err != nil {
		return domain.StateChange{}, err
	}
	build, err := buildStatusFromProto(c.GetBuild())
	if err != nil {
		return domain.StateChange{}, err
	}
	return domain.StateChange{
		Component: domain.ComponentName(c.GetComponent()),
		State:     state,
		Build:     build,
		Time:      timeFromProto(c.GetTime()),
		Reason:    c.GetReason(),
	}, nil
}

func logLineToProto(l domain.LogLine) (*agentv1.LogLine, error) {
	kind, err := logKinds.toProto(l.Kind)
	if err != nil {
		return nil, err
	}
	return &agentv1.LogLine{Component: string(l.Component), Kind: kind, Time: timeToProto(l.Time), Text: l.Text}, nil
}

func logLineFromProto(l *agentv1.LogLine) (domain.LogLine, error) {
	kind, err := logKinds.fromProto(l.GetKind())
	if err != nil {
		return domain.LogLine{}, err
	}
	return domain.LogLine{Component: domain.ComponentName(l.GetComponent()), Kind: kind, Time: timeFromProto(l.GetTime()), Text: l.GetText()}, nil
}

func probeToProto(p domain.Probe) (*agentv1.Probe, error) {
	detail, err := detailLevels.toProto(p.Detail)
	if err != nil {
		return nil, err
	}
	extract := make([]*agentv1.Extraction, 0, len(p.Extract))
	for _, e := range p.Extract {
		extract = append(extract, &agentv1.Extraction{Name: e.Name, Expr: e.Expr})
	}
	return &agentv1.Probe{
		Id:        string(p.ID),
		Component: string(p.Component),
		Function:  p.Function,
		File:      p.File,
		Line:      int64(p.Line),
		Return:    p.Return,
		Detail:    detail,
		Condition: p.Condition,
		Extract:   extract,
		StepKind:  p.StepKind,
	}, nil
}

func probeFromProto(p *agentv1.Probe) (domain.Probe, error) {
	detail, err := detailLevels.fromProto(p.GetDetail())
	if err != nil {
		return domain.Probe{}, err
	}
	var extract []domain.Extraction
	for _, e := range p.GetExtract() {
		extract = append(extract, domain.Extraction{Name: e.GetName(), Expr: e.GetExpr()})
	}
	return domain.Probe{
		ID:        domain.ProbeID(p.GetId()),
		Component: domain.ComponentName(p.GetComponent()),
		Function:  p.GetFunction(),
		File:      p.GetFile(),
		Line:      int(p.GetLine()),
		Return:    p.GetReturn(),
		Detail:    detail,
		Condition: p.GetCondition(),
		Extract:   extract,
		StepKind:  p.GetStepKind(),
	}, nil
}

func probesToProto(ps []domain.Probe) ([]*agentv1.Probe, error) {
	out := make([]*agentv1.Probe, 0, len(ps))
	for _, p := range ps {
		q, err := probeToProto(p)
		if err != nil {
			return nil, fmt.Errorf("probe %q: %w", p.ID, err)
		}
		out = append(out, q)
	}
	return out, nil
}

func probesFromProto(ps []*agentv1.Probe) ([]domain.Probe, error) {
	out := make([]domain.Probe, 0, len(ps))
	for _, p := range ps {
		q, err := probeFromProto(p)
		if err != nil {
			return nil, fmt.Errorf("probe %q: %w", p.GetId(), err)
		}
		out = append(out, q)
	}
	return out, nil
}

func framesToProto(fs []domain.Frame) []*commonv1.Frame {
	out := make([]*commonv1.Frame, 0, len(fs))
	for _, f := range fs {
		out = append(out, frameToProto(f))
	}
	return out
}

func framesFromProto(fs []*commonv1.Frame) []domain.Frame {
	var out []domain.Frame
	for _, f := range fs {
		out = append(out, frameFromProto(f))
	}
	return out
}

func valueToProto(v domain.Value) *commonv1.Value {
	return &commonv1.Value{
		Name:         v.Name,
		Type:         v.Type,
		ConcreteType: v.ConcreteType,
		Text:         v.Text,
		Children:     valuesToProto(v.Children),
		Ref:          string(v.Ref),
		Unreadable:   v.Unreadable,
	}
}

func valueFromProto(v *commonv1.Value) domain.Value {
	return domain.Value{
		Name:         v.GetName(),
		Type:         v.GetType(),
		ConcreteType: v.GetConcreteType(),
		Text:         v.GetText(),
		Children:     valuesFromProto(v.GetChildren()),
		Ref:          domain.ValueRef(v.GetRef()),
		Unreadable:   v.GetUnreadable(),
	}
}

func valuesToProto(vs []domain.Value) []*commonv1.Value {
	if vs == nil {
		return nil
	}
	out := make([]*commonv1.Value, 0, len(vs))
	for _, v := range vs {
		out = append(out, valueToProto(v))
	}
	return out
}

func valuesFromProto(vs []*commonv1.Value) []domain.Value {
	var out []domain.Value
	for _, v := range vs {
		out = append(out, valueFromProto(v))
	}
	return out
}

func frameValuesToProto(fvs []domain.FrameValues) []*commonv1.FrameValues {
	out := make([]*commonv1.FrameValues, 0, len(fvs))
	for _, fv := range fvs {
		out = append(out, &commonv1.FrameValues{Args: valuesToProto(fv.Args), Locals: valuesToProto(fv.Locals)})
	}
	return out
}

func frameValuesFromProto(fvs []*commonv1.FrameValues) []domain.FrameValues {
	var out []domain.FrameValues
	for _, fv := range fvs {
		out = append(out, domain.FrameValues{Args: valuesFromProto(fv.GetArgs()), Locals: valuesFromProto(fv.GetLocals())})
	}
	return out
}

func eventToProto(e domain.Event) *agentv1.Event {
	return &agentv1.Event{
		Probe:     string(e.Probe),
		Component: string(e.Component),
		Function:  e.Function,
		Goroutine: int64(e.Goroutine),
		Time:      timeToProto(e.Time),
		Stack:     framesToProto(e.Stack),
		Values:    frameValuesToProto(e.Values),
		Extracted: cloneMap(e.Extracted),
		Lost:      int64(e.Lost),
	}
}

func eventFromProto(e *agentv1.Event) domain.Event {
	return domain.Event{
		Probe:     domain.ProbeID(e.GetProbe()),
		Component: domain.ComponentName(e.GetComponent()),
		Function:  e.GetFunction(),
		Goroutine: domain.GoroutineID(e.GetGoroutine()),
		Time:      timeFromProto(e.GetTime()),
		Stack:     framesFromProto(e.GetStack()),
		Values:    frameValuesFromProto(e.GetValues()),
		Extracted: cloneMap(e.GetExtracted()),
		Lost:      int(e.GetLost()),
	}
}

func locationToProto(l domain.Location) *agentv1.Location {
	return &agentv1.Location{File: l.File, Line: int64(l.Line), Function: l.Function}
}

func locationFromProto(l *agentv1.Location) domain.Location {
	return domain.Location{File: l.GetFile(), Line: int(l.GetLine()), Function: l.GetFunction()}
}

func breakpointToProto(b domain.Breakpoint) *agentv1.Breakpoint {
	return &agentv1.Breakpoint{Id: string(b.ID), Location: locationToProto(b.Location)}
}

func breakpointFromProto(b *agentv1.Breakpoint) domain.Breakpoint {
	return domain.Breakpoint{ID: domain.BreakpointID(b.GetId()), Location: locationFromProto(b.GetLocation())}
}

func stopEventToProto(s domain.StopEvent) *agentv1.StopEvent {
	return &agentv1.StopEvent{Breakpoint: string(s.Breakpoint), Goroutine: int64(s.Goroutine), Time: timeToProto(s.Time)}
}

func stopEventFromProto(s *agentv1.StopEvent) domain.StopEvent {
	return domain.StopEvent{Breakpoint: domain.BreakpointID(s.GetBreakpoint()), Goroutine: domain.GoroutineID(s.GetGoroutine()), Time: timeFromProto(s.GetTime())}
}

func componentDumpToProto(d domain.ComponentDump) *agentv1.ComponentDump {
	return &agentv1.ComponentDump{Component: string(d.Component), Pid: int64(d.PID), Size: d.Size}
}

func componentDumpFromProto(d *agentv1.ComponentDump) domain.ComponentDump {
	return domain.ComponentDump{Component: domain.ComponentName(d.GetComponent()), PID: int(d.GetPid()), Size: d.GetSize()}
}

func processesToProto(ps []domain.Process) []*agentv1.Process {
	out := make([]*agentv1.Process, 0, len(ps))
	for _, p := range ps {
		out = append(out, processToProto(p))
	}
	return out
}

func processesFromProto(ps []*agentv1.Process) []domain.Process {
	var out []domain.Process
	for _, p := range ps {
		out = append(out, processFromProto(p))
	}
	return out
}

func frameToProto(f domain.Frame) *commonv1.Frame {
	return &commonv1.Frame{Function: f.Function, File: f.File, Line: int64(f.Line)}
}

func frameFromProto(f *commonv1.Frame) domain.Frame {
	return domain.Frame{Function: f.GetFunction(), File: f.GetFile(), Line: int(f.GetLine())}
}

func goroutinesToProto(gs []domain.Goroutine) []*agentv1.Goroutine {
	out := make([]*agentv1.Goroutine, 0, len(gs))
	for _, g := range gs {
		out = append(out, &agentv1.Goroutine{Id: int64(g.ID), Current: frameToProto(g.Current), Start: g.Start})
	}
	return out
}

func goroutinesFromProto(gs []*agentv1.Goroutine) []domain.Goroutine {
	var out []domain.Goroutine
	for _, g := range gs {
		out = append(out, domain.Goroutine{ID: domain.GoroutineID(g.GetId()), Current: frameFromProto(g.GetCurrent()), Start: g.GetStart()})
	}
	return out
}
