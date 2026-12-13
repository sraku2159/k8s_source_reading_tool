package httpapi_test

import (
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func (f *fixture) detailedClient() uiv1connect.DetailedFunctionServiceClient {
	return uiv1connect.NewDetailedFunctionServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

const syncDeployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"

// 指定、深さの変更、一覧、解除が usecase.DetailedFunctions に届き、一覧は深さの範囲も返す。
func TestDetailedFunctionService(t *testing.T) {
	detailed := usecase.NewDetailedFunctions()
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.DetailedFunctions = detailed }).detailedClient()
	ctx := t.Context()

	set := func(depth int32) *uiv1.DetailedFunction {
		t.Helper()
		res, err := client.SetDetailedFunction(ctx, connect.NewRequest(&uiv1.SetDetailedFunctionRequest{
			Function: &uiv1.DetailedFunction{Component: "kube-controller-manager", Function: syncDeployment, Depth: depth},
		}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetFunction()
	}
	want := &uiv1.DetailedFunction{Component: "kube-controller-manager", Function: syncDeployment, Depth: 2}
	if got := set(2); !proto.Equal(got, want) {
		t.Errorf("SetDetailedFunction = %v, want %v", got, want)
	}
	set(3)
	want.Depth = 3

	list, err := client.ListDetailedFunctions(ctx, connect.NewRequest(&uiv1.ListDetailedFunctionsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Msg.GetFunctions(); len(got) != 1 || !proto.Equal(got[0], want) {
		t.Errorf("ListDetailedFunctions = %v, want [%v]", got, want)
	}
	if list.Msg.GetMinDepth() != domain.MinDetailDepth || list.Msg.GetMaxDepth() != domain.MaxDetailDepth {
		t.Errorf("depth range = %d..%d, want %d..%d", list.Msg.GetMinDepth(), list.Msg.GetMaxDepth(), domain.MinDetailDepth, domain.MaxDetailDepth)
	}

	if _, err := client.RemoveDetailedFunction(ctx, connect.NewRequest(&uiv1.RemoveDetailedFunctionRequest{Component: "kube-controller-manager", Function: syncDeployment})); err != nil {
		t.Fatal(err)
	}
	if got := detailed.List(); len(got) != 0 {
		t.Errorf("after remove, list = %v, want empty", got)
	}
}

// 範囲の外の深さ、空の指定、知らない関数の解除、一覧がないときのそれぞれの応答。
func TestDetailedFunctionServiceErrors(t *testing.T) {
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.DetailedFunctions = usecase.NewDetailedFunctions() }).detailedClient()
	unset := newFixtureWith(t, nil).detailedClient()
	ctx := t.Context()
	setReq := func(f *uiv1.DetailedFunction) *connect.Request[uiv1.SetDetailedFunctionRequest] {
		return connect.NewRequest(&uiv1.SetDetailedFunctionRequest{Function: f})
	}
	removeReq := connect.NewRequest(&uiv1.RemoveDetailedFunctionRequest{Component: "kube-controller-manager", Function: syncDeployment})
	cases := []struct {
		name string
		do   func() error
		want connect.Code
	}{
		{"depth out of range", func() error {
			_, err := client.SetDetailedFunction(ctx, setReq(&uiv1.DetailedFunction{Component: "kube-controller-manager", Function: syncDeployment, Depth: domain.MaxDetailDepth + 1}))
			return err
		}, connect.CodeInvalidArgument},
		{"no function", func() error { _, err := client.SetDetailedFunction(ctx, setReq(nil)); return err }, connect.CodeInvalidArgument},
		{"empty component", func() error {
			_, err := client.SetDetailedFunction(ctx, setReq(&uiv1.DetailedFunction{Function: syncDeployment, Depth: 1}))
			return err
		}, connect.CodeInvalidArgument},
		{"remove unknown", func() error { _, err := client.RemoveDetailedFunction(ctx, removeReq); return err }, connect.CodeNotFound},
		{"set without the list", func() error {
			_, err := unset.SetDetailedFunction(ctx, setReq(&uiv1.DetailedFunction{Component: "kube-controller-manager", Function: syncDeployment, Depth: 1}))
			return err
		}, connect.CodeFailedPrecondition},
		{"remove without the list", func() error { _, err := unset.RemoveDetailedFunction(ctx, removeReq); return err }, connect.CodeFailedPrecondition},
	}
	for _, c := range cases {
		if err := c.do(); connect.CodeOf(err) != c.want {
			t.Errorf("%s: code = %v (%v), want %v", c.name, connect.CodeOf(err), err, c.want)
		}
	}
	list, err := unset.ListDetailedFunctions(ctx, connect.NewRequest(&uiv1.ListDetailedFunctionsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Msg.GetFunctions()) != 0 || list.Msg.GetMaxDepth() != domain.MaxDetailDepth {
		t.Errorf("list without the list = %v, want empty with the depth range", list.Msg)
	}
}
