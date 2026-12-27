package agentrpc

import (
	"context"
	"errors"
	"fmt"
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

// ClientConfig は NewClient の設定。
type ClientConfig struct {
	// HTTPClient は、Box のエージェントにつなぐ HTTP のクライアント。mTLS の設定（ClientTLSConfig）を持たせる。
	HTTPClient connect.HTTPClient
	// BaseURL は、エージェントの URL（例: https://kube-scheduler:7443）。
	BaseURL string
	// HeartbeatTimeout は、ストリームで何も来なければ切れたとみなす長さ。0 なら DefaultHeartbeatTimeout。
	HeartbeatTimeout time.Duration
}

// Client は、ネットワークの向こうのエージェントを agent.API として使うクライアント。
type Client struct {
	rpc     agentv1connect.AgentServiceClient
	timeout time.Duration
}

var _ agent.API = (*Client)(nil)

// NewClient は cfg の Client を返す。
func NewClient(cfg ClientConfig) (*Client, error) {
	if cfg.HTTPClient == nil || cfg.BaseURL == "" {
		return nil, fmt.Errorf("agent client: no HTTP client or base URL: %w", domain.ErrInvalidArgument)
	}
	if cfg.HeartbeatTimeout <= 0 {
		cfg.HeartbeatTimeout = DefaultHeartbeatTimeout
	}
	return &Client{rpc: agentv1connect.NewAgentServiceClient(cfg.HTTPClient, cfg.BaseURL), timeout: cfg.HeartbeatTimeout}, nil
}

// call は、単発の呼び出しのエラーを domain のエラーに戻し、応答の中身を返す。
func call[Req, Res any](ctx context.Context, fn func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req) (*Res, error) {
	res, err := fn(ctx, connect.NewRequest(msg))
	if err != nil {
		return nil, fromCallError(ctx, err)
	}
	return res.Msg, nil
}

// errUnknownMessage は、ストリームの中身でも空のメッセージでもないメッセージ（新しいバージョンのサーバーなど）。
var errUnknownMessage = errors.New("agent client: unknown stream message")

// Build は port.BuildRunner を満たす。
func (c *Client) Build(ctx context.Context, name domain.ComponentName, plan domain.BuildPlan, settings domain.Settings) error {
	_, err := call(ctx, c.rpc.Build, &agentv1.BuildRequest{Component: string(name), Plan: buildPlanToProto(plan), Settings: commonproto.SettingsToProto(settings)})
	return err
}

// InstallBuild は agent.API を満たす。
func (c *Client) InstallBuild(ctx context.Context, name domain.ComponentName, binary string, settings domain.Settings) error {
	_, err := call(ctx, c.rpc.InstallBuild, &agentv1.InstallBuildRequest{Component: string(name), Binary: binary, Settings: commonproto.SettingsToProto(settings)})
	return err
}

// MarkBuildRunning は agent.API を満たす。
func (c *Client) MarkBuildRunning(ctx context.Context, name domain.ComponentName) error {
	_, err := call(ctx, c.rpc.MarkBuildRunning, &agentv1.MarkBuildRunningRequest{Component: string(name)})
	return err
}

// MarkBuildFailed は agent.API を満たす。
func (c *Client) MarkBuildFailed(ctx context.Context, name domain.ComponentName, reason string) error {
	_, err := call(ctx, c.rpc.MarkBuildFailed, &agentv1.MarkBuildFailedRequest{Component: string(name), Reason: reason})
	return err
}

// LastBuild は port.BuildRunner を満たす。
func (c *Client) LastBuild(ctx context.Context, name domain.ComponentName) (domain.BuildStatus, error) {
	res, err := call(ctx, c.rpc.LastBuild, &agentv1.LastBuildRequest{Component: string(name)})
	if err != nil {
		return domain.BuildStatus{}, err
	}
	return buildStatusFromProto(res.GetStatus())
}

// Start は port.ProcessSupervisor を満たす。
func (c *Client) Start(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	res, err := call(ctx, c.rpc.Start, &agentv1.StartRequest{Component: string(name)})
	if err != nil {
		return domain.Process{}, err
	}
	return processFromProto(res.GetProcess()), nil
}

// StartHeld は port.ProcessSupervisor を満たす。
func (c *Client) StartHeld(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	res, err := call(ctx, c.rpc.StartHeld, &agentv1.StartHeldRequest{Component: string(name)})
	if err != nil {
		return domain.Process{}, err
	}
	return processFromProto(res.GetProcess()), nil
}

// Release は port.ProcessSupervisor を満たす。
func (c *Client) Release(ctx context.Context, name domain.ComponentName) error {
	_, err := call(ctx, c.rpc.Release, &agentv1.ReleaseRequest{Component: string(name)})
	return err
}

// Stop は port.ProcessSupervisor を満たす。
func (c *Client) Stop(ctx context.Context, name domain.ComponentName) error {
	_, err := call(ctx, c.rpc.Stop, &agentv1.StopRequest{Component: string(name)})
	return err
}

// Restart は port.ProcessSupervisor を満たす。
func (c *Client) Restart(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	res, err := call(ctx, c.rpc.Restart, &agentv1.RestartRequest{Component: string(name)})
	if err != nil {
		return domain.Process{}, err
	}
	return processFromProto(res.GetProcess()), nil
}

// State は port.ProcessSupervisor を満たす。
func (c *Client) State(ctx context.Context, name domain.ComponentName) (domain.ComponentState, error) {
	res, err := call(ctx, c.rpc.State, &agentv1.StateRequest{Component: string(name)})
	if err != nil {
		return "", err
	}
	return componentStates.fromProto(res.GetState())
}

// States は port.ProcessSupervisor を満たす。
func (c *Client) States(ctx context.Context) (<-chan domain.StateChange, error) {
	feed, err := followStream(ctx, c.timeout,
		func(ctx context.Context) (*connect.ServerStreamForClient[agentv1.StatesResponse], error) {
			return c.rpc.States(ctx, connect.NewRequest(&agentv1.StatesRequest{}))
		},
		func(m *agentv1.StatesResponse) (domain.StateChange, bool, error) {
			switch x := m.GetMessage().(type) {
			case *agentv1.StatesResponse_Change:
				v, err := stateChangeFromProto(x.Change)
				return v, true, err
			case *agentv1.StatesResponse_Heartbeat:
				return domain.StateChange{}, false, nil
			}
			return domain.StateChange{}, false, errUnknownMessage
		})
	return feed.C, err
}

// Running は port.ProcessSupervisor を満たす。
func (c *Client) Running(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	res, err := call(ctx, c.rpc.Running, &agentv1.RunningRequest{Component: string(name)})
	if err != nil {
		return domain.Process{}, err
	}
	return processFromProto(res.GetProcess()), nil
}

// LoadedSettings は port.ProcessSupervisor を満たす。
func (c *Client) LoadedSettings(ctx context.Context, name domain.ComponentName) (domain.Settings, error) {
	res, err := call(ctx, c.rpc.LoadedSettings, &agentv1.LoadedSettingsRequest{Component: string(name)})
	if err != nil {
		return domain.Settings{}, err
	}
	return commonproto.SettingsFromProto(res.GetSettings()), nil
}

// Logs は port.LogSource を満たす。
func (c *Client) Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error) {
	k, err := logKinds.toProto(kind)
	if err != nil {
		return nil, err
	}
	feed, err := followStream(ctx, c.timeout,
		func(ctx context.Context) (*connect.ServerStreamForClient[agentv1.LogsResponse], error) {
			return c.rpc.Logs(ctx, connect.NewRequest(&agentv1.LogsRequest{Component: string(name), Kind: k}))
		},
		func(m *agentv1.LogsResponse) (domain.LogLine, bool, error) {
			switch x := m.GetMessage().(type) {
			case *agentv1.LogsResponse_Line:
				v, err := logLineFromProto(x.Line)
				return v, true, err
			case *agentv1.LogsResponse_Heartbeat:
				return domain.LogLine{}, false, nil
			}
			return domain.LogLine{}, false, errUnknownMessage
		})
	return feed.C, err
}

