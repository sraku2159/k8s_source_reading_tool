package agentrpc

import (
	"context"
	"net/http"
	"slices"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/snapshotproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	agentv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1/agentv1connect"
)

// ServerConfig は NewHandler の設定。
type ServerConfig struct {
	// Heartbeat は、ストリームの中で空のメッセージを送る間隔。0 なら DefaultHeartbeat。
	Heartbeat time.Duration
	// Sandboxes は、NewServer が SandboxService で受け付ける Pod のサンドボックス（模擬する Node の Box だけ。
	// docs/decisions/0024-pod-sandbox-and-node-runtime.md）。nil なら受け付けない（呼び出し側には CodeUnimplemented）。
	Sandboxes agent.SandboxAPI
}

// NewHandler は、api を Connect で受け付けるハンドラと、それを置くパスを返す。相手の確かめ方（mTLS）は、
// ハンドラを置く http.Server の TLS の設定（ServerTLSConfig）で行う。
func NewHandler(api agent.API, cfg ServerConfig) (string, http.Handler) {
	if cfg.Heartbeat <= 0 {
		cfg.Heartbeat = DefaultHeartbeat
	}
	return agentv1connect.NewAgentServiceHandler(&server{api: api, heartbeat: cfg.Heartbeat})
}

// NewServer は、api を、creds の Box の証明書による mTLS（ServerTLSConfig）でだけ受け付ける http.Server を返す。
// 呼び出し側は ServeTLS(ln, "", "") で待ち受ける（証明書は TLSConfig に入っている）。TLS なしで受け付ける道は
// 作らない（エージェントの API はプロセスの起動や追跡のアタッチができるため。0006、0010）。
func NewServer(api agent.API, creds domain.AgentCredentials, cfg ServerConfig) (*http.Server, error) {
	tlsConfig, err := ServerTLSConfig(creds)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle(NewHandler(api, cfg))
	if cfg.Sandboxes != nil {
		mux.Handle(NewSandboxHandler(cfg.Sandboxes))
	}
	return &http.Server{
		Handler:           mux,
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 10 * time.Second,
	}, nil
}

type server struct {
	api       agent.API
	heartbeat time.Duration
}

var _ agentv1connect.AgentServiceHandler = (*server)(nil)

func reply[T any](msg *T, err error) (*connect.Response[T], error) {
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(msg), nil
}

func (s *server) Build(ctx context.Context, req *connect.Request[agentv1.BuildRequest]) (*connect.Response[agentv1.BuildResponse], error) {
	m := req.Msg
	err := s.api.Build(ctx, domain.ComponentName(m.GetComponent()), buildPlanFromProto(m.GetPlan()), commonproto.SettingsFromProto(m.GetSettings()))
	return reply(&agentv1.BuildResponse{}, err)
}

func (s *server) InstallBuild(ctx context.Context, req *connect.Request[agentv1.InstallBuildRequest]) (*connect.Response[agentv1.InstallBuildResponse], error) {
	m := req.Msg
	err := s.api.InstallBuild(ctx, domain.ComponentName(m.GetComponent()), m.GetBinary(), commonproto.SettingsFromProto(m.GetSettings()))
	return reply(&agentv1.InstallBuildResponse{}, err)
}

func (s *server) MarkBuildRunning(ctx context.Context, req *connect.Request[agentv1.MarkBuildRunningRequest]) (*connect.Response[agentv1.MarkBuildRunningResponse], error) {
	err := s.api.MarkBuildRunning(ctx, domain.ComponentName(req.Msg.GetComponent()))
	return reply(&agentv1.MarkBuildRunningResponse{}, err)
}

func (s *server) MarkBuildFailed(ctx context.Context, req *connect.Request[agentv1.MarkBuildFailedRequest]) (*connect.Response[agentv1.MarkBuildFailedResponse], error) {
	m := req.Msg
	err := s.api.MarkBuildFailed(ctx, domain.ComponentName(m.GetComponent()), m.GetReason())
	return reply(&agentv1.MarkBuildFailedResponse{}, err)
}

