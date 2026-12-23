package httpapi_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// stubNames は、受け取った種類と起動オプションを覚え、決めた答えを返す NameDefinitions。
type stubNames struct {
	kinds []domain.GroupVersionKind
	flags []string
	defs  usecase.Definitions
	err   error
}

func (s *stubNames) Kind(_ context.Context, gvk domain.GroupVersionKind) (usecase.Definitions, error) {
	s.kinds = append(s.kinds, gvk)
	return s.defs, s.err
}

func (s *stubNames) Flag(_ context.Context, component domain.ComponentName, name string) (usecase.Definitions, error) {
	s.flags = append(s.flags, string(component)+" "+name)
	return s.defs, s.err
}

func TestNameDefinitions(t *testing.T) {
	stub := &stubNames{defs: usecase.Definitions{Component: "kube-apiserver", Links: []usecase.SourceLink{{
		Position: domain.Position{File: "staging/src/k8s.io/api/apps/v1/types.go", Line: 40, Column: 6}, Permalink: "https://example.invalid/l40",
	}}}}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.Definitions = stub }).sourceClient()
	ctx := t.Context()
	links := []*uiv1.SourceLink{{
		Position:  &uiv1.SourcePosition{Path: "staging/src/k8s.io/api/apps/v1/types.go", Line: 40, Column: 6},
		Permalink: "https://example.invalid/l40",
	}}

	kind, err := client.FindKindDefinition(ctx, connect.NewRequest(&uiv1.FindKindDefinitionRequest{
		Kind: &uiv1.ObjectKind{Group: "apps", Version: "v1", Kind: "Deployment"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if want := (&uiv1.FindKindDefinitionResponse{Component: "kube-apiserver", Links: links}); !proto.Equal(kind.Msg, want) {
		t.Errorf("FindKindDefinition = %v, want %v", kind.Msg, want)
	}
	flag, err := client.FindFlagDefinition(ctx, connect.NewRequest(&uiv1.FindFlagDefinitionRequest{Component: "kubelet", Name: "max-pods"}))
	if err != nil {
		t.Fatal(err)
	}
	if want := (&uiv1.FindFlagDefinitionResponse{Component: "kube-apiserver", Links: links}); !proto.Equal(flag.Msg, want) {
		t.Errorf("FindFlagDefinition = %v, want %v", flag.Msg, want)
	}
	if len(stub.kinds) != 1 || stub.kinds[0] != (domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}) ||
		len(stub.flags) != 1 || stub.flags[0] != "kubelet max-pods" {
		t.Errorf("asked kinds %v and flags %v", stub.kinds, stub.flags)
	}

	// 欠けた要求は invalid_argument、まだビルドしていなければ not_found。
	for _, req := range []*uiv1.FindKindDefinitionRequest{{}, {Kind: &uiv1.ObjectKind{Version: "v1"}}} {
		if _, err := client.FindKindDefinition(ctx, connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("FindKindDefinition(%v): %v, want invalid_argument", req, err)
		}
	}
	for _, req := range []*uiv1.FindFlagDefinitionRequest{{Name: "max-pods"}, {Component: "kubelet"}} {
		if _, err := client.FindFlagDefinition(ctx, connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("FindFlagDefinition(%v): %v, want invalid_argument", req, err)
		}
	}
	stub.err = domain.ErrNotFound
	if _, err := client.FindFlagDefinition(ctx, connect.NewRequest(&uiv1.FindFlagDefinitionRequest{Component: "kubelet", Name: "x"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("FindFlagDefinition before the build: %v, want not_found", err)
	}
}

// 定義の位置を引く仕組みを渡していなければ failed_precondition。
func TestNameDefinitionsNotConfigured(t *testing.T) {
	client := newFixtureWith(t, nil).sourceClient()
	_, err := client.FindKindDefinition(t.Context(), connect.NewRequest(&uiv1.FindKindDefinitionRequest{Kind: &uiv1.ObjectKind{Version: "v1", Kind: "Pod"}}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("FindKindDefinition without name definitions: %v, want failed_precondition", err)
	}
}
