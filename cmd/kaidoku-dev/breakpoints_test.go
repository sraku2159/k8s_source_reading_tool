package main

import (
	"errors"
	"maps"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// -use で debugger を選ぶとブレークポイントの操作を組み立て、選ばなければ組み立てない（置く操作は failed_precondition）。
// クラスタを起動していないので、どちらでも、置く先のコンポーネントは動いていない。
func TestAppBreakpoints(t *testing.T) {
	withDebugger := maps.Clone(useFakes())
	withDebugger["debugger"] = Fake
	for name, c := range map[string]struct {
		use  map[string]string
		want connect.Code
	}{
		"with a debugger":    {use: withDebugger, want: connect.CodeFailedPrecondition},
		"without a debugger": {use: useFakes(), want: connect.CodeFailedPrecondition},
	} {
		t.Run(name, func(t *testing.T) {
			client := uiv1connect.NewBreakpointServiceClient(http.DefaultClient, startApp(t, c.use)+"/api")
			list, err := client.ListBreakpoints(t.Context(), connect.NewRequest(&uiv1.ListBreakpointsRequest{}))
			if err != nil || len(list.Msg.GetBreakpoints()) != 0 {
				t.Fatalf("ListBreakpoints = %v, %v, want empty", list, err)
			}
			_, err = client.SetBreakpoint(t.Context(), connect.NewRequest(&uiv1.SetBreakpointRequest{
				Component: "kube-apiserver", Location: &uiv1.BreakpointLocation{Function: "main.main"},
			}))
			if connect.CodeOf(err) != c.want {
				t.Errorf("SetBreakpoint = %v, want %v", err, c.want)
			}
			// 組み立てたときは「動いていない」、組み立てていないときは「ブレークポイントの操作がない」で断る。
			wantMessage := "breakpoints are not configured"
			if c.use["debugger"] != "" {
				wantMessage = "is not running"
			}
			if err == nil || !containsMessage(err, wantMessage) {
				t.Errorf("SetBreakpoint error = %v, want it to say %q", err, wantMessage)
			}
		})
	}
}

func containsMessage(err error, s string) bool {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return false
	}
	return strings.Contains(ce.Message(), s)
}
