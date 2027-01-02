package httpapi_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

func (f *fixture) sourceClient() uiv1connect.SourceServiceClient {
	return uiv1connect.NewSourceServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

// stubSources は、受け取った指定を覚え、決めた答えかエラーを返す Sources。
type stubSources struct {
	listed    []string
	entries   []domain.DirEntry
	opened    []usecase.SourceRequest
	navigated []domain.Position
	page      usecase.SourcePage
	links     []usecase.SourceLink
	tokens    []domain.SourceToken
	tokenized []string
	err       error
}

func (s *stubSources) Tokens(_ context.Context, _ domain.ComponentName, path string) ([]domain.SourceToken, error) {
	s.tokenized = append(s.tokenized, path)
	return s.tokens, s.err
}

func (s *stubSources) Open(_ context.Context, req usecase.SourceRequest) (usecase.SourcePage, error) {
	s.opened = append(s.opened, req)
	return s.page, s.err
}

func (s *stubSources) ListDir(_ context.Context, _ domain.ComponentName, dir string) ([]domain.DirEntry, error) {
	s.listed = append(s.listed, dir)
	return s.entries, s.err
}

func (s *stubSources) Definition(_ context.Context, _ domain.ComponentName, pos domain.Position) ([]usecase.SourceLink, error) {
	s.navigated = append(s.navigated, pos)
	return s.links, s.err
}

func (s *stubSources) Implementations(_ context.Context, _ domain.ComponentName, pos domain.Position) ([]usecase.SourceLink, error) {
	s.navigated = append(s.navigated, pos)
	return append([]usecase.SourceLink{}, s.links...), s.err
}

func (s *stubSources) Callers(_ context.Context, _ domain.ComponentName, pos domain.Position) ([]usecase.SourceLink, error) {
	s.navigated = append(s.navigated, pos)
	return append([]usecase.SourceLink{}, s.links...), s.err
}

// フレームのファイルと行が Open に届き、中身と permalink と作業ツリーの変更の有無が返る。定義と実装は位置ごとに返る。
func TestSourceService(t *testing.T) {
	stub := &stubSources{
		page: usecase.SourcePage{
			Component: "kube-controller-manager", Path: "pkg/controller/deployment/sync.go", Line: 233,
			Content: []byte("package deployment\n"), Commit: "abc123",
			Permalink: "https://github.com/kubernetes/kubernetes/blob/abc123/pkg/controller/deployment/sync.go#L233",
			Dirty:     true,
			Edit:      "e1",
			Edited:    true,
			Original:  []byte("package old\n"),
		},
		links: []usecase.SourceLink{{
			Position:  domain.Position{File: "pkg/controller/controller_utils.go", Line: 10, Column: 6},
			Permalink: "https://github.com/kubernetes/kubernetes/blob/abc123/pkg/controller/controller_utils.go#L10",
		}},
	}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.View = stub }).sourceClient()
	ctx := t.Context()

	res, err := client.OpenSource(ctx, connect.NewRequest(&uiv1.OpenSourceRequest{
		Component: "kube-controller-manager", File: "/src/kubernetes/pkg/controller/deployment/sync.go", Line: 233,
	}))
	if err != nil {
		t.Fatal(err)
	}
	wantOpen := usecase.SourceRequest{Component: "kube-controller-manager", File: "/src/kubernetes/pkg/controller/deployment/sync.go", Line: 233}
	if len(stub.opened) != 1 || stub.opened[0] != wantOpen {
		t.Errorf("Open got %v, want [%v]", stub.opened, wantOpen)
	}
	wantPage := &uiv1.OpenSourceResponse{
		Component: "kube-controller-manager", Path: "pkg/controller/deployment/sync.go", Line: 233,
		Content: "package deployment\n", Commit: "abc123", Permalink: stub.page.Permalink, Dirty: true,
		Edit: "e1", Edited: true, OriginalContent: "package old\n",
	}
	if !proto.Equal(res.Msg, wantPage) {
		t.Errorf("OpenSource = %v, want %v", res.Msg, wantPage)
	}

	stub.entries = []domain.DirEntry{{Name: "deployment", Dir: true}, {Name: "doc.go"}}
	dir, err := client.ListSourceDir(ctx, connect.NewRequest(&uiv1.ListSourceDirRequest{Component: "kube-controller-manager", Dir: "pkg/controller"}))
	if err != nil {
		t.Fatal(err)
	}
	wantDir := &uiv1.ListSourceDirResponse{Entries: []*uiv1.SourceDirEntry{{Name: "deployment", Dir: true}, {Name: "doc.go"}}}
	if !proto.Equal(dir.Msg, wantDir) || !slices.Equal(stub.listed, []string{"pkg/controller"}) {
		t.Errorf("ListSourceDir = %v (asked %v), want %v for pkg/controller", dir.Msg, stub.listed, wantDir)
	}

	pos := &uiv1.SourcePosition{Path: "pkg/controller/deployment/sync.go", Line: 233, Column: 12}
	wantLink := &uiv1.SourceLink{
		Position:  &uiv1.SourcePosition{Path: "pkg/controller/controller_utils.go", Line: 10, Column: 6},
		Permalink: stub.links[0].Permalink,
	}
	def, err := client.FindDefinition(ctx, connect.NewRequest(&uiv1.FindDefinitionRequest{Component: "kube-controller-manager", Position: pos}))
	if err != nil {
		t.Fatal(err)
	}
	if got := def.Msg.GetLinks(); len(got) != 1 || !proto.Equal(got[0], wantLink) {
		t.Errorf("FindDefinition = %v, want [%v]", got, wantLink)
	}
	impl, err := client.FindImplementations(ctx, connect.NewRequest(&uiv1.FindImplementationsRequest{Component: "kube-controller-manager", Position: pos}))
	if err != nil {
		t.Fatal(err)
	}
	if got := impl.Msg.GetLinks(); len(got) != 1 || !proto.Equal(got[0], wantLink) {
		t.Errorf("FindImplementations = %v, want [%v]", got, wantLink)
	}
	callers, err := client.FindCallers(ctx, connect.NewRequest(&uiv1.FindCallersRequest{Component: "kube-controller-manager", Position: pos}))
	if err != nil {
		t.Fatal(err)
	}
	if got := callers.Msg.GetLinks(); len(got) != 1 || !proto.Equal(got[0], wantLink) {
		t.Errorf("FindCallers = %v, want [%v]", got, wantLink)
	}
	wantPos := domain.Position{File: "pkg/controller/deployment/sync.go", Line: 233, Column: 12}
	if len(stub.navigated) != 3 || slices.ContainsFunc(stub.navigated, func(p domain.Position) bool { return p != wantPos }) {
		t.Errorf("navigated positions = %v, want three of %v", stub.navigated, wantPos)
	}
}