func (s *server) LastBuild(ctx context.Context, req *connect.Request[agentv1.LastBuildRequest]) (*connect.Response[agentv1.LastBuildResponse], error) {
	st, err := s.api.LastBuild(ctx, domain.ComponentName(req.Msg.GetComponent()))
	if err != nil {
		return reply[agentv1.LastBuildResponse](nil, err)
	}
	p, err := buildStatusToProto(st)
	return reply(&agentv1.LastBuildResponse{Status: p}, err)
}

func (s *server) Start(ctx context.Context, req *connect.Request[agentv1.StartRequest]) (*connect.Response[agentv1.StartResponse], error) {
	p, err := s.api.Start(ctx, domain.ComponentName(req.Msg.GetComponent()))
	return reply(&agentv1.StartResponse{Process: processToProto(p)}, err)
}

func (s *server) StartHeld(ctx context.Context, req *connect.Request[agentv1.StartHeldRequest]) (*connect.Response[agentv1.StartHeldResponse], error) {
	p, err := s.api.StartHeld(ctx, domain.ComponentName(req.Msg.GetComponent()))
	return reply(&agentv1.StartHeldResponse{Process: processToProto(p)}, err)
}

func (s *server) Release(ctx context.Context, req *connect.Request[agentv1.ReleaseRequest]) (*connect.Response[agentv1.ReleaseResponse], error) {
	err := s.api.Release(ctx, domain.ComponentName(req.Msg.GetComponent()))
	return reply(&agentv1.ReleaseResponse{}, err)
}

func (s *server) Stop(ctx context.Context, req *connect.Request[agentv1.StopRequest]) (*connect.Response[agentv1.StopResponse], error) {
	return reply(&agentv1.StopResponse{}, s.api.Stop(ctx, domain.ComponentName(req.Msg.GetComponent())))
}

func (s *server) Restart(ctx context.Context, req *connect.Request[agentv1.RestartRequest]) (*connect.Response[agentv1.RestartResponse], error) {
	p, err := s.api.Restart(ctx, domain.ComponentName(req.Msg.GetComponent()))
	return reply(&agentv1.RestartResponse{Process: processToProto(p)}, err)
}

func (s *server) State(ctx context.Context, req *connect.Request[agentv1.StateRequest]) (*connect.Response[agentv1.StateResponse], error) {
	st, err := s.api.State(ctx, domain.ComponentName(req.Msg.GetComponent()))
	if err != nil {
		return reply[agentv1.StateResponse](nil, err)
	}
	p, err := componentStates.toProto(st)
	return reply(&agentv1.StateResponse{State: p}, err)
}

func (s *server) States(ctx context.Context, _ *connect.Request[agentv1.StatesRequest], stream *connect.ServerStream[agentv1.StatesResponse]) error {
	in, err := s.api.States(ctx)
	if err != nil {
		return toConnectError(err)
	}
	return serveStream(ctx, nil, in, stream, s.heartbeat,
		func(c domain.StateChange) (*agentv1.StatesResponse, error) {
			p, err := stateChangeToProto(c)
			return &agentv1.StatesResponse{Message: &agentv1.StatesResponse_Change{Change: p}}, err
		},
		func() *agentv1.StatesResponse {
			return &agentv1.StatesResponse{Message: &agentv1.StatesResponse_Heartbeat{Heartbeat: &agentv1.Heartbeat{}}}
		})
}

func (s *server) Running(ctx context.Context, req *connect.Request[agentv1.RunningRequest]) (*connect.Response[agentv1.RunningResponse], error) {
	p, err := s.api.Running(ctx, domain.ComponentName(req.Msg.GetComponent()))
	return reply(&agentv1.RunningResponse{Process: processToProto(p)}, err)
}

