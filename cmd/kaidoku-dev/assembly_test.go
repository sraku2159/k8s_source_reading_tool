package main

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	capturesfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	correlationbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	probebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
	snapshotfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/snapshots/fake"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// optionalCalls は、組み立てていなければ「not configured」で断る機能ごとに1つの要求。値は要求の本文で、組み立てているかを
// 見る前の検査を通るだけの内容にする。
var optionalCalls = map[string]string{
	"ClusterService/PreviewStart":                 `{}`,
	"TraceService/StartRecording":                 `{}`,
	"TraceService/MeasureOverhead":                `{"manifest":"kind: ConfigMap"}`,
	"SnapshotService/TakeSnapshot":                `{}`,
	"SnapshotService/ListSnapshotGoroutines":      `{"snapshotId":"s1","component":"etcd"}`,
	"CaptureService/DeleteCapture":                `{"id":"c1"}`,
	"BreakpointService/SetBreakpoint":             `{"component":"etcd","location":{"function":"main.main"}}`,
	"DetailedFunctionService/SetDetailedFunction": `{"function":{"component":"etcd","function":"main.main"}}`,
	"ProbeService/RemoveProbe":                    `{"component":"etcd","id":"p1"}`,
	"SourceService/ListSourceDir":                 `{"component":"etcd"}`,
	"SourceService/OpenSource":                    `{"traceId":"t1","component":"etcd","file":"main.go","line":1}`,
	"SourceService/GetLineInfo":                   `{"component":"etcd","path":"main.go","line":1}`,
	"SourceService/FindKindDefinition":            `{"kind":{"version":"v1","kind":"Pod"}}`,
	"SourceService/FindNameReferences":            `{"kind":{"version":"v1","kind":"Pod"}}`,
	"SourceService/FindNameDocs":                  `{"kind":{"version":"v1","kind":"Pod"}}`,
	"SourceEditService/ListSourceEdits":           `{"component":"etcd"}`,
	"FeatureService/ListFeatures":                 `{}`,
	"FeatureService/GetDefinitions":               `{}`,
	"FeatureService/CheckVersionSkew":             `{}`,
	"DiskService/GetDiskUsage":                    `{}`,
	"GoalService/ListGoals":                       `{}`,
	"GoalService/OpenGoal":                        `{"id":"g1"}`,
}

// 選んだ実装と渡した実装で、使える機能が決まる。渡していない機能は「組み立てていない」で断り、ほかの機能は使える。
func TestAppOffersWhatItWasGiven(t *testing.T) {
	with := func(points ...string) map[string]string {
		use := useFakes()
		for _, p := range points {
			use[p] = Fake
		}
		return use
	}
	recording := []string{"TraceService/StartRecording", "TraceService/MeasureOverhead", "ProbeService/RemoveProbe"}
	breakpoints := []string{"BreakpointService/SetBreakpoint", "GoalService/OpenGoal"}
	snapshots := []string{"SnapshotService/TakeSnapshot", "SnapshotService/ListSnapshotGoroutines"}
	captures := []string{"CaptureService/DeleteCapture"}
	for _, tc := range []struct {
		name string
		opts options
		// want は、「組み立てていない」で断る要求。
		want []string
	}{
		{name: "nothing optional", opts: options{use: with()}, want: slices.Concat(recording, breakpoints, snapshots, captures)},
		{name: "tracer", opts: options{use: with("tracer")}, want: slices.Concat(breakpoints, snapshots, captures)},
		{name: "debugger", opts: options{use: with("debugger")}, want: slices.Concat(recording, snapshots, captures)},
		{name: "snapshots", opts: options{use: with(), snapshots: snapshotfake.New()}, want: slices.Concat(recording, breakpoints, captures)},
		{name: "captures", opts: options{use: with(), captures: capturesfake.New()}, want: slices.Concat(recording, breakpoints, snapshots)},
		{name: "everything", opts: options{use: with("tracer", "debugger"), snapshots: snapshotfake.New(), captures: capturesfake.New()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.opts.workDir = t.TempDir()
			base := startAppWith(t, tc.opts)
			var got []string
			for _, call := range slices.Sorted(maps.Keys(optionalCalls)) {
				if strings.Contains(errorMessage(t, base, call, optionalCalls[call]), "not configured") {
					got = append(got, call)
				}
			}
			if want := slices.Sorted(slices.Values(tc.want)); !slices.Equal(got, want) {
				t.Errorf("not configured = %v, want %v", got, want)
			}
		})
	}
}

