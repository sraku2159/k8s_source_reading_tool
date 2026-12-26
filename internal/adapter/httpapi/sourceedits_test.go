package httpapi_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func (f *fixture) sourceEditClient() uiv1connect.SourceEditServiceClient {
	return uiv1connect.NewSourceEditServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

// stubEdits は、受け取った指定を覚え、決めた答えかエラーを返す SourceEdits。
type stubEdits struct {
	saved   []usecase.EditRequest
	listed  []domain.ComponentName
	got     []domain.EditVersionID
	id      domain.EditVersionID
	version domain.EditVersion
	err     error
}

func (s *stubEdits) Save(_ context.Context, req usecase.EditRequest) (domain.EditVersionID, error) {
	s.saved = append(s.saved, req)
	return s.id, s.err
}

func (s *stubEdits) List(_ context.Context, component domain.ComponentName) ([]domain.EditVersion, error) {
	s.listed = append(s.listed, component)
	if s.err != nil {
		return nil, s.err
	}
	return []domain.EditVersion{s.version}, nil
}

func (s *stubEdits) Get(_ context.Context, id domain.EditVersionID) (domain.EditVersion, error) {
	s.got = append(s.got, id)
	return s.version, s.err
}

// バージョンを残す指定が SourceEdits に届き、バージョンの一覧と中身が .proto の形で返る。
func TestSourceEditService(t *testing.T) {
	created := time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC)
	stub := &stubEdits{
		id: "e2",
		version: domain.EditVersion{
			ID: "e2", Source: "kubernetes", Commit: "abc123", Parent: "e1", Author: domain.EditByAgent, Note: "log",
			CreatedAt: created, Files: []domain.EditedFile{{Path: "cmd/main.go", Content: []byte("package main\n")}},
		},
	}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.Edits = stub }).sourceEditClient()
	ctx := t.Context()

	for _, tc := range []struct {
		author uiv1.SourceEditAuthor
		want   domain.EditAuthorKind
	}{
		{uiv1.SourceEditAuthor_SOURCE_EDIT_AUTHOR_HUMAN, domain.EditByHuman},
		{uiv1.SourceEditAuthor_SOURCE_EDIT_AUTHOR_AGENT, domain.EditByAgent},
	} {
		stub.saved = nil
		res, err := client.SaveSourceEdit(ctx, connect.NewRequest(&uiv1.SaveSourceEditRequest{
			Component: "kube-apiserver", Base: "e1", Path: "cmd/main.go", Content: "package main\n", Author: tc.author, Note: "log",
		}))
		if err != nil {
			t.Fatalf("SaveSourceEdit(%v): %v", tc.author, err)
		}
		want := usecase.EditRequest{Component: "kube-apiserver", Base: "e1", Path: "cmd/main.go", Content: []byte("package main\n"), Author: tc.want, Note: "log"}
		if len(stub.saved) != 1 || fmt.Sprint(stub.saved[0]) != fmt.Sprint(want) {
			t.Errorf("Save got %+v, want [%+v]", stub.saved, want)
		}
		if res.Msg.GetId() != "e2" {
			t.Errorf("SaveSourceEdit id = %q, want e2", res.Msg.GetId())
		}
	}

	wantEdit := &uiv1.SourceEdit{
		Id: "e2", Source: "kubernetes", Commit: "abc123", Parent: "e1", Author: uiv1.SourceEditAuthor_SOURCE_EDIT_AUTHOR_AGENT,
		Note: "log", CreatedAt: timestamppb.New(created),
		Files: []*uiv1.SourceEditFile{{Path: "cmd/main.go", Content: "package main\n"}},
	}
	list, err := client.ListSourceEdits(ctx, connect.NewRequest(&uiv1.ListSourceEditsRequest{Component: "kube-apiserver"}))
	if err != nil {
		t.Fatal(err)
	}
	if want := (&uiv1.ListSourceEditsResponse{Edits: []*uiv1.SourceEdit{wantEdit}}); !proto.Equal(list.Msg, want) || len(stub.listed) != 1 || stub.listed[0] != "kube-apiserver" {
		t.Errorf("ListSourceEdits = %v (asked %v), want %v", list.Msg, stub.listed, want)
	}
	got, err := client.GetSourceEdit(ctx, connect.NewRequest(&uiv1.GetSourceEditRequest{Id: "e2"}))
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(got.Msg.GetEdit(), wantEdit) || len(stub.got) != 1 || stub.got[0] != "e2" {
		t.Errorf("GetSourceEdit = %v (asked %v), want %v", got.Msg, stub.got, wantEdit)
	}
}