func (s *server) LoadedSettings(ctx context.Context, req *connect.Request[agentv1.LoadedSettingsRequest]) (*connect.Response[agentv1.LoadedSettingsResponse], error) {
	st, err := s.api.LoadedSettings(ctx, domain.ComponentName(req.Msg.GetComponent()))
	return reply(&agentv1.LoadedSettingsResponse{Settings: commonproto.SettingsToProto(st)}, err)
}

func (s *server) Logs(ctx context.Context, req *connect.Request[agentv1.LogsRequest], stream *connect.ServerStream[agentv1.LogsResponse]) error {
	kind, err := logKinds.fromProto(req.Msg.GetKind())
	if err != nil {
		return toConnectError(err)
	}
	in, err := s.api.Logs(ctx, domain.ComponentName(req.Msg.GetComponent()), kind)
	if err != nil {
		return toConnectError(err)
	}
	return serveStream(ctx, nil, in, stream, s.heartbeat,
		func(l domain.LogLine) (*agentv1.LogsResponse, error) {
			p, err := logLineToProto(l)
			return &agentv1.LogsResponse{Message: &agentv1.LogsResponse_Line{Line: p}}, err
		},
		func() *agentv1.LogsResponse {
			return &agentv1.LogsResponse{Message: &agentv1.LogsResponse_Heartbeat{Heartbeat: &agentv1.Heartbeat{}}}
		})
}

func (s *server) ResetData(ctx context.Context, req *connect.Request[agentv1.ResetDataRequest]) (*connect.Response[agentv1.ResetDataResponse], error) {
	return reply(&agentv1.ResetDataResponse{}, s.api.ResetData(ctx, domain.ComponentName(req.Msg.GetComponent())))
}

func (s *server) SetArgChanges(ctx context.Context, req *connect.Request[agentv1.SetArgChangesRequest]) (*connect.Response[agentv1.SetArgChangesResponse], error) {
	m := req.Msg
	changes := domain.ArgChanges{Remove: m.GetRemove(), Add: m.GetAdd(), Env: m.GetEnv()}
	return reply(&agentv1.SetArgChangesResponse{}, s.api.SetArgChanges(ctx, domain.ComponentName(m.GetComponent()), changes))
}

func (s *server) RecordDataWriter(ctx context.Context, req *connect.Request[agentv1.RecordDataWriterRequest]) (*connect.Response[agentv1.RecordDataWriterResponse], error) {
	m := req.Msg
	return reply(&agentv1.RecordDataWriterResponse{}, s.api.RecordDataWriter(ctx, domain.ComponentName(m.GetComponent()), dataWriterFromProto(m.GetWriter())))
}

func (s *server) DataHistory(ctx context.Context, req *connect.Request[agentv1.DataHistoryRequest]) (*connect.Response[agentv1.DataHistoryResponse], error) {
	h, err := s.api.DataHistory(ctx, domain.ComponentName(req.Msg.GetComponent()))
	return reply(&agentv1.DataHistoryResponse{History: dataHistoryToProto(h)}, err)
}

func (s *server) AttachTrace(ctx context.Context, req *connect.Request[agentv1.AttachTraceRequest]) (*connect.Response[agentv1.AttachTraceResponse], error) {
	id, err := s.api.AttachTrace(ctx, processFromProto(req.Msg.GetProcess()))
	return reply(&agentv1.AttachTraceResponse{TraceId: string(id)}, err)
}

func (s *server) SetProbes(ctx context.Context, req *connect.Request[agentv1.SetProbesRequest]) (*connect.Response[agentv1.SetProbesResponse], error) {
	probes, err := probesFromProto(req.Msg.GetProbes())
	if err != nil {
		return reply[agentv1.SetProbesResponse](nil, err)
	}
	rejected, err := s.api.SetProbes(ctx, agent.TraceID(req.Msg.GetTraceId()), probes)
	return reply(&agentv1.SetProbesResponse{Rejected: commonproto.Map(rejected, func(r domain.RejectedProbe) *agentv1.RejectedProbe {
		return &agentv1.RejectedProbe{Id: string(r.ID), Reason: r.Reason, Cause: string(r.Cause), Variables: slices.Clone(r.Variables)}
	})}, err)
}

