package agentrpc

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/connecterr"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/snapshotproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	agentv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1"
)

var at = time.Date(2026, 12, 13, 9, 30, 15, 123456789, time.UTC)

// 行き帰りで同じ値に戻ることを、項目をすべて埋めた値とゼロの値で確かめる。
func TestRoundTrip(t *testing.T) {
	plan := domain.BuildPlan{
		Source: domain.BuildSource{
			Resolved: domain.ResolvedSource{
				Spec:   domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "v1.36.0", WorkingTree: true},
				Commit: "abc", RemoteURL: "https://example.invalid/k.git", WorkTree: "/src/k", Dirty: true,
			},
			Dir: "/src/k", GoVersion: "1.26.2",
			Edit: "e1", Overlay: "/work/edits/e1/overlay.json",
		},
		Target:  "cmd/kube-scheduler",
		Command: domain.Command{Args: []string{"make", "WHAT=cmd/kube-scheduler"}, Env: []string{"A=1"}, Dir: "/src/k"},
		Binary:  "/bin/kube-scheduler",
	}
	value := domain.Value{Name: "x", Type: "T", ConcreteType: "*T", Text: "{...}", Ref: "r1", Unreadable: "",
		Children: []domain.Value{{Name: "a", Type: "int", Text: "1"}, {Name: "b", Unreadable: "gone"}}}
	tests := []struct {
		name  string
		in    any
		round func(any) (any, error)
	}{
		{"BuildPlan", plan, func(v any) (any, error) { return buildPlanFromProto(buildPlanToProto(v.(domain.BuildPlan))), nil }},
		{"BuildPlan zero", domain.BuildPlan{}, func(v any) (any, error) { return buildPlanFromProto(buildPlanToProto(v.(domain.BuildPlan))), nil }},
		{"Settings", domain.Settings{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"G": true}},
			func(v any) (any, error) {
				return commonproto.SettingsFromProto(commonproto.SettingsToProto(v.(domain.Settings))), nil
			}},
		{"BuildStatus", domain.BuildStatus{Phase: domain.BuildFailed, Time: at, Reason: "exit 2", StartedAfter: true}, func(v any) (any, error) {
			p, err := buildStatusToProto(v.(domain.BuildStatus))
			if err != nil {
				return nil, err
			}
			return buildStatusFromProto(p)
		}},
		{"Process", domain.Process{Component: "etcd", PID: 42, BinaryPath: "/bin/etcd"},
			func(v any) (any, error) { return processFromProto(processToProto(v.(domain.Process))), nil }},
		{"StateChange", domain.StateChange{Component: "etcd", State: domain.StateRunning, Build: domain.BuildStatus{Phase: domain.BuildSucceeded, Time: at}, Time: at, Reason: "ok"},
			func(v any) (any, error) {
				p, err := stateChangeToProto(v.(domain.StateChange))
				if err != nil {
					return nil, err
				}
				return stateChangeFromProto(p)
			}},
		{"LogLine", domain.LogLine{Component: "etcd", Kind: domain.LogRun, Time: at, Text: "hello"}, func(v any) (any, error) {
			p, err := logLineToProto(v.(domain.LogLine))
			if err != nil {
				return nil, err
			}
			return logLineFromProto(p)
		}},
		{"Probes", []domain.Probe{
			{ID: "p1", Component: "kube-scheduler", Function: "f", Detail: domain.DetailFull, Condition: "x > 1", Extract: []domain.Extraction{{Name: "n", Expr: "e"}}, StepKind: "k"},
			{ID: "p2", File: "pkg/a.go", Line: 10},
			{ID: "p3", Return: true},
		}, func(v any) (any, error) {
			p, err := probesToProto(v.([]domain.Probe))
			if err != nil {
				return nil, err
			}
			return probesFromProto(p)
		}},
		{"Event", domain.Event{Probe: "p1", Component: "etcd", Function: "f", Goroutine: 7, Time: at,
			Stack:     []domain.Frame{{Function: "f", File: "a.go", Line: 3}},
			Values:    []domain.FrameValues{{Args: []domain.Value{value}, Locals: []domain.Value{{Name: "l"}}}},
			Extracted: map[string]string{"k": "v"}},
			func(v any) (any, error) { return eventFromProto(eventToProto(v.(domain.Event))), nil }},
		{"TracerEvent event", domain.TracedEvent(domain.Event{Probe: "p1", Component: "etcd", Time: at}), func(v any) (any, error) {
			p, err := tracerEventToProto(v.(domain.TracerEvent))
			if err != nil {
				return nil, err
			}
			return tracerEventFromProto(p)
		}},
		{"TracerEvent lost", domain.TracerLost(domain.LostEvents{Component: "etcd", Time: at, Count: 3}), func(v any) (any, error) {
			p, err := tracerEventToProto(v.(domain.TracerEvent))
			if err != nil {
				return nil, err
			}
			return tracerEventFromProto(p)
		}},
		{"Value", value, func(v any) (any, error) {
			return commonproto.ValueFromProto(commonproto.ValueToProto(v.(domain.Value))), nil
		}},
		{"Breakpoint", domain.Breakpoint{ID: "b1", Location: domain.Location{File: "a.go", Line: 3, Function: "f"}},
			func(v any) (any, error) { return breakpointFromProto(breakpointToProto(v.(domain.Breakpoint))), nil }},
		{"StopEvent", domain.StopEvent{Breakpoint: "b1", Goroutine: 9, Time: at},
			func(v any) (any, error) { return stopEventFromProto(stopEventToProto(v.(domain.StopEvent))), nil }},
		{"ComponentDump", domain.ComponentDump{Component: "etcd", PID: 11, Size: 1 << 30, DiskUsage: 3 << 20},
			func(v any) (any, error) {
				return snapshotproto.DumpFromProto(snapshotproto.DumpToProto(v.(domain.ComponentDump))), nil
			}},
		{"StoredSnapshot", agent.StoredSnapshot{
			ID: "snap-1",
			Record: &domain.Snapshot{ID: "snap-1", TakenAt: at, Paused: 700 * time.Millisecond,
				Dumps: []domain.ComponentDump{{Component: "etcd", PID: 11, Size: 5, DiskUsage: 3}}},
			Dumps:      []domain.ComponentDump{{Component: "etcd", Size: 5, DiskUsage: 3, Missing: true}},
			ModifiedAt: at,
		}, func(v any) (any, error) {
			return storedSnapshotFromProto(storedSnapshotToProto(v.(agent.StoredSnapshot))), nil
		}},
		{"StoredSnapshot without a record", agent.StoredSnapshot{ID: "snap-1", ModifiedAt: at}, func(v any) (any, error) {
			return storedSnapshotFromProto(storedSnapshotToProto(v.(agent.StoredSnapshot))), nil
		}},
		{"StopEvent zero", domain.StopEvent{},
			func(v any) (any, error) { return stopEventFromProto(stopEventToProto(v.(domain.StopEvent))), nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.round(tt.in)
			if err != nil {
				t.Fatalf("round trip: %v", err)
			}
			if !reflect.DeepEqual(got, tt.in) {
				t.Errorf("round trip:\n got  %#v\n want %#v", got, tt.in)
			}
		})
	}
}