// 指定のエラーは SourceEdits に届く前に invalid_argument を返し、SourceEdits のエラーはその種類の code で返る。
func TestSourceEditServiceErrors(t *testing.T) {
	stub := &stubEdits{}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.Edits = stub }).sourceEditClient()
	ctx := t.Context()
	human := uiv1.SourceEditAuthor_SOURCE_EDIT_AUTHOR_HUMAN
	save := func(r *uiv1.SaveSourceEditRequest) error {
		_, err := client.SaveSourceEdit(ctx, connect.NewRequest(r))
		return err
	}
	for name, err := range map[string]error{
		"save without component": save(&uiv1.SaveSourceEditRequest{Path: "a.go", Author: human}),
		"save without author":    save(&uiv1.SaveSourceEditRequest{Component: "kube-apiserver", Path: "a.go"}),
		"list without component": func() error {
			_, err := client.ListSourceEdits(ctx, connect.NewRequest(&uiv1.ListSourceEditsRequest{}))
			return err
		}(),
		"get without id": func() error {
			_, err := client.GetSourceEdit(ctx, connect.NewRequest(&uiv1.GetSourceEditRequest{}))
			return err
		}(),
	} {
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want invalid_argument", name, err)
		}
	}
	if len(stub.saved)+len(stub.listed)+len(stub.got) != 0 {
		t.Errorf("SourceEdits was called: saved %v listed %v got %v", stub.saved, stub.listed, stub.got)
	}
	for _, tc := range []struct {
		err  error
		want connect.Code
	}{
		{fmt.Errorf("base: %w", domain.ErrNotFound), connect.CodeNotFound},
		{fmt.Errorf("base: %w", domain.ErrInvalidArgument), connect.CodeInvalidArgument},
		{fmt.Errorf("path: %w", domain.ErrInvalidPath), connect.CodeInvalidArgument},
	} {
		stub.err = tc.err
		if err := save(&uiv1.SaveSourceEditRequest{Component: "kube-apiserver", Path: "a.go", Author: human}); connect.CodeOf(err) != tc.want {
			t.Errorf("save with %v: err = %v, want %v", tc.err, err, tc.want)
		}
	}
}

// バージョンの保存先がなければ、SourceEditService と、バージョンを重ねる RebuildComponent は failed_precondition を返す。
func TestSourceEditsNotConfigured(t *testing.T) {
	f := newFixture(t)
	f.built("kube-apiserver")
	ctx := t.Context()
	client := f.sourceEditClient()
	_, errSave := client.SaveSourceEdit(ctx, connect.NewRequest(&uiv1.SaveSourceEditRequest{
		Component: "kube-apiserver", Path: "a.go", Author: uiv1.SourceEditAuthor_SOURCE_EDIT_AUTHOR_HUMAN,
	}))
	_, errList := client.ListSourceEdits(ctx, connect.NewRequest(&uiv1.ListSourceEditsRequest{Component: "kube-apiserver"}))
	_, errGet := client.GetSourceEdit(ctx, connect.NewRequest(&uiv1.GetSourceEditRequest{Id: "e1"}))
	_, errRebuild := f.clusterClient().RebuildComponent(ctx, connect.NewRequest(&uiv1.RebuildComponentRequest{Component: "kube-apiserver", Edit: "e1"}))
	for name, err := range map[string]error{"save": errSave, "list": errList, "get": errGet, "rebuild": errRebuild} {
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("%s: err = %v, want failed_precondition", name, err)
		}
	}
	select {
	case c := <-f.cluster.rebuilt:
		t.Errorf("Rebuild was called for %+v", c)
	default:
	}
}

// RebuildComponent の edit は、そのバージョンを重ねてビルドし直す。
func TestRebuildComponentWithEdit(t *testing.T) {
	f := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.Edits = &stubEdits{} })
	f.built("kube-apiserver")
	if _, err := f.clusterClient().RebuildComponent(t.Context(), connect.NewRequest(&uiv1.RebuildComponentRequest{Component: "kube-apiserver", Edit: "e1"})); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	select {
	case c := <-f.cluster.rebuilt:
		if c.name != "kube-apiserver" || c.edit != "e1" {
			t.Errorf("RebuildEdited got %+v, want kube-apiserver with e1", c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RebuildEdited was not called")
	}
}