func (s *server) TraceEvents(ctx context.Context, req *connect.Request[agentv1.TraceEventsRequest], stream *connect.ServerStream[agentv1.TraceEventsResponse]) error {
	in, err := s.api.TraceEvents(ctx, agent.TraceID(req.Msg.GetTraceId()))
	if err != nil {
		return toConnectError(err)
	}
	return serveAttached(ctx, in.C, stream, s.heartbeat,
		func(e domain.TracerEvent) (*agentv1.TraceEventsResponse, error) {
			p, err := tracerEventToProto(e)
			if err != nil {
				return nil, err
			}
			return &agentv1.TraceEventsResponse{Message: &agentv1.TraceEventsResponse_Event{Event: p}}, nil
		},
		func() *agentv1.TraceEventsResponse {
			return &agentv1.TraceEventsResponse{Message: &agentv1.TraceEventsResponse_Heartbeat{Heartbeat: &agentv1.Heartbeat{}}}
		})
}

func (s *server) DetachTrace(ctx context.Context, req *connect.Request[agentv1.DetachTraceRequest]) (*connect.Response[agentv1.DetachTraceResponse], error) {
	return reply(&agentv1.DetachTraceResponse{}, s.api.DetachTrace(ctx, agent.TraceID(req.Msg.GetTraceId())))
}

func (s *server) AttachDebug(ctx context.Context, req *connect.Request[agentv1.AttachDebugRequest]) (*connect.Response[agentv1.AttachDebugResponse], error) {
	id, err := s.api.AttachDebug(ctx, processFromProto(req.Msg.GetProcess()))
	return reply(&agentv1.AttachDebugResponse{DebugId: string(id)}, err)
}

func (s *server) SetBreakpoint(ctx context.Context, req *connect.Request[agentv1.SetBreakpointRequest]) (*connect.Response[agentv1.SetBreakpointResponse], error) {
	bp, err := s.api.SetBreakpoint(ctx, agent.DebugID(req.Msg.GetDebugId()), locationFromProto(req.Msg.GetLocation()))
	return reply(&agentv1.SetBreakpointResponse{Breakpoint: breakpointToProto(bp)}, err)
}

func (s *server) ClearBreakpoint(ctx context.Context, req *connect.Request[agentv1.ClearBreakpointRequest]) (*connect.Response[agentv1.ClearBreakpointResponse], error) {
	err := s.api.ClearBreakpoint(ctx, agent.DebugID(req.Msg.GetDebugId()), domain.BreakpointID(req.Msg.GetBreakpointId()))
	return reply(&agentv1.ClearBreakpointResponse{}, err)
}

func (s *server) Stack(ctx context.Context, req *connect.Request[agentv1.StackRequest]) (*connect.Response[agentv1.StackResponse], error) {
	frames, values, err := s.api.Stack(ctx, agent.DebugID(req.Msg.GetDebugId()), domain.GoroutineID(req.Msg.GetGoroutine()), int(req.Msg.GetDepth()))
	return reply(&agentv1.StackResponse{Frames: commonproto.FramesToProto(frames), Values: commonproto.FrameValuesToProto(values)}, err)
}

func (s *server) LoadValue(ctx context.Context, req *connect.Request[agentv1.LoadValueRequest]) (*connect.Response[agentv1.LoadValueResponse], error) {
	v, err := s.api.LoadValue(ctx, agent.DebugID(req.Msg.GetDebugId()), domain.ValueRef(req.Msg.GetRef()))
	return reply(&agentv1.LoadValueResponse{Value: commonproto.ValueToProto(v)}, err)
}

