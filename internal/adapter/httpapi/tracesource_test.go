package httpapi_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	codenavigatorfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/fake"
	featuregatefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	lineinfofake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/fake"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	coreport "github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// stubReadings は、トレース t1 のソースを返す TraceReadings。
type stubReadings struct{ reading usecase.TraceReading }

func (s stubReadings) At(_ context.Context, id domain.TraceID, _ domain.ComponentName) (usecase.TraceReading, error) {
	if id != "t1" {
		return usecase.TraceReading{}, domain.ErrNotFound
	}
	return s.reading, nil
}

// builtSources は、決まったビルドを返す usecase.SourceLister。
type builtSources []usecase.ComponentSource

func (s builtSources) Sources() []usecase.ComponentSource { return s }

// トレースの ID を添えると、最後のビルドではなく、トレースを記録したときのソースで答え、どのソースかを返す。取り出したソースが
// 消されていれば、中身は返し、定義と語の種類は failed_precondition にする。
func TestSourceOfTrace(t *testing.T) {
	const location, commit, component = "https://github.com/kubernetes/kubernetes", "0123456789012345678901234567890123456789", "kube-apiserver"
	repo := sourcefetcherfake.New(location, location)
	repo.Commit(domain.Commit{Hash: commit}, map[string]string{"main.go": "package main\n"}, "v1.36.0")
	build := domain.BuildSource{Resolved: domain.ResolvedSource{Spec: domain.SourceSpec{Location: location, Ref: "v1.36.0"}, Commit: commit}, Dir: "/src"}
	sources := builtSources{{Component: component, Source: domain.PreparedSource{Build: build}}}
	browser := sourcebrowserfake.New(repo)
	view, err := usecase.NewSourceView(sources, browser, func(string) (coreport.CodeNavigator, error) { return codenavigatorfake.New(), nil })
	if err != nil {
		t.Fatal(err)
	}
	lines, err := usecase.NewLineDetails(sources, browser, lineinfofake.New(), featuregatefake.New())
	if err != nil {
		t.Fatal(err)
	}
	current := domain.BuildSource{Resolved: domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v1.34.0"}, Commit: "c34"}, Edit: "e2"}
	for _, block := range []usecase.NavigationBlock{usecase.NavigationAvailable, usecase.NavigationRemoved} {
		stub, stubLines := &stubSources{}, &stubLineDetails{}
		client := newFixtureWith(t, nil, func(c *httpapi.Config) {
			c.Sources.View, c.Sources.Lines = stub, stubLines
			c.Sources.Traces = stubReadings{usecase.TraceReading{
				Origin:  usecase.TraceOrigin{Match: usecase.SourceDifferent, Source: build, Current: &current, Navigation: block},
				Sources: view, Lines: lines,
			}}
		}).sourceClient()
		ctx := t.Context()

		res, err := client.OpenSource(ctx, connect.NewRequest(&uiv1.OpenSourceRequest{Component: component, File: "main.go", Line: 1, TraceId: "t1"}))
		if err != nil {
			t.Fatal(err)
		}
		want := &uiv1.TraceSource{Match: "different", Ref: "v1.36.0", CurrentRef: "v1.34.0", CurrentCommit: "c34", CurrentEdit: "e2", Navigation: string(block)}
		if res.Msg.GetContent() != "package main\n" || res.Msg.GetCommit() != commit || !proto.Equal(res.Msg.GetTraceSource(), want) {
			t.Errorf("OpenSource = %v, want the file at %s with %v", res.Msg, commit, want)
		}
		wantCode := connect.Code(0)
		if block != usecase.NavigationAvailable {
			wantCode = connect.CodeFailedPrecondition
		}
		_, err = client.FindDefinition(ctx, connect.NewRequest(&uiv1.FindDefinitionRequest{Component: component, Position: &uiv1.SourcePosition{Path: "main.go", Line: 1, Column: 1}, TraceId: "t1"}))
		if got := codeOf(err); got != wantCode {
			t.Errorf("FindDefinition with block %q: %v, want code %v", block, err, wantCode)
		}
		_, err = client.GetSourceTokens(ctx, connect.NewRequest(&uiv1.GetSourceTokensRequest{Component: component, Path: "main.go", TraceId: "t1"}))
		if got := codeOf(err); got != wantCode {
			t.Errorf("GetSourceTokens with block %q: %v, want code %v", block, err, wantCode)
		}
		if _, err := client.GetLineFeatureGates(ctx, connect.NewRequest(&uiv1.GetLineFeatureGatesRequest{Component: component, Path: "main.go", Line: 1, TraceId: "t1"})); err != nil {
			t.Errorf("GetLineFeatureGates: %v", err)
		}
		_, err = client.OpenSource(ctx, connect.NewRequest(&uiv1.OpenSourceRequest{Component: component, File: "main.go", Line: 1, TraceId: "gone"}))
		if codeOf(err) != connect.CodeNotFound {
			t.Errorf("OpenSource of an unknown trace = %v, want not_found", err)
		}
		if len(stub.opened)+len(stub.navigated)+len(stub.tokenized)+len(stubLines.asked) != 0 {
			t.Errorf("the source of the last build was asked: %+v %+v", stub, stubLines)
		}
	}
}

// codeOf は、エラーがなければ 0 を返す。
func codeOf(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}