// どの domain の定数も enum の別の値に変換され、表に漏れがないこと。
func TestEnumTablesAreOneToOne(t *testing.T) {
	check := func(t *testing.T, n int, values map[int32]bool, protoNames map[int32]string) {
		t.Helper()
		if len(values) != n {
			t.Errorf("%d domain values map to %d enum values", n, len(values))
		}
		if len(values) != len(protoNames)-1 { // UNSPECIFIED を除く
			t.Errorf("table has %d values, enum has %d besides UNSPECIFIED", len(values), len(protoNames)-1)
		}
	}
	collect := func(vs ...int32) map[int32]bool {
		m := map[int32]bool{}
		for _, v := range vs {
			m[v] = true
		}
		return m
	}
	var bp []int32
	for _, v := range buildPhases {
		bp = append(bp, int32(v))
	}
	check(t, len(buildPhases), collect(bp...), agentv1.BuildPhase_name)
	var cs []int32
	for _, v := range componentStates {
		cs = append(cs, int32(v))
	}
	check(t, len(componentStates), collect(cs...), agentv1.ComponentState_name)
	var lk []int32
	for _, v := range logKinds {
		lk = append(lk, int32(v))
	}
	check(t, len(logKinds), collect(lk...), agentv1.LogKind_name)
	var dl []int32
	for _, v := range detailLevels {
		dl = append(dl, int32(v))
	}
	check(t, len(detailLevels), collect(dl...), agentv1.DetailLevel_name)
	var sr []int32
	for _, v := range captureSkipReasons {
		sr = append(sr, int32(v))
	}
	check(t, len(captureSkipReasons), collect(sr...), agentv1.CaptureSkipReason_name)
}