func (s *server) Continue(ctx context.Context, req *connect.Request[agentv1.ContinueRequest]) (*connect.Response[agentv1.ContinueResponse], error) {
	return reply(&agentv1.ContinueResponse{}, s.api.Continue(ctx, agent.DebugID(req.Msg.GetDebugId())))
}

func (s *server) Stopped(ctx context.Context, req *connect.Request[agentv1.StoppedRequest], stream *connect.ServerStream[agentv1.StoppedResponse]) error {
	in, err := s.api.Stopped(ctx, agent.DebugID(req.Msg.GetDebugId()))
	if err != nil {
		return toConnectError(err)
	}
	return serveAttached(ctx, in.C, stream, s.heartbeat,
		func(e domain.StopEvent) (*agentv1.StoppedResponse, error) {
			return &agentv1.StoppedResponse{Message: &agentv1.StoppedResponse_Stop{Stop: stopEventToProto(e)}}, nil
		},
		func() *agentv1.StoppedResponse {
			return &agentv1.StoppedResponse{Message: &agentv1.StoppedResponse_Heartbeat{Heartbeat: &agentv1.Heartbeat{}}}
		})
}

func (s *server) DetachDebug(ctx context.Context, req *connect.Request[agentv1.DetachDebugRequest]) (*connect.Response[agentv1.DetachDebugResponse], error) {
	return reply(&agentv1.DetachDebugResponse{}, s.api.DetachDebug(ctx, agent.DebugID(req.Msg.GetDebugId())))
}

func (s *server) FreezeForSnapshot(ctx context.Context, req *connect.Request[agentv1.FreezeForSnapshotRequest]) (*connect.Response[agentv1.FreezeForSnapshotResponse], error) {
	return reply(&agentv1.FreezeForSnapshotResponse{}, s.api.FreezeForSnapshot(ctx, processesFromProto(req.Msg.GetProcesses())))
}

func (s *server) DumpForSnapshot(ctx context.Context, req *connect.Request[agentv1.DumpForSnapshotRequest]) (*connect.Response[agentv1.DumpForSnapshotResponse], error) {
	d, err := s.api.DumpForSnapshot(ctx, domain.SnapshotID(req.Msg.GetSnapshotId()), processFromProto(req.Msg.GetProcess()))
	return reply(&agentv1.DumpForSnapshotResponse{Dump: snapshotproto.DumpToProto(d)}, err)
}

func (s *server) ThawAfterSnapshot(ctx context.Context, _ *connect.Request[agentv1.ThawAfterSnapshotRequest]) (*connect.Response[agentv1.ThawAfterSnapshotResponse], error) {
	return reply(&agentv1.ThawAfterSnapshotResponse{}, s.api.ThawAfterSnapshot(ctx))
}

func (s *server) RecordSnapshot(ctx context.Context, req *connect.Request[agentv1.RecordSnapshotRequest]) (*connect.Response[agentv1.RecordSnapshotResponse], error) {
	return reply(&agentv1.RecordSnapshotResponse{}, s.api.RecordSnapshot(ctx, snapshotproto.RecordFromProto(req.Msg.GetRecord())))
}

func (s *server) ListSnapshots(ctx context.Context, _ *connect.Request[agentv1.ListSnapshotsRequest]) (*connect.Response[agentv1.ListSnapshotsResponse], error) {
	list, err := s.api.ListSnapshots(ctx)
	return reply(&agentv1.ListSnapshotsResponse{Snapshots: commonproto.Map(list, storedSnapshotToProto)}, err)
}

func (s *server) DeleteSnapshot(ctx context.Context, req *connect.Request[agentv1.DeleteSnapshotRequest]) (*connect.Response[agentv1.DeleteSnapshotResponse], error) {
	return reply(&agentv1.DeleteSnapshotResponse{}, s.api.DeleteSnapshot(ctx, domain.SnapshotID(req.Msg.GetSnapshotId())))
}

