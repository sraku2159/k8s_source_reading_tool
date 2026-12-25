package httpapi_test

import (
	"encoding/json"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// 中心のパッケージが encoding/json で作るイベントの data は、api/ui/v1 のメッセージの protojson の形と
// 項目名がそろっている（UIEvent.data の決まり）。知らない項目があれば protojson は断るので、名前のずれに気づける。
func TestEventDataMatchesProtoMessages(t *testing.T) {
	at := time.Date(2026, 12, 13, 19, 0, 0, 500, time.FixedZone("JST", 9*60*60))
	cases := []struct {
		name string
		v    any
		into proto.Message
		want proto.Message
	}{
		{
			name: "component-state",
			v: usecase.ComponentStateEvent{Component: "etcd", State: "build-failed", Process: "stopped", Build: "failed",
				BuildError: "exit 1", Time: at, Reason: "build", Edit: "e1", Failure: &usecase.ProcessFailure{Reason: "exited", ExitCode: new(int), StartedAt: at},
				LaunchArgs: &usecase.LaunchArgsEvent{Mode: "fitted",
					Adjustments: []usecase.ArgAdjustmentEvent{{Action: "removed", Arg: "--a=1"}, {Action: "added", Arg: "--b=2", Reason: "why"}, {Action: "env-set", Arg: "A=1", Reason: "arch"}},
					Undecided:   []usecase.UndecidedArgsEvent{{Action: "kept", Args: []string{"--c"}, Reason: "no help", Cause: "not-run"}},
					Settings:    &usecase.SettingsEvent{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"A": true, "B": false}}}},
			into: &uiv1.ComponentState{},
			want: &uiv1.ComponentState{Component: "etcd", State: "build-failed", Process: "stopped", Build: "failed",
				BuildError: "exit 1", Time: timestamppb.New(at), Reason: "build", Edit: "e1", Failure: &uiv1.ProcessFailure{Reason: "exited", ExitCode: proto.Int32(0), StartedAt: timestamppb.New(at)},
				LaunchArgs: &uiv1.LaunchArgs{Mode: "fitted",
					Adjustments: []*uiv1.ArgAdjustment{{Action: "removed", Arg: "--a=1"}, {Action: "added", Arg: "--b=2", Reason: "why"}, {Action: "env-set", Arg: "A=1", Reason: "arch"}},
					Undecided:   []*uiv1.UndecidedArgs{{Action: "kept", Args: []string{"--c"}, Reason: "no help", Cause: "not-run"}},
					Settings:    &commonv1.Settings{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"A": true, "B": false}}}},
		},
		{
			name: "cluster-progress",
			v:    usecase.ProgressEvent{Step: usecase.StepBuild, Target: "kube-apiserver", Status: usecase.StatusFailed, Error: "boom", ErrorKind: usecase.FailureNotFound},
			into: &uiv1.ClusterProgress{},
			want: &uiv1.ClusterProgress{Step: "build", Target: "kube-apiserver", Status: "failed", Error: "boom", ErrorKind: "not-found"},
		},
		{
			name: "trace-step",
			v:    usecase.NewTraceStepEvent("trace-1", traceEventStep(at)),
			into: &uiv1.TraceStep{},
			want: &uiv1.TraceStep{TraceId: "trace-1", Step: &tracev1.Step{
				Id: "s3", Probe: "sync", Component: "kube-controller-manager", Kind: "sync", Function: "syncDeployment",
				Goroutine: 1 << 40, Time: timestamppb.New(at),
				Stack: []*commonv1.Frame{{Function: "syncDeployment", File: "deployment_controller.go", Line: 600}, {Function: "processNextWorkItem"}},
				Keys:  []*tracev1.CorrelationKey{{Kind: "workqueue-key", Value: "default/web"}},
			}},
		},
		{
			name: "trace-loss",
			v:    usecase.NewTraceLossEvent("trace-1", domain.TraceLoss{ID: "s4", Lost: domain.LostEvents{Component: "etcd", Time: at, Count: 7}}),
			into: &uiv1.TraceLoss{},
			want: &uiv1.TraceLoss{TraceId: "trace-1", Loss: &tracev1.Loss{Id: "s4", Component: "etcd", Time: timestamppb.New(at), Count: 7}},
		},
		{
			name: "current-position",
			v:    position(t, traceEventStep(at)),
			into: &uiv1.CurrentPosition{},
			want: &uiv1.CurrentPosition{TraceId: "trace-1", StepId: "s3", Component: "kube-controller-manager",
				Frame: &commonv1.Frame{Function: "syncDeployment", File: "deployment_controller.go", Line: 600}, Time: timestamppb.New(at)},
		},
		{
			name: "current-position without stack",
			v:    position(t, domain.Step{ID: "s1", Component: "etcd", Function: "Txn", Time: at}),
			into: &uiv1.CurrentPosition{},
			want: &uiv1.CurrentPosition{TraceId: "trace-1", StepId: "s1", Component: "etcd", Frame: &commonv1.Frame{Function: "Txn"}, Time: timestamppb.New(at)},
		},
		{
			name: "breakpoint-stopped",
			v:    usecase.BreakpointStoppedEvent{BreakpointID: "bp-1", Component: "kube-controller-manager", Goroutine: 1 << 40, Time: at},
			into: &uiv1.BreakpointStopped{},
			want: &uiv1.BreakpointStopped{BreakpointId: "bp-1", Component: "kube-controller-manager", Goroutine: 1 << 40, Time: timestamppb.New(at)},
		},
		{
			name: "breakpoint-stopped after the breakpoint was cleared",
			v:    usecase.BreakpointStoppedEvent{Component: "etcd", Goroutine: 7, Time: at},
			into: &uiv1.BreakpointStopped{},
			want: &uiv1.BreakpointStopped{Component: "etcd", Goroutine: 7, Time: timestamppb.New(at)},
		},
		{
			name: "breakpoint-changed",
			v: usecase.NewBreakpointChangedEvent(usecase.BreakpointInfo{ID: "bp-2", Component: "etcd",
				Location: domain.Location{File: "server/etcdserver/server.go", Line: 812}, Overlaps: []domain.ProbeID{"apply"},
				State: usecase.BreakpointSet}),
			into: &uiv1.Breakpoint{},
			want: &uiv1.Breakpoint{Id: "bp-2", Component: "etcd",
				Location: &uiv1.BreakpointLocation{File: "server/etcdserver/server.go", Line: 812}, Overlaps: []string{"apply"}, State: "set"},
		},
		{
			name: "breakpoint-changed to failed by function",
			v: usecase.NewBreakpointChangedEvent(usecase.BreakpointInfo{ID: "bp-3", Component: "kube-scheduler",
				Location: domain.Location{Function: "main.run"}, State: usecase.BreakpointFailed, Error: "could not find function",
				Reason: usecase.FunctionNotInBinary}),
			into: &uiv1.Breakpoint{},
			want: &uiv1.Breakpoint{Id: "bp-3", Component: "kube-scheduler", Location: &uiv1.BreakpointLocation{Function: "main.run"},
				State: "failed", Error: "could not find function", Reason: "function-not-in-binary"},
		},
		{
			name: "breakpoint-continued",
			v:    usecase.BreakpointContinuedEvent{Component: "etcd", Time: at},
			into: &uiv1.BreakpointContinued{},
			want: &uiv1.BreakpointContinued{Component: "etcd", Time: timestamppb.New(at)},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, err := json.Marshal(c.v)
			if err != nil {
				t.Fatal(err)
			}
			if err := protojson.Unmarshal(data, c.into); err != nil {
				t.Fatalf("protojson cannot read %s: %v", data, err)
			}
			if !proto.Equal(c.into, c.want) {
				t.Errorf("got %v, want %v", c.into, c.want)
			}
			// 往復: UI（protobuf-es）が protojson で書き直しても、同じメッセージに読み戻せる。
			again, err := protojson.Marshal(c.into)
			if err != nil {
				t.Fatal(err)
			}
			back := c.want.ProtoReflect().New().Interface()
			if err := protojson.Unmarshal(again, back); err != nil {
				t.Fatalf("protojson cannot read back %s: %v", again, err)
			}
			if !proto.Equal(back, c.want) {
				t.Errorf("round trip got %v, want %v", back, c.want)
			}
		})
	}
}

// traceEventStep は、イベントの data の形を確かめるためのステップ。goroutine は JSON の数の精度を超えない範囲で
// 32 ビットを超える値にする（protojson は int64 を文字列で書くが、数でも読める）。
func traceEventStep(at time.Time) domain.Step {
	return domain.Step{
		ID: "s3", Probe: "sync", Component: "kube-controller-manager", Kind: "sync", Function: "syncDeployment",
		Goroutine: 1 << 40, Time: at,
		Stack: []domain.Frame{{Function: "syncDeployment", File: "deployment_controller.go", Line: 600}, {Function: "processNextWorkItem"}},
		Keys:  []domain.CorrelationKey{{Kind: domain.KeyWorkqueueKey, Value: "default/web"}},
	}
}

// position は、トレース trace-1 のステップ s の current-position のイベントの data を返す。
func position(_ *testing.T, s domain.Step) usecase.CurrentPositionEvent {
	return usecase.NewCurrentPositionEvent("trace-1", s)
}
