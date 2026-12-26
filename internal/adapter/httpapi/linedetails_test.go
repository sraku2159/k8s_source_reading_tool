package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// lineAsk は、LineDetails に届いた指定。
type lineAsk struct {
	component domain.ComponentName
	path      string
	line      int
}

// stubLineDetails は、受け取った指定を覚え、決めた答えかエラーを返す LineDetails。Info と FeatureGates のエラーは別に決める。
type stubLineDetails struct {
	asked   []lineAsk
	info    domain.LineInfo
	infoErr error
	gates   []domain.FeatureGate
	gateErr error
	fn      string
	fnErr   error
}

func (s *stubLineDetails) Info(_ context.Context, component domain.ComponentName, path string, line int) (domain.LineInfo, error) {
	s.asked = append(s.asked, lineAsk{component, path, line})
	return s.info, s.infoErr
}

func (s *stubLineDetails) FeatureGates(_ context.Context, component domain.ComponentName, path string, line int) ([]domain.FeatureGate, error) {
	s.asked = append(s.asked, lineAsk{component, path, line})
	return s.gates, s.gateErr
}

func (s *stubLineDetails) Function(_ context.Context, component domain.ComponentName, path string, line int) (string, error) {
	s.asked = append(s.asked, lineAsk{component, path, line})
	return s.fn, s.fnErr
}

// 行を含む関数の名前が返り、関数の外の行は not_found になる。
func TestGetLineFunction(t *testing.T) {
	const fn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"
	stub := &stubLineDetails{fn: fn}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.Lines = stub }).sourceClient()
	req := &uiv1.GetLineFunctionRequest{Component: "kube-controller-manager", Path: "pkg/controller/deployment/deployment_controller.go", Line: 600}
	got, err := client.GetLineFunction(t.Context(), connect.NewRequest(req))
	if err != nil || got.Msg.GetFunction() != fn {
		t.Errorf("GetLineFunction = %v, %v, want %q", got, err, fn)
	}
	if want := (lineAsk{"kube-controller-manager", req.GetPath(), 600}); len(stub.asked) != 1 || stub.asked[0] != want {
		t.Errorf("asked %v, want [%v]", stub.asked, want)
	}
	stub.fnErr = fmt.Errorf("not in a function: %w", domain.ErrNotFound)
	if _, err := client.GetLineFunction(t.Context(), connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("outside a function: code = %v, want not_found", connect.CodeOf(err))
	}
}

// 行を変更した PR（KEP とマージの時刻つき）と、行で判定している feature gate が、選んだ行ごとに返る。
func TestLineDetails(t *testing.T) {
	merged := time.Date(2026, 4, 1, 9, 30, 0, 0, time.UTC)
	stub := &stubLineDetails{
		info: domain.LineInfo{PullRequests: []domain.PullRequest{
			{Number: 123, Title: "Add PodLevelResources", URL: "https://github.com/kubernetes/kubernetes/pull/123", MergedAt: merged,
				KEPs: []domain.KEP{{Number: 2837, Title: "Pod level resources", URL: "https://github.com/kubernetes/enhancements/issues/2837"}}},
			{Number: 45, Title: "Refactor", URL: "https://github.com/kubernetes/kubernetes/pull/45"},
		}},
		gates: []domain.FeatureGate{
			{Name: "PodLevelResources", Default: false, Stage: domain.StageAlpha,
				KEP:        &domain.KEP{Number: 2837, Title: "Pod level resources", URL: "https://github.com/kubernetes/enhancements/issues/2837"},
				Definition: domain.Position{File: "pkg/features/kube_features.go", Line: 30, Column: 2}},
			{Name: "SidecarContainers", Default: true, Stage: domain.StageGA, LockToDefault: true},
		},
	}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.Lines = stub }).sourceClient()
	ctx := t.Context()

	info, err := client.GetLineInfo(ctx, connect.NewRequest(&uiv1.GetLineInfoRequest{
		Component: "kube-controller-manager", Path: "pkg/controller/deployment/sync.go", Line: 233,
	}))
	if err != nil {
		t.Fatal(err)
	}
	kep := &uiv1.KEP{Number: 2837, Title: "Pod level resources", Url: "https://github.com/kubernetes/enhancements/issues/2837"}
	wantInfo := &uiv1.GetLineInfoResponse{PullRequests: []*uiv1.PullRequest{
		{Number: 123, Title: "Add PodLevelResources", Url: "https://github.com/kubernetes/kubernetes/pull/123",
			MergedAt: timestamppb.New(merged), Keps: []*uiv1.KEP{kep}},
		{Number: 45, Title: "Refactor", Url: "https://github.com/kubernetes/kubernetes/pull/45"},
	}}
	if !proto.Equal(info.Msg, wantInfo) {
		t.Errorf("GetLineInfo = %v, want %v", info.Msg, wantInfo)
	}

	gates, err := client.GetLineFeatureGates(ctx, connect.NewRequest(&uiv1.GetLineFeatureGatesRequest{
		Component: "kube-controller-manager", Path: "pkg/controller/deployment/sync.go", Line: 233,
	}))
	if err != nil {
		t.Fatal(err)
	}
	wantGates := &uiv1.GetLineFeatureGatesResponse{Gates: []*uiv1.FeatureGate{
		{Name: "PodLevelResources", Stage: "alpha", Kep: kep,
			Definition: &uiv1.SourcePosition{Path: "pkg/features/kube_features.go", Line: 30, Column: 2}},
		{Name: "SidecarContainers", Default: true, Stage: "ga", LockToDefault: true},
	}}
	if !proto.Equal(gates.Msg, wantGates) {
		t.Errorf("GetLineFeatureGates = %v, want %v", gates.Msg, wantGates)
	}
	want := lineAsk{"kube-controller-manager", "pkg/controller/deployment/sync.go", 233}
	if len(stub.asked) != 2 || stub.asked[0] != want || stub.asked[1] != want {
		t.Errorf("asked %v, want [%v %v]", stub.asked, want, want)
	}
}