func (s *server) OpenSnapshot(ctx context.Context, req *connect.Request[agentv1.OpenSnapshotRequest]) (*connect.Response[agentv1.OpenSnapshotResponse], error) {
	id, err := s.api.OpenSnapshot(ctx, domain.SnapshotID(req.Msg.GetSnapshotId()), domain.ComponentName(req.Msg.GetComponent()))
	return reply(&agentv1.OpenSnapshotResponse{ViewId: string(id)}, err)
}

func (s *server) SnapshotGoroutines(ctx context.Context, req *connect.Request[agentv1.SnapshotGoroutinesRequest]) (*connect.Response[agentv1.SnapshotGoroutinesResponse], error) {
	gs, err := s.api.SnapshotGoroutines(ctx, agent.SnapshotViewID(req.Msg.GetViewId()))
	return reply(&agentv1.SnapshotGoroutinesResponse{Goroutines: goroutinesToProto(gs)}, err)
}

func (s *server) SnapshotStack(ctx context.Context, req *connect.Request[agentv1.SnapshotStackRequest]) (*connect.Response[agentv1.SnapshotStackResponse], error) {
	frames, values, err := s.api.SnapshotStack(ctx, agent.SnapshotViewID(req.Msg.GetViewId()), domain.GoroutineID(req.Msg.GetGoroutine()), int(req.Msg.GetDepth()))
	return reply(&agentv1.SnapshotStackResponse{Frames: commonproto.FramesToProto(frames), Values: commonproto.FrameValuesToProto(values)}, err)
}

func (s *server) SnapshotLoadValue(ctx context.Context, req *connect.Request[agentv1.SnapshotLoadValueRequest]) (*connect.Response[agentv1.SnapshotLoadValueResponse], error) {
	v, err := s.api.SnapshotLoadValue(ctx, agent.SnapshotViewID(req.Msg.GetViewId()), domain.ValueRef(req.Msg.GetRef()))
	return reply(&agentv1.SnapshotLoadValueResponse{Value: commonproto.ValueToProto(v)}, err)
}

func (s *server) CloseSnapshot(ctx context.Context, req *connect.Request[agentv1.CloseSnapshotRequest]) (*connect.Response[agentv1.CloseSnapshotResponse], error) {
	return reply(&agentv1.CloseSnapshotResponse{}, s.api.CloseSnapshot(ctx, agent.SnapshotViewID(req.Msg.GetViewId())))
}

func (s *server) AttachCapture(ctx context.Context, req *connect.Request[agentv1.AttachCaptureRequest]) (*connect.Response[agentv1.AttachCaptureResponse], error) {
	id, err := s.api.AttachCapture(ctx, processFromProto(req.Msg.GetProcess()))
	return reply(&agentv1.AttachCaptureResponse{CaptureSessionId: string(id)}, err)
}

func (s *server) SetCapturePlan(ctx context.Context, req *connect.Request[agentv1.SetCapturePlanRequest]) (*connect.Response[agentv1.SetCapturePlanResponse], error) {
	plan := capturePlanFromProto(req.Msg.GetPlan())
	return reply(&agentv1.SetCapturePlanResponse{}, s.api.SetCapturePlan(ctx, agent.CaptureSessionID(req.Msg.GetCaptureSessionId()), plan))
}

func (s *server) CaptureEvents(ctx context.Context, req *connect.Request[agentv1.CaptureEventsRequest], stream *connect.ServerStream[agentv1.CaptureEventsResponse]) error {
	in, err := s.api.CaptureEvents(ctx, agent.CaptureSessionID(req.Msg.GetCaptureSessionId()))
	if err != nil {
		return toConnectError(err)
	}
	return serveAttached(ctx, in.C, stream, s.heartbeat,
		func(e domain.CaptureEvent) (*agentv1.CaptureEventsResponse, error) {
			pe, err := captureEventToProto(e)
			if err != nil {
				return nil, err
			}
			return &agentv1.CaptureEventsResponse{Message: &agentv1.CaptureEventsResponse_Event{Event: pe}}, nil
		},
		func() *agentv1.CaptureEventsResponse {
			return &agentv1.CaptureEventsResponse{Message: &agentv1.CaptureEventsResponse_Heartbeat{Heartbeat: &agentv1.Heartbeat{}}}
		})
}