// ResetData は port.DataResetter を満たす。
func (c *Client) ResetData(ctx context.Context, name domain.ComponentName) error {
	_, err := call(ctx, c.rpc.ResetData, &agentv1.ResetDataRequest{Component: string(name)})
	return err
}

// SetArgChanges は port.LaunchArgs を満たす。
func (c *Client) SetArgChanges(ctx context.Context, name domain.ComponentName, changes domain.ArgChanges) error {
	_, err := call(ctx, c.rpc.SetArgChanges, &agentv1.SetArgChangesRequest{Component: string(name), Remove: changes.Remove, Add: changes.Add, Env: changes.Env})
	return err
}

// RecordDataWriter は port.DataVersions を満たす。
func (c *Client) RecordDataWriter(ctx context.Context, name domain.ComponentName, w domain.DataWriter) error {
	_, err := call(ctx, c.rpc.RecordDataWriter, &agentv1.RecordDataWriterRequest{Component: string(name), Writer: dataWriterToProto(w)})
	return err
}

// DataHistory は port.DataVersions を満たす。
func (c *Client) DataHistory(ctx context.Context, name domain.ComponentName) (domain.DataHistory, error) {
	res, err := call(ctx, c.rpc.DataHistory, &agentv1.DataHistoryRequest{Component: string(name)})
	if err != nil {
		return domain.DataHistory{}, err
	}
	return dataHistoryFromProto(res.GetHistory()), nil
}