// ライブラリのファイルは、どのライブラリのどのバージョンかを付けて返す。
func TestSourceServiceLibrary(t *testing.T) {
	file := domain.LibraryFile{File: "/srv/kaidoku/gomodcache/google.golang.org/grpc@v1.81.1/server.go", Module: "google.golang.org/grpc", Version: "v1.81.1", Path: "server.go"}
	stub := &stubSources{
		page:  usecase.SourcePage{Component: "etcd", Path: file.File, Line: 3, Library: &file},
		links: []usecase.SourceLink{{Position: domain.Position{File: file.File, Line: 3, Column: 6}, Library: &file}},
	}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.View = stub }).sourceClient()
	want := &uiv1.LibraryFile{Module: file.Module, Version: file.Version, Path: file.Path}
	page, err := client.OpenSource(t.Context(), connect.NewRequest(&uiv1.OpenSourceRequest{Component: "etcd", File: file.File, Line: 3}))
	if err != nil || !proto.Equal(page.Msg.GetLibrary(), want) || page.Msg.GetPath() != file.File {
		t.Errorf("OpenSource = %v, %v; want %v at %s", page, err, want, file.File)
	}
	def, err := client.FindDefinition(t.Context(), connect.NewRequest(&uiv1.FindDefinitionRequest{Component: "etcd", Position: &uiv1.SourcePosition{Path: file.File, Line: 3, Column: 6}}))
	if err != nil || len(def.Msg.GetLinks()) != 1 || !proto.Equal(def.Msg.GetLinks()[0].GetLibrary(), want) {
		t.Errorf("FindDefinition = %v, %v; want a link into %v", def, err, want)
	}
}