func TestUnknownEnumValues(t *testing.T) {
	if _, err := buildStatusToProto(domain.BuildStatus{Phase: "bogus"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("unknown domain phase: got %v, want ErrInvalidArgument", err)
	}
	if _, err := stateChangeFromProto(&agentv1.StateChange{State: 99}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("unknown enum state: got %v, want ErrInvalidArgument", err)
	}
	if _, err := probesToProto([]domain.Probe{{ID: "p", Detail: "bogus"}}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("unknown detail: got %v, want ErrInvalidArgument", err)
	}
}

func TestErrorsRoundTrip(t *testing.T) {
	for _, d := range connecterr.Kinds() {
		t.Run(d.Name, func(t *testing.T) {
			sent := toConnectError(errors.Join(errors.New("box"), d.Err))
			if got := connect.CodeOf(sent); got != d.Code {
				t.Errorf("code = %v, want %v", got, d.Code)
			}
			if got := fromConnectError(sent); !errors.Is(got, d.Err) {
				t.Errorf("got %v, want it to wrap %v", got, d.Err)
			}
		})
	}
}

// 見出しのないサーバー（ほかの言語の実装など）からのエラーは、エラーの種類から戻す。
func TestErrorsFromCodeOnly(t *testing.T) {
	tests := []struct {
		code connect.Code
		want error
	}{
		{connect.CodeNotFound, domain.ErrNotFound},
		{connect.CodeInvalidArgument, domain.ErrInvalidArgument},
		{connect.CodeAlreadyExists, domain.ErrAlreadyExists},
		{connect.CodeFailedPrecondition, domain.ErrNotReady},
		{connect.CodeUnavailable, domain.ErrAgentUnreachable},
	}
	for _, tt := range tests {
		got := fromConnectError(connect.NewError(tt.code, errors.New("x")))
		if !errors.Is(got, tt.want) {
			t.Errorf("%v: got %v, want it to wrap %v", tt.code, got, tt.want)
		}
	}
	if got := fromConnectError(connect.NewError(connect.CodeInternal, errors.New("boom"))); connect.CodeOf(got) != connect.CodeInternal {
		t.Errorf("internal: got %v, want the connect error kept", got)
	}
	if toConnectError(nil) != nil || fromConnectError(nil) != nil {
		t.Error("nil must stay nil")
	}
}

// サーバーのエラーの文の末尾にある domain のエラーの文は、クライアントで2度並ばない。
func TestErrorMessageDoesNotRepeatTheDomainError(t *testing.T) {
	sent := toConnectError(fmt.Errorf("fake runtime: %q has no successful build: %w", "etcd", domain.ErrNotReady))
	got := fromConnectError(sent)
	want := `agent: fake runtime: "etcd" has no successful build: ` + domain.ErrNotReady.Error()
	if got.Error() != want || !errors.Is(got, domain.ErrNotReady) {
		t.Errorf("got %q, want %q wrapping ErrNotReady", got, want)
	}
}