// AttachTrace は agent.API を満たす。
func (c *Client) AttachTrace(ctx context.Context, p domain.Process) (agent.TraceID, error) {
	res, err := call(ctx, c.rpc.AttachTrace, &agentv1.AttachTraceRequest{Process: processToProto(p)})
	if err != nil {
		return "", err
	}
	return agent.TraceID(res.GetTraceId()), nil
}

// SetProbes は agent.API を満たす。
func (c *Client) SetProbes(ctx context.Context, id agent.TraceID, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	ps, err := probesToProto(probes)
	if err != nil {
		return nil, err
	}
	res, err := call(ctx, c.rpc.SetProbes, &agentv1.SetProbesRequest{TraceId: string(id), Probes: ps})
	if err != nil {
		return nil, err
	}
	return commonproto.Map(res.GetRejected(), func(r *agentv1.RejectedProbe) domain.RejectedProbe {
		return domain.RejectedProbe{
			ID: domain.ProbeID(r.GetId()), Reason: r.GetReason(),
			Cause: domain.RejectCause(r.GetCause()), Variables: slices.Clone(r.GetVariables()),
		}
	}), nil
}

// TraceEvents は agent.API を満たす。
func (c *Client) TraceEvents(ctx context.Context, id agent.TraceID) (agent.Feed[domain.TracerEvent], error) {
	return followStream(ctx, c.timeout,
		func(ctx context.Context) (*connect.ServerStreamForClient[agentv1.TraceEventsResponse], error) {
			return c.rpc.TraceEvents(ctx, connect.NewRequest(&agentv1.TraceEventsRequest{TraceId: string(id)}))
		},
		func(m *agentv1.TraceEventsResponse) (domain.TracerEvent, bool, error) {
			switch x := m.GetMessage().(type) {
			case *agentv1.TraceEventsResponse_Event:
				e, err := tracerEventFromProto(x.Event)
				return e, err == nil, err
			case *agentv1.TraceEventsResponse_Heartbeat:
				return domain.TracerEvent{}, false, nil
			}
			return domain.TracerEvent{}, false, errUnknownMessage
		})
}

// DetachTrace は agent.API を満たす。
func (c *Client) DetachTrace(ctx context.Context, id agent.TraceID) error {
	_, err := call(ctx, c.rpc.DetachTrace, &agentv1.DetachTraceRequest{TraceId: string(id)})
	return err
}

// AttachDebug は agent.API を満たす。
func (c *Client) AttachDebug(ctx context.Context, p domain.Process) (agent.DebugID, error) {
	res, err := call(ctx, c.rpc.AttachDebug, &agentv1.AttachDebugRequest{Process: processToProto(p)})
	if err != nil {
		return "", err
	}
	return agent.DebugID(res.GetDebugId()), nil
}