// エラーの種類ごとの応答。パスの形のエラーは invalid_argument。リポジトリの外はエラーにせず outside_repository で返す。
func TestSourceServiceErrors(t *testing.T) {
	ctx := t.Context()
	open := func(client uiv1connect.SourceServiceClient, req *uiv1.OpenSourceRequest) error {
		_, err := client.OpenSource(ctx, connect.NewRequest(req))
		return err
	}
	frame := &uiv1.OpenSourceRequest{Component: "kube-controller-manager", File: "pkg/a.go", Line: 1}
	withErr := func(err error) uiv1connect.SourceServiceClient {
		return newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.View = &stubSources{err: err} }).sourceClient()
	}
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"invalid path", fmt.Errorf("open: %w", domain.ErrInvalidPath), connect.CodeInvalidArgument},
		{"not built or no file", fmt.Errorf("open: %w", domain.ErrNotFound), connect.CodeNotFound},
		{"line below 1", fmt.Errorf("open: %w", domain.ErrInvalidArgument), connect.CodeInvalidArgument},
	}
	for _, c := range cases {
		if err := open(withErr(c.err), frame); connect.CodeOf(err) != c.want {
			t.Errorf("%s: code = %v (%v), want %v", c.name, connect.CodeOf(err), err, c.want)
		}
	}

	outside, err := withErr(fmt.Errorf("open: %w", usecase.ErrOutsideRepository)).OpenSource(ctx, connect.NewRequest(&uiv1.OpenSourceRequest{
		Component: "kube-controller-manager", File: "/usr/local/go/src/sync/once.go", Line: 50,
	}))
	if err != nil {
		t.Fatal(err)
	}
	wantOutside := &uiv1.OpenSourceResponse{Component: "kube-controller-manager", Line: 50, OutsideRepository: true}
	if !proto.Equal(outside.Msg, wantOutside) {
		t.Errorf("outside the repository = %v, want %v", outside.Msg, wantOutside)
	}

	ok := withErr(nil)
	if err := open(ok, &uiv1.OpenSourceRequest{File: "pkg/a.go", Line: 1}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("no component: code = %v, want invalid_argument", connect.CodeOf(err))
	}
	if err := open(ok, &uiv1.OpenSourceRequest{Component: "etcd", Line: 1}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("no file: code = %v, want invalid_argument", connect.CodeOf(err))
	}
	if _, err := ok.FindDefinition(ctx, connect.NewRequest(&uiv1.FindDefinitionRequest{Component: "etcd"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("no position: code = %v, want invalid_argument", connect.CodeOf(err))
	}

	for name, c := range map[string]struct {
		err  error
		want connect.Code
	}{
		"no directory": {fmt.Errorf("list: %w", domain.ErrNotFound), connect.CodeNotFound},
		"invalid path": {fmt.Errorf("list: %w", domain.ErrInvalidPath), connect.CodeInvalidArgument},
	} {
		if _, err := withErr(c.err).ListSourceDir(ctx, connect.NewRequest(&uiv1.ListSourceDirRequest{Component: "etcd", Dir: "x"})); connect.CodeOf(err) != c.want {
			t.Errorf("list %s: code = %v, want %v", name, connect.CodeOf(err), c.want)
		}
	}
	if _, err := ok.ListSourceDir(ctx, connect.NewRequest(&uiv1.ListSourceDirRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("list without a component: code = %v, want invalid_argument", connect.CodeOf(err))
	}

	unset := newFixtureWith(t, nil).sourceClient()
	if _, err := unset.ListSourceDir(ctx, connect.NewRequest(&uiv1.ListSourceDirRequest{Component: "etcd"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("list without sources: code = %v, want failed_precondition", connect.CodeOf(err))
	}
	if err := open(unset, frame); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("without sources: code = %v, want failed_precondition", connect.CodeOf(err))
	}
	if _, err := unset.FindImplementations(ctx, connect.NewRequest(&uiv1.FindImplementationsRequest{
		Component: "etcd", Position: &uiv1.SourcePosition{Path: "pkg/a.go", Line: 1, Column: 1},
	})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("implementations without sources: code = %v, want failed_precondition", connect.CodeOf(err))
	}
	if _, err := unset.FindCallers(ctx, connect.NewRequest(&uiv1.FindCallersRequest{
		Component: "etcd", Position: &uiv1.SourcePosition{Path: "pkg/a.go", Line: 1, Column: 1},
	})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("callers without sources: code = %v, want failed_precondition", connect.CodeOf(err))
	}
}

// 語は、行、列、長さ、種類の4つの数ずつ並べて返る。種類は proto の番号にする。
func TestSourceServiceTokens(t *testing.T) {
	stub := &stubSources{tokens: []domain.SourceToken{
		{Line: 1, Column: 1, Length: 7, Kind: domain.SourceTokenKeyword},
		{Line: 3, Column: 6, Length: 4, Kind: domain.SourceTokenFunction},
		{Line: 4, Column: 2, Length: 1, Kind: domain.SourceTokenLocalVariable},
		{Line: 4, Column: 4, Length: 1, Kind: 0}, // 決まった種類でない語は落とす
	}}
	client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.View = stub }).sourceClient()
	res, err := client.GetSourceTokens(t.Context(), connect.NewRequest(&uiv1.GetSourceTokensRequest{
		Component: "kube-controller-manager", Path: "pkg/controller/deployment/sync.go",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := []uint32{
		1, 1, 7, uint32(uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_KEYWORD),
		3, 6, 4, uint32(uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_FUNCTION),
		4, 2, 1, uint32(uiv1.SourceTokenKind_SOURCE_TOKEN_KIND_LOCAL_VARIABLE),
	}
	if !slices.Equal(res.Msg.GetData(), want) {
		t.Errorf("data = %v, want %v", res.Msg.GetData(), want)
	}
	if !slices.Equal(stub.tokenized, []string{"pkg/controller/deployment/sync.go"}) {
		t.Errorf("Tokens got %v", stub.tokenized)
	}
}

// どの語の種類にも、名前のそろった proto の値がある。
func TestSourceTokenKindsMatchTheProto(t *testing.T) {
	for k := domain.SourceTokenKeyword; k.Valid(); k++ {
		stub := &stubSources{tokens: []domain.SourceToken{{Line: 1, Column: 1, Length: 1, Kind: k}}}
		client := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.View = stub }).sourceClient()
		res, err := client.GetSourceTokens(t.Context(), connect.NewRequest(&uiv1.GetSourceTokensRequest{Component: "etcd", Path: "a.go"}))
		if err != nil {
			t.Fatal(err)
		}
		data := res.Msg.GetData()
		if len(data) != 4 {
			t.Fatalf("%v: data = %v, want one token", k, data)
		}
		name := uiv1.SourceTokenKind(data[3]).String()
		if want := "SOURCE_TOKEN_KIND_" + upperSnake(k.String()); name != want {
			t.Errorf("%v: proto kind = %s, want %s", k, name, want)
		}
	}
}

// upperSnake は localVariable を LOCAL_VARIABLE にする。
func upperSnake(s string) string {
	var out []rune
	for i, r := range s {
		if r >= 'A' && r <= 'Z' && i > 0 {
			out = append(out, '_')
		}
		out = append(out, r)
	}
	return strings.ToUpper(string(out))
}

func TestSourceServiceTokensErrors(t *testing.T) {
	ctx := t.Context()
	withErr := func(err error) uiv1connect.SourceServiceClient {
		return newFixtureWith(t, nil, func(c *httpapi.Config) { c.Sources.View = &stubSources{err: err} }).sourceClient()
	}
	get := func(client uiv1connect.SourceServiceClient, req *uiv1.GetSourceTokensRequest) connect.Code {
		_, err := client.GetSourceTokens(ctx, connect.NewRequest(req))
		return connect.CodeOf(err)
	}
	file := &uiv1.GetSourceTokensRequest{Component: "etcd", Path: "a.go"}
	if got := get(withErr(fmt.Errorf("tokens: %w", domain.ErrNotFound)), file); got != connect.CodeNotFound {
		t.Errorf("not found: code = %v", got)
	}
	if got := get(withErr(fmt.Errorf("tokens: %w", domain.ErrInvalidPath)), file); got != connect.CodeInvalidArgument {
		t.Errorf("invalid path: code = %v", got)
	}
	if got := get(withErr(nil), &uiv1.GetSourceTokensRequest{Path: "a.go"}); got != connect.CodeInvalidArgument {
		t.Errorf("no component: code = %v", got)
	}
	if got := get(withErr(nil), &uiv1.GetSourceTokensRequest{Component: "etcd"}); got != connect.CodeInvalidArgument {
		t.Errorf("no path: code = %v", got)
	}
	if got := get(newFixtureWith(t, nil).sourceClient(), file); got != connect.CodeFailedPrecondition {
		t.Errorf("without sources: code = %v", got)
	}
}
