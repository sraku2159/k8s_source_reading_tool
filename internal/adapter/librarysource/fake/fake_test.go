package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/librarysource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunLibrarySource(t, func(t *testing.T) contract.LibrarySourceFixture {
		std := domain.LibraryFile{File: "/lib/net.go", Version: "1.26.10", Path: "net/net.go"}
		grpc := domain.LibraryFile{File: "/lib/server.go", Module: "google.golang.org/grpc", Version: "v1.83.2", Path: "server.go"}
		return contract.LibrarySourceFixture{
			Source: fake.New("/lib", map[domain.LibraryFile]string{std: "package net\n", grpc: "package grpc\n"}),
			Cases: []contract.LibraryCase{
				{File: std.File, Want: std, Content: []byte("package net\n"), Permalink: "https://example.com/@1.26.10/net/net.go#L3"},
				{File: grpc.File, Want: grpc, Content: []byte("package grpc\n"), Permalink: "https://example.com/google.golang.org/grpc@v1.83.2/server.go#L3"},
			},
			Missing: "/lib/missing.go",
			Outside: []string{"/etc/passwd"},
		}
	})
}