// SetBreakpoint は agent.API を満たす。
func (c *Client) SetBreakpoint(ctx context.Context, id agent.DebugID, loc domain.Location) (domain.Breakpoint, error) {
	res, err := call(ctx, c.rpc.SetBreakpoint, &agentv1.SetBreakpointRequest{DebugId: string(id), Location: locationToProto(loc)})
	if err != nil {
		return domain.Breakpoint{}, err
	}
	return breakpointFromProto(res.GetBreakpoint()), nil
}

// ClearBreakpoint は agent.API を満たす。
func (c *Client) ClearBreakpoint(ctx context.Context, id agent.DebugID, bp domain.BreakpointID) error {
	_, err := call(ctx, c.rpc.ClearBreakpoint, &agentv1.ClearBreakpointRequest{DebugId: string(id), BreakpointId: string(bp)})
	return err
}

// Stack は agent.API を満たす。
func (c *Client) Stack(ctx context.Context, id agent.DebugID, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	res, err := call(ctx, c.rpc.Stack, &agentv1.StackRequest{DebugId: string(id), Goroutine: int64(g), Depth: int64(depth)})
	if err != nil {
		return nil, nil, err
	}
	return commonproto.FramesFromProto(res.GetFrames()), commonproto.FrameValuesFromProto(res.GetValues()), nil
}

// LoadValue は agent.API を満たす。
func (c *Client) LoadValue(ctx context.Context, id agent.DebugID, ref domain.ValueRef) (domain.Value, error) {
	res, err := call(ctx, c.rpc.LoadValue, &agentv1.LoadValueRequest{DebugId: string(id), Ref: string(ref)})
	if err != nil {
		return domain.Value{}, err
	}
	return commonproto.ValueFromProto(res.GetValue()), nil
}

// Continue は agent.API を満たす。
func (c *Client) Continue(ctx context.Context, id agent.DebugID) error {
	_, err := call(ctx, c.rpc.Continue, &agentv1.ContinueRequest{DebugId: string(id)})
	return err
}

// Stopped は agent.API を満たす。
func (c *Client) Stopped(ctx context.Context, id agent.DebugID) (agent.Feed[domain.StopEvent], error) {
	return followStream(ctx, c.timeout,
		func(ctx context.Context) (*connect.ServerStreamForClient[agentv1.StoppedResponse], error) {
			return c.rpc.Stopped(ctx, connect.NewRequest(&agentv1.StoppedRequest{DebugId: string(id)}))
		},
		func(m *agentv1.StoppedResponse) (domain.StopEvent, bool, error) {
			switch x := m.GetMessage().(type) {
			case *agentv1.StoppedResponse_Stop:
				return stopEventFromProto(x.Stop), true, nil
			case *agentv1.StoppedResponse_Heartbeat:
				return domain.StopEvent{}, false, nil
			}
			return domain.StopEvent{}, false, errUnknownMessage
		})
}

// DetachDebug は agent.API を満たす。
func (c *Client) DetachDebug(ctx context.Context, id agent.DebugID) error {
	_, err := call(ctx, c.rpc.DetachDebug, &agentv1.DetachDebugRequest{DebugId: string(id)})
	return err
}

// FreezeForSnapshot は agent.API を満たす。
func (c *Client) FreezeForSnapshot(ctx context.Context, processes []domain.Process) error {
	_, err := call(ctx, c.rpc.FreezeForSnapshot, &agentv1.FreezeForSnapshotRequest{Processes: processesToProto(processes)})
	return err
}

// DumpForSnapshot は agent.API を満たす。
func (c *Client) DumpForSnapshot(ctx context.Context, id domain.SnapshotID, p domain.Process) (domain.ComponentDump, error) {
	res, err := call(ctx, c.rpc.DumpForSnapshot, &agentv1.DumpForSnapshotRequest{SnapshotId: string(id), Process: processToProto(p)})
	if err != nil {
		return domain.ComponentDump{}, err
	}
	return snapshotproto.DumpFromProto(res.GetDump()), nil
}

// ThawAfterSnapshot は agent.API を満たす。
func (c *Client) ThawAfterSnapshot(ctx context.Context) error {
	_, err := call(ctx, c.rpc.ThawAfterSnapshot, &agentv1.ThawAfterSnapshotRequest{})
	return err
}

