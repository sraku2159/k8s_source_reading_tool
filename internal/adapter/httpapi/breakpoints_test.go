package httpapi_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	publisherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/connecterr"
	probecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func (f *fixture) breakpointClient() uiv1connect.BreakpointServiceClient {
	return uiv1connect.NewBreakpointServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

// waitStops は、止まっているコンポーネントが want 個になるまで ListBreakpoints を読み直す。
func waitStops(t *testing.T, client uiv1connect.BreakpointServiceClient, want int) *uiv1.ListBreakpointsResponse {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		list, err := client.ListBreakpoints(t.Context(), connect.NewRequest(&uiv1.ListBreakpointsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Msg.GetStops()) == want {
			return list.Msg
		}
		if time.Now().After(deadline) {
			t.Fatalf("stops = %v, want %d within 5s", list.Msg.GetStops(), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// expectRunning は、component のスタックの取得が、エラーにならずに止まっていないこと（running）を返すかを確かめる。
func expectRunning(t *testing.T, client uiv1connect.BreakpointServiceClient, component, when string) {
	t.Helper()
	stack, err := client.GetBreakpointStack(t.Context(), connect.NewRequest(&uiv1.GetBreakpointStackRequest{Component: component}))
	if err != nil {
		t.Fatalf("GetBreakpointStack %s = %v, want running", when, err)
	}
	if m := stack.Msg; !m.GetRunning() || len(m.GetFrames())+len(m.GetValues()) != 0 {
		t.Errorf("GetBreakpointStack %s = %v, want running with no frames", when, m)
	}
}

// ブレークポイントを置くと一覧に並び、処理が通ると止まり、止まったコンポーネントのスタックと値を読め、続きを
// 実行すると動き出し、外すと一覧から除かれる。
func TestBreakpointService(t *testing.T) {
	kcm := domain.Process{Component: "kube-controller-manager", PID: 10}
	debugger := debuggerfake.New(kcm)
	breakpoints, err := usecase.NewBreakpoints(usecase.BreakpointsConfig{
		Debugger: debugger, Targets: targets{{Process: kcm}}, Events: publisherfake.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = breakpoints.Close(context.Background()) })
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Breakpoints = breakpoints }).breakpointClient()
	ctx := t.Context()

	set, err := client.SetBreakpoint(ctx, connect.NewRequest(&uiv1.SetBreakpointRequest{
		Component: "kube-controller-manager", Location: &uiv1.BreakpointLocation{Function: "syncDeployment"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	bp := set.Msg.GetBreakpoint()
	if bp.GetId() == "" || bp.GetComponent() != "kube-controller-manager" || bp.GetLocation().GetFunction() != "syncDeployment" || bp.GetState() != "set" {
		t.Errorf("breakpoint = %v, want one set at syncDeployment in kube-controller-manager", bp)
	}
	if list := waitStops(t, client, 0); len(list.GetBreakpoints()) != 1 || list.GetBreakpoints()[0].GetId() != bp.GetId() {
		t.Errorf("breakpoints = %v, want [%s]", list.GetBreakpoints(), bp.GetId())
	}
	expectRunning(t, client, "kube-controller-manager", "before stopping")

	frame := domain.Frame{Function: "syncDeployment", File: "pkg/controller/deployment/deployment_controller.go", Line: 590}
	resumed := debugger.Hit(kcm, debuggerfake.Call{
		Goroutine: 1 << 40,
		Stack:     []domain.Frame{frame, {Function: "processNextWorkItem"}},
		Values:    []domain.FrameValues{{Args: []domain.Value{{Name: "key", Type: "string", Text: `"default/web"`}, {Name: "d", Type: "*apps.Deployment", Ref: "r1"}}}, {}},
		Refs:      map[domain.ValueRef]domain.Value{"r1": {Name: "d", Type: "*apps.Deployment", Children: []domain.Value{{Name: "Name", Type: "string", Text: `"web"`}}}},
	})
	stops := waitStops(t, client, 1).GetStops()
	if s := stops[0]; s.GetComponent() != "kube-controller-manager" || s.GetBreakpointId() != bp.GetId() || s.GetGoroutine() != 1<<40 || s.GetTime() == nil {
		t.Errorf("stop = %v, want kube-controller-manager at %s on goroutine 1<<40", s, bp.GetId())
	}

	stack, err := client.GetBreakpointStack(ctx, connect.NewRequest(&uiv1.GetBreakpointStackRequest{Component: "kube-controller-manager"}))
	if err != nil {
		t.Fatal(err)
	}
	if fr := stack.Msg.GetFrames(); len(fr) != 2 || fr[0].GetLine() != 590 || fr[1].GetFunction() != "processNextWorkItem" {
		t.Errorf("frames = %v, want syncDeployment then processNextWorkItem", fr)
	}
	if v := stack.Msg.GetValues(); len(v) != 2 || len(v[0].GetArgs()) != 2 || v[0].GetArgs()[1].GetRef() != "r1" {
		t.Errorf("values = %v, want key and d with ref r1", v)
	}
	loaded, err := client.LoadBreakpointValue(ctx, connect.NewRequest(&uiv1.LoadBreakpointValueRequest{Component: "kube-controller-manager", Ref: "r1"}))
	if err != nil {
		t.Fatal(err)
	}
	if ch := loaded.Msg.GetValue().GetChildren(); len(ch) != 1 || ch[0].GetText() != `"web"` {
		t.Errorf("loaded = %v, want Name \"web\"", loaded.Msg.GetValue())
	}
	if _, err := client.LoadBreakpointValue(ctx, connect.NewRequest(&uiv1.LoadBreakpointValueRequest{Component: "kube-controller-manager", Ref: "nope"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("LoadBreakpointValue of an unknown ref = %v, want not_found", err)
	}

	if _, err := client.ContinueBreakpoint(ctx, connect.NewRequest(&uiv1.ContinueBreakpointRequest{Component: "kube-controller-manager"})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-resumed:
	case <-time.After(5 * time.Second):
		t.Fatal("the process did not resume within 5s")
	}
	waitStops(t, client, 0)
	// 止まったことを知らせたあとに続きを実行し始めていても、スタックの取得はエラーにしない（Issue #749）。
	expectRunning(t, client, "kube-controller-manager", "after continuing")
	if _, err := client.ContinueBreakpoint(ctx, connect.NewRequest(&uiv1.ContinueBreakpointRequest{Component: "kube-controller-manager"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("ContinueBreakpoint when running = %v, want failed_precondition", err)
	}

	if _, err := client.ClearBreakpoint(ctx, connect.NewRequest(&uiv1.ClearBreakpointRequest{Id: bp.GetId()})); err != nil {
		t.Fatal(err)
	}
	if list := waitStops(t, client, 0); len(list.GetBreakpoints()) != 0 {
		t.Errorf("breakpoints after clear = %v, want none", list.GetBreakpoints())
	}
	if _, err := client.ClearBreakpoint(ctx, connect.NewRequest(&uiv1.ClearBreakpointRequest{Id: bp.GetId()})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("second ClearBreakpoint = %v, want not_found", err)
	}
}

// 指定が欠けていれば invalid_argument、動いていないコンポーネントには failed_precondition。
func TestBreakpointServiceInvalid(t *testing.T) {
	kcm := domain.Process{Component: "kube-controller-manager", PID: 10}
	breakpoints, err := usecase.NewBreakpoints(usecase.BreakpointsConfig{
		Debugger: debuggerfake.New(kcm), Targets: targets{{Process: kcm}}, Events: publisherfake.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = breakpoints.Close(context.Background()) })
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Breakpoints = breakpoints }).breakpointClient()
	ctx := t.Context()
	cases := []struct {
		name string
		do   func() error
		want connect.Code
	}{
		{"set without component", func() error {
			_, err := client.SetBreakpoint(ctx, connect.NewRequest(&uiv1.SetBreakpointRequest{Location: &uiv1.BreakpointLocation{Function: "f"}}))
			return err
		}, connect.CodeInvalidArgument},
		{"set without location", func() error {
			_, err := client.SetBreakpoint(ctx, connect.NewRequest(&uiv1.SetBreakpointRequest{Component: "kube-controller-manager"}))
			return err
		}, connect.CodeInvalidArgument},
		{"set with a file and no line", func() error {
			_, err := client.SetBreakpoint(ctx, connect.NewRequest(&uiv1.SetBreakpointRequest{Component: "kube-controller-manager", Location: &uiv1.BreakpointLocation{File: "a.go"}}))
			return err
		}, connect.CodeInvalidArgument},
		{"set in a component that is not running", func() error {
			_, err := client.SetBreakpoint(ctx, connect.NewRequest(&uiv1.SetBreakpointRequest{Component: "etcd", Location: &uiv1.BreakpointLocation{Function: "f"}}))
			return err
		}, connect.CodeFailedPrecondition},
		{"clear without id", func() error {
			_, err := client.ClearBreakpoint(ctx, connect.NewRequest(&uiv1.ClearBreakpointRequest{}))
			return err
		}, connect.CodeInvalidArgument},
		{"stack without component", func() error {
			_, err := client.GetBreakpointStack(ctx, connect.NewRequest(&uiv1.GetBreakpointStackRequest{}))
			return err
		}, connect.CodeInvalidArgument},
		{"value without ref", func() error {
			_, err := client.LoadBreakpointValue(ctx, connect.NewRequest(&uiv1.LoadBreakpointValueRequest{Component: "kube-controller-manager"}))
			return err
		}, connect.CodeInvalidArgument},
		{"continue without component", func() error {
			_, err := client.ContinueBreakpoint(ctx, connect.NewRequest(&uiv1.ContinueBreakpointRequest{}))
			return err
		}, connect.CodeInvalidArgument},
	}
	for _, c := range cases {
		if err := c.do(); connect.CodeOf(err) != c.want {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

// ブレークポイントの操作がなければ、一覧は空、ほかは failed_precondition。
func TestBreakpointServiceNotConfigured(t *testing.T) {
	client := newFixture(t).breakpointClient()
	ctx := t.Context()
	list, err := client.ListBreakpoints(ctx, connect.NewRequest(&uiv1.ListBreakpointsRequest{}))
	if err != nil || len(list.Msg.GetBreakpoints())+len(list.Msg.GetStops()) != 0 {
		t.Errorf("ListBreakpoints = %v, %v, want empty", list, err)
	}
	if _, err := client.SetBreakpoint(ctx, connect.NewRequest(&uiv1.SetBreakpointRequest{Component: "etcd", Location: &uiv1.BreakpointLocation{Function: "f"}})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("SetBreakpoint = %v, want failed_precondition", err)
	}
	// 止まっていないこと（running）と、ブレークポイントの操作がないことは分ける。
	if _, err := client.GetBreakpointStack(ctx, connect.NewRequest(&uiv1.GetBreakpointStackRequest{Component: "etcd"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("GetBreakpointStack = %v, want failed_precondition", err)
	}
	if _, err := client.ContinueBreakpoint(ctx, connect.NewRequest(&uiv1.ContinueBreakpointRequest{Component: "etcd"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("ContinueBreakpoint = %v, want failed_precondition", err)
	}
}

// 行で置いたブレークポイントが観測する箇所と同じ行なら、その ID を overlaps で返す（Set と List）。1行ずらせば空。
func TestBreakpointServiceOverlaps(t *testing.T) {
	kcm := domain.Process{Component: "kube-controller-manager", PID: 10}
	probe := domain.Probe{
		ID: "kcm-line", Component: kcm.Component, Function: "syncDeployment",
		File: "pkg/controller/deployment/sync.go", Line: 233, StepKind: "step",
	}
	breakpoints, err := usecase.NewBreakpoints(usecase.BreakpointsConfig{
		Debugger: debuggerfake.New(kcm), Targets: targets{{Process: kcm}}, Events: publisherfake.New(),
		Probes: probecatalogfake.New(probe),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = breakpoints.Close(context.Background()) })
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Breakpoints = breakpoints }).breakpointClient()
	ctx := t.Context()

	set := func(line int64) *uiv1.Breakpoint {
		t.Helper()
		res, err := client.SetBreakpoint(ctx, connect.NewRequest(&uiv1.SetBreakpointRequest{
			Component: "kube-controller-manager", Location: &uiv1.BreakpointLocation{File: probe.File, Line: line},
		}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetBreakpoint()
	}
	on := set(233)
	if got := on.GetOverlaps(); !slices.Equal(got, []string{"kcm-line"}) {
		t.Errorf("overlaps on the probe line = %v, want [kcm-line]", got)
	}
	if got := set(234).GetOverlaps(); len(got) != 0 {
		t.Errorf("overlaps on the next line = %v, want none", got)
	}
	list, err := client.ListBreakpoints(ctx, connect.NewRequest(&uiv1.ListBreakpointsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list.Msg.GetBreakpoints() {
		var want []string
		if b.GetId() == on.GetId() {
			want = []string{"kcm-line"}
		}
		if got := b.GetOverlaps(); !slices.Equal(got, want) {
			t.Errorf("listed %s overlaps = %v, want %v", b.GetId(), got, want)
		}
	}
}

// 画面は、置いたときのエラー（connecterr の名前）と、一覧やイベントの理由（Breakpoint.reason）を、同じ名前で見分ける。
func TestBreakpointFailureReasonsMatchErrorNames(t *testing.T) {
	for _, err := range []error{domain.ErrFunctionNotInBinary, domain.ErrFileNotInBinary, domain.ErrLineNotInBinary} {
		k, ok := connecterr.Classify(err)
		if reason := usecase.BreakpointFailureReasonOf(err); !ok || k.Name != string(reason) {
			t.Errorf("%v: the error name is %q, the reason is %q; want the same", err, k.Name, reason)
		}
	}
}