func (s *server) DetachCapture(ctx context.Context, req *connect.Request[agentv1.DetachCaptureRequest]) (*connect.Response[agentv1.DetachCaptureResponse], error) {
	return reply(&agentv1.DetachCaptureResponse{}, s.api.DetachCapture(ctx, agent.CaptureSessionID(req.Msg.GetCaptureSessionId())))
}

func (s *server) ListCaptures(ctx context.Context, _ *connect.Request[agentv1.ListCapturesRequest]) (*connect.Response[agentv1.ListCapturesResponse], error) {
	cs, unreadable, err := domain.SplitUnreadable(s.api.ListCaptures(ctx))
	return reply(&agentv1.ListCapturesResponse{Captures: capturesToProto(cs), Unreadable: commonproto.Map(unreadable, unreadableCaptureToProto)}, err)
}

func (s *server) OpenCapture(ctx context.Context, req *connect.Request[agentv1.OpenCaptureRequest]) (*connect.Response[agentv1.OpenCaptureResponse], error) {
	id, err := s.api.OpenCapture(ctx, domain.CaptureID(req.Msg.GetCaptureId()))
	return reply(&agentv1.OpenCaptureResponse{ViewId: string(id)}, err)
}

func (s *server) DeleteCapture(ctx context.Context, req *connect.Request[agentv1.DeleteCaptureRequest]) (*connect.Response[agentv1.DeleteCaptureResponse], error) {
	return reply(&agentv1.DeleteCaptureResponse{}, s.api.DeleteCapture(ctx, domain.CaptureID(req.Msg.GetCaptureId())))
}

func (s *server) AttachNet(ctx context.Context, req *connect.Request[agentv1.AttachNetRequest]) (*connect.Response[agentv1.AttachNetResponse], error) {
	id, err := s.api.AttachNet(ctx, domain.ComponentName(req.Msg.GetComponent()))
	return reply(&agentv1.AttachNetResponse{NetId: string(id)}, err)
}

func (s *server) NetEvents(ctx context.Context, req *connect.Request[agentv1.NetEventsRequest], stream *connect.ServerStream[agentv1.NetEventsResponse]) error {
	in, err := s.api.NetEvents(ctx, agent.NetID(req.Msg.GetNetId()))
	if err != nil {
		return toConnectError(err)
	}
	return serveAttached(ctx, in.C, stream, s.heartbeat,
		func(e domain.NetEvent) (*agentv1.NetEventsResponse, error) {
			p, err := netEventToProto(e)
			if err != nil {
				return nil, err
			}
			return &agentv1.NetEventsResponse{Message: &agentv1.NetEventsResponse_Event{Event: p}}, nil
		},
		func() *agentv1.NetEventsResponse {
			return &agentv1.NetEventsResponse{Message: &agentv1.NetEventsResponse_Heartbeat{Heartbeat: &agentv1.Heartbeat{}}}
		})
}

func (s *server) DetachNet(ctx context.Context, req *connect.Request[agentv1.DetachNetRequest]) (*connect.Response[agentv1.DetachNetResponse], error) {
	return reply(&agentv1.DetachNetResponse{}, s.api.DetachNet(ctx, agent.NetID(req.Msg.GetNetId())))
}

func (s *server) ReleaseAttachments(ctx context.Context, _ *connect.Request[agentv1.ReleaseAttachmentsRequest]) (*connect.Response[agentv1.ReleaseAttachmentsResponse], error) {
	return reply(&agentv1.ReleaseAttachmentsResponse{}, s.api.ReleaseAttachments(ctx))
}