// RecordSnapshot は agent.API を満たす。
func (c *Client) RecordSnapshot(ctx context.Context, snap domain.Snapshot) error {
	_, err := call(ctx, c.rpc.RecordSnapshot, &agentv1.RecordSnapshotRequest{Record: snapshotproto.RecordToProto(snap)})
	return err
}

// ListSnapshots は agent.API を満たす。
func (c *Client) ListSnapshots(ctx context.Context) ([]agent.StoredSnapshot, error) {
	res, err := call(ctx, c.rpc.ListSnapshots, &agentv1.ListSnapshotsRequest{})
	if err != nil {
		return nil, err
	}
	return commonproto.Map(res.GetSnapshots(), storedSnapshotFromProto), nil
}

// DeleteSnapshot は agent.API を満たす。
func (c *Client) DeleteSnapshot(ctx context.Context, id domain.SnapshotID) error {
	_, err := call(ctx, c.rpc.DeleteSnapshot, &agentv1.DeleteSnapshotRequest{SnapshotId: string(id)})
	return err
}

// OpenSnapshot は agent.API を満たす。
func (c *Client) OpenSnapshot(ctx context.Context, id domain.SnapshotID, component domain.ComponentName) (agent.SnapshotViewID, error) {
	res, err := call(ctx, c.rpc.OpenSnapshot, &agentv1.OpenSnapshotRequest{SnapshotId: string(id), Component: string(component)})
	if err != nil {
		return "", err
	}
	return agent.SnapshotViewID(res.GetViewId()), nil
}

// SnapshotGoroutines は agent.API を満たす。
func (c *Client) SnapshotGoroutines(ctx context.Context, id agent.SnapshotViewID) ([]domain.Goroutine, error) {
	res, err := call(ctx, c.rpc.SnapshotGoroutines, &agentv1.SnapshotGoroutinesRequest{ViewId: string(id)})
	if err != nil {
		return nil, err
	}
	return goroutinesFromProto(res.GetGoroutines()), nil
}

// SnapshotStack は agent.API を満たす。
func (c *Client) SnapshotStack(ctx context.Context, id agent.SnapshotViewID, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	res, err := call(ctx, c.rpc.SnapshotStack, &agentv1.SnapshotStackRequest{ViewId: string(id), Goroutine: int64(g), Depth: int64(depth)})
	if err != nil {
		return nil, nil, err
	}
	return commonproto.FramesFromProto(res.GetFrames()), commonproto.FrameValuesFromProto(res.GetValues()), nil
}

// SnapshotLoadValue は agent.API を満たす。
func (c *Client) SnapshotLoadValue(ctx context.Context, id agent.SnapshotViewID, ref domain.ValueRef) (domain.Value, error) {
	res, err := call(ctx, c.rpc.SnapshotLoadValue, &agentv1.SnapshotLoadValueRequest{ViewId: string(id), Ref: string(ref)})
	if err != nil {
		return domain.Value{}, err
	}
	return commonproto.ValueFromProto(res.GetValue()), nil
}

// CloseSnapshot は agent.API を満たす。
func (c *Client) CloseSnapshot(ctx context.Context, id agent.SnapshotViewID) error {
	_, err := call(ctx, c.rpc.CloseSnapshot, &agentv1.CloseSnapshotRequest{ViewId: string(id)})
	return err
}

// AttachCapture は agent.API を満たす。
func (c *Client) AttachCapture(ctx context.Context, p domain.Process) (agent.CaptureSessionID, error) {
	res, err := call(ctx, c.rpc.AttachCapture, &agentv1.AttachCaptureRequest{Process: processToProto(p)})
	if err != nil {
		return "", err
	}
	return agent.CaptureSessionID(res.GetCaptureSessionId()), nil
}

// SetCapturePlan は agent.API を満たす。
func (c *Client) SetCapturePlan(ctx context.Context, id agent.CaptureSessionID, plan domain.CapturePlan) error {
	_, err := call(ctx, c.rpc.SetCapturePlan, &agentv1.SetCapturePlanRequest{CaptureSessionId: string(id), Plan: capturePlanToProto(plan)})
	return err
}