// 片方の取得元が失敗しても、もう片方は返る。エラーの種類ごとの応答と、周辺情報がないときの応答。
func TestLineDetailsErrors(t *testing.T) {
	ctx := t.Context()
	at := func(stub *stubLineDetails) (error, error) {
		client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.Lines = stub }).sourceClient()
		_, infoErr := client.GetLineInfo(ctx, connect.NewRequest(&uiv1.GetLineInfoRequest{Component: "etcd", Path: "server/a.go", Line: 3}))
		_, gateErr := client.GetLineFeatureGates(ctx, connect.NewRequest(&uiv1.GetLineFeatureGatesRequest{Component: "etcd", Path: "server/a.go", Line: 3}))
		return infoErr, gateErr
	}

	infoErr, gateErr := at(&stubLineDetails{infoErr: errors.New("github: no token")})
	if connect.CodeOf(infoErr) != connect.CodeInternal || gateErr != nil {
		t.Errorf("info source failing: info = %v, gates = %v, want internal and no error", infoErr, gateErr)
	}
	for name, c := range map[string]struct {
		err  error
		want connect.Code
	}{
		"not built":    {fmt.Errorf("line details: %w", domain.ErrNotFound), connect.CodeNotFound},
		"invalid path": {fmt.Errorf("line details: %w", domain.ErrInvalidPath), connect.CodeInvalidArgument},
		"line outside": {fmt.Errorf("line details: %w", domain.ErrInvalidArgument), connect.CodeInvalidArgument},
	} {
		infoErr, gateErr := at(&stubLineDetails{infoErr: c.err, gateErr: c.err})
		if connect.CodeOf(infoErr) != c.want || connect.CodeOf(gateErr) != c.want {
			t.Errorf("%s: codes = %v, %v, want %v", name, connect.CodeOf(infoErr), connect.CodeOf(gateErr), c.want)
		}
	}

	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.Lines = &stubLineDetails{} }).sourceClient()
	if _, err := client.GetLineInfo(ctx, connect.NewRequest(&uiv1.GetLineInfoRequest{Path: "a.go", Line: 1})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("no component: code = %v, want invalid_argument", connect.CodeOf(err))
	}
	if _, err := client.GetLineFeatureGates(ctx, connect.NewRequest(&uiv1.GetLineFeatureGatesRequest{Component: "etcd", Line: 1})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("no path: code = %v, want invalid_argument", connect.CodeOf(err))
	}
	unset := newFixtureWith(t, nil).sourceClient()
	if _, err := unset.GetLineInfo(ctx, connect.NewRequest(&uiv1.GetLineInfoRequest{Component: "etcd", Path: "a.go", Line: 1})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("without line details: code = %v, want failed_precondition", connect.CodeOf(err))
	}
}
