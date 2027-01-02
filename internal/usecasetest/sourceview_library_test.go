package usecasetest_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	navigatorfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/librarysource/golang"
	sourcebrowsergit "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// TestSourceViewOpensLibraries は、本物の git のリポジトリと、本物と同じ並べ方の GOROOT とモジュールキャッシュのファイルで、
// 標準ライブラリと外部のモジュールのファイルを開き、定義の位置をリポジトリのものとライブラリのものに分けて返すことを確かめる。
func TestSourceViewOpensLibraries(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	installs, modCache := filepath.Join(base, "installs", "go"), filepath.Join(base, "gomodcache")
	server, grpc := filepath.Join(installs, "1.26.11", "src", "net", "http", "server.go"), filepath.Join(modCache, "google.golang.org", "grpc@v1.81.1", "server.go")
	secret := filepath.Join(base, "admin.kubeconfig")
	for file, content := range map[string]string{
		filepath.Join(repo, "main.go"): "package main\n",
		server:                         "package http\n",
		filepath.Join(installs, "1.26.11", "VERSION"): "go1.26.11\n",
		grpc:   "package grpc\n",
		secret: "secret\n",
		filepath.Join(repo, "_kaidoku", "goroot", "x"): "",
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Go 1.9 以前のビルドが、ソースのディレクトリに作る専用の GOROOT。
	if err := os.Symlink(filepath.Join(installs, "1.26.11", "src"), filepath.Join(repo, "_kaidoku", "goroot", "src")); err != nil {
		t.Fatal(err)
	}
	commit := commitAll(t, repo, "main.go")

	libraries, err := golang.New(golang.Config{Installs: []string{installs}, ModCache: modCache})
	if err != nil {
		t.Fatal(err)
	}
	browser, err := sourcebrowsergit.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sources := &sourceList{}
	sources.set(usecase.ComponentSource{Component: "etcd", Source: domain.PreparedSource{Build: domain.BuildSource{
		Resolved: domain.ResolvedSource{Commit: commit, WorkTree: repo}, Dir: repo,
	}}})
	nav := navigatorfake.New()
	from := domain.Position{File: "main.go", Line: 1, Column: 1}
	nav.Set(navigatorfake.Definition, from,
		domain.Position{File: grpc, Line: 1, Column: 9}, domain.Position{File: secret, Line: 1, Column: 1}, domain.Position{File: "main.go", Line: 1, Column: 9})
	view, err := usecase.NewSourceView(sources, browser, func(string) (port.CodeNavigator, error) { return nav, nil }, usecase.WithLibraries(libraries))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = view.Close() })

	ctx := testContext(t)
	for _, tc := range []struct {
		name, file string
		want       domain.LibraryFile
		wantErr    error
	}{
		{"standard library", server, domain.LibraryFile{File: server, Version: "1.26.11", Path: "net/http/server.go"}, nil},
		{"module", grpc, domain.LibraryFile{File: grpc, Module: "google.golang.org/grpc", Version: "v1.81.1", Path: "server.go"}, nil},
		{"private GOROOT", filepath.Join(repo, "_kaidoku", "goroot", "src", "net", "http", "server.go"), domain.LibraryFile{File: server, Version: "1.26.11", Path: "net/http/server.go"}, nil},
		{"missing module", filepath.Join(modCache, "google.golang.org", "grpc@v1.0.0", "server.go"), domain.LibraryFile{}, domain.ErrNotFound},
		{"another file", secret, domain.LibraryFile{}, usecase.ErrOutsideRepository},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, err := view.Open(ctx, usecase.SourceRequest{Component: "etcd", File: tc.file, Line: 1})
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("Open(%q) = %+v, %v; want %v", tc.file, page, err, tc.wantErr)
				}
				return
			}
			if err != nil || page.Library == nil || *page.Library != tc.want || page.Path != tc.want.File || len(page.Content) == 0 {
				t.Errorf("Open(%q) = %+v, %v; want %+v", tc.file, page, err, tc.want)
			}
		})
	}

	links, err := view.Definition(ctx, "etcd", from)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 2 || links[0].Position.File != "main.go" || links[0].Library != nil ||
		links[1].Position.File != grpc || links[1].Library == nil || links[1].Library.Module != "google.golang.org/grpc" {
		t.Errorf("Definition = %+v, want main.go and then the file of the module", links)
	}
	if _, err := view.Definition(context.Background(), "etcd", domain.Position{File: secret, Line: 1, Column: 1}); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("Definition in %s: %v, want ErrInvalidPath", secret, err)
	}
}