// CaptureEvents は agent.API を満たす。チャネルの閉じ方は TraceEvents と同じ。
func (c *Client) CaptureEvents(ctx context.Context, id agent.CaptureSessionID) (agent.Feed[domain.CaptureEvent], error) {
	return followStream(ctx, c.timeout,
		func(ctx context.Context) (*connect.ServerStreamForClient[agentv1.CaptureEventsResponse], error) {
			return c.rpc.CaptureEvents(ctx, connect.NewRequest(&agentv1.CaptureEventsRequest{CaptureSessionId: string(id)}))
		},
		func(m *agentv1.CaptureEventsResponse) (domain.CaptureEvent, bool, error) {
			switch x := m.GetMessage().(type) {
			case *agentv1.CaptureEventsResponse_Event:
				e, err := captureEventFromProto(x.Event)
				return e, err == nil, err
			case *agentv1.CaptureEventsResponse_Heartbeat:
				return domain.CaptureEvent{}, false, nil
			}
			return domain.CaptureEvent{}, false, errUnknownMessage
		})
}

// DetachCapture は agent.API を満たす。
func (c *Client) DetachCapture(ctx context.Context, id agent.CaptureSessionID) error {
	_, err := call(ctx, c.rpc.DetachCapture, &agentv1.DetachCaptureRequest{CaptureSessionId: string(id)})
	return err
}

// ListCaptures は agent.API を満たす。
func (c *Client) ListCaptures(ctx context.Context) ([]domain.Capture, error) {
	res, err := call(ctx, c.rpc.ListCaptures, &agentv1.ListCapturesRequest{})
	if err != nil {
		return nil, err
	}
	return capturesFromProto(res.GetCaptures()), domain.NewUnreadableError(commonproto.Map(res.GetUnreadable(), unreadableCaptureFromProto))
}

// OpenCapture は agent.API を満たす。
func (c *Client) OpenCapture(ctx context.Context, id domain.CaptureID) (agent.SnapshotViewID, error) {
	res, err := call(ctx, c.rpc.OpenCapture, &agentv1.OpenCaptureRequest{CaptureId: string(id)})
	if err != nil {
		return "", err
	}
	return agent.SnapshotViewID(res.GetViewId()), nil
}

// DeleteCapture は agent.API を満たす。
func (c *Client) DeleteCapture(ctx context.Context, id domain.CaptureID) error {
	_, err := call(ctx, c.rpc.DeleteCapture, &agentv1.DeleteCaptureRequest{CaptureId: string(id)})
	return err
}

// AttachNet は agent.API を満たす。
func (c *Client) AttachNet(ctx context.Context, component domain.ComponentName) (agent.NetID, error) {
	res, err := call(ctx, c.rpc.AttachNet, &agentv1.AttachNetRequest{Component: string(component)})
	if err != nil {
		return "", err
	}
	return agent.NetID(res.GetNetId()), nil
}

// NetEvents は agent.API を満たす。チャネルの閉じ方は TraceEvents と同じ。
func (c *Client) NetEvents(ctx context.Context, id agent.NetID) (agent.Feed[domain.NetEvent], error) {
	return followStream(ctx, c.timeout,
		func(ctx context.Context) (*connect.ServerStreamForClient[agentv1.NetEventsResponse], error) {
			return c.rpc.NetEvents(ctx, connect.NewRequest(&agentv1.NetEventsRequest{NetId: string(id)}))
		},
		func(m *agentv1.NetEventsResponse) (domain.NetEvent, bool, error) {
			switch x := m.GetMessage().(type) {
			case *agentv1.NetEventsResponse_Event:
				e, err := netEventFromProto(x.Event)
				return e, err == nil, err
			case *agentv1.NetEventsResponse_Heartbeat:
				return domain.NetEvent{}, false, nil
			}
			return domain.NetEvent{}, false, errUnknownMessage
		})
}

// DetachNet は agent.API を満たす。
func (c *Client) DetachNet(ctx context.Context, id agent.NetID) error {
	_, err := call(ctx, c.rpc.DetachNet, &agentv1.DetachNetRequest{NetId: string(id)})
	return err
}

// ReleaseAttachments は agent.API を満たす。
func (c *Client) ReleaseAttachments(ctx context.Context) error {
	_, err := call(ctx, c.rpc.ReleaseAttachments, &agentv1.ReleaseAttachmentsRequest{})
	return err
}