// errorMessage は、call（<サービス>/<メソッド>）に JSON の body を送り、誤りの文を返す。誤りでなければ空。
func errorMessage(t *testing.T, base, call, body string) string {
	t.Helper()
	resp, err := http.Post(base+"/api/kaidoku.ui.v1."+call, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode == http.StatusOK {
		return ""
	}
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(data, &e); err != nil || e.Code == "" {
		t.Fatalf("%s: status %d with %q, want a Connect error", call, resp.StatusCode, data)
	}
	if e.Code == connect.CodeInvalidArgument.String() && call != "TraceService/MeasureOverhead" {
		t.Errorf("%s: %s: the request does not reach the feature", call, e.Message)
	}
	return e.Message
}

// 観測する箇所を外す操作は、開いているゴールに残る（ほかのゴールを開いて戻っても外れたままで、戻せる）。ゴールを開けない
// （デバッガのない）組み立てでも、外して戻せる。
func TestAppKeepsProbeChangesInTheOpenGoal(t *testing.T) {
	const component, id = "kube-controller-manager", string(correlationbuiltin.ProbeKCMDeploymentSync)
	use := useFakes()
	use["tracer"] = Fake
	use["probecatalog"] = probebuiltin.Name
	withDebugger := maps.Clone(use)
	withDebugger["debugger"] = Fake

	t.Run("with a debugger", func(t *testing.T) {
		ctx, base := t.Context(), startApp(t, withDebugger)+"/api"
		goals := uiv1connect.NewGoalServiceClient(http.DefaultClient, base)
		probes := uiv1connect.NewProbeServiceClient(http.DefaultClient, base)
		create := func(title string) string {
			res, err := goals.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: &uiv1.Goal{Title: title}}))
			if err != nil {
				t.Fatal(err)
			}
			return res.Msg.GetId()
		}
		open := func(goal string) {
			if _, err := goals.OpenGoal(ctx, connect.NewRequest(&uiv1.OpenGoalRequest{Id: goal})); err != nil {
				t.Fatal(err)
			}
		}
		restore := func() error {
			_, err := probes.RestoreProbe(ctx, connect.NewRequest(&uiv1.RestoreProbeRequest{Component: component, Id: id}))
			return err
		}
		a, b := create("a"), create("b")
		open(a)
		if _, err := probes.RemoveProbe(ctx, connect.NewRequest(&uiv1.RemoveProbeRequest{Component: component, Id: id})); err != nil {
			t.Fatal(err)
		}
		open(b)
		if err := restore(); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("RestoreProbe in goal b = %v, want not_found: only goal a removed it", err)
		}
		open(a)
		if err := restore(); err != nil {
			t.Errorf("RestoreProbe in goal a = %v, want the removal kept in the goal", err)
		}
	})
	t.Run("without a debugger", func(t *testing.T) {
		probes := uiv1connect.NewProbeServiceClient(http.DefaultClient, startApp(t, use)+"/api")
		if _, err := probes.RemoveProbe(t.Context(), connect.NewRequest(&uiv1.RemoveProbeRequest{Component: component, Id: id})); err != nil {
			t.Fatal(err)
		}
		if _, err := probes.RestoreProbe(t.Context(), connect.NewRequest(&uiv1.RestoreProbeRequest{Component: component, Id: id})); err != nil {
			t.Errorf("RestoreProbe = %v, want the removed probe back", err)
		}
	})
}
