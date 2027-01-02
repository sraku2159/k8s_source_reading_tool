package golang_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/librarysource/golang"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const source = "package x\n\nfunc F() {}\n"

// library は、Go のインストール先とモジュールキャッシュを置いたディレクトリ。
type library struct{ dir, installs, modCache string }

func (l library) path(parts ...string) string {
	return filepath.Join(append([]string{l.dir}, parts...)...)
}

// newLibrary は、本物と同じ並べ方のファイルを、新しいディレクトリに置く。
func newLibrary(t *testing.T) library {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := library{dir: dir, installs: filepath.Join(dir, "installs", "go"), modCache: filepath.Join(dir, "modcache")}
	origin := func(url, hash, subdir string) string {
		return `{"Version":"v1","Origin":{"VCS":"git","URL":"` + url + `","Hash":"` + hash + `","Subdir":"` + subdir + `"}}`
	}
	for name, content := range map[string]string{
		"installs/go/1.26.10/VERSION":                                              "go1.26.10\ntime 2026-08-01T00:00:00Z\n",
		"installs/go/1.26.10/src/net/net.go":                                       source,
		"installs/go/1.26.10/bin/go":                                               "not source code",
		"modcache/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/VERSION":        "go1.27.4\n",
		"modcache/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/src/fmt/fmt.go": source,
		"modcache/google.golang.org/grpc@v1.83.2/server.go":                        source,
		"modcache/cache/download/google.golang.org/grpc/@v/v1.83.2.info":           origin("https://github.com/grpc/grpc-go", "030ee8", ""),
		"modcache/go.opentelemetry.io/otel/trace@v1.45.0/trace.go":                 source,
		"modcache/cache/download/go.opentelemetry.io/otel/trace/@v/v1.45.0.info":   origin("https://github.com/open-telemetry/opentelemetry-go", "93a693", "trace"),
		"modcache/golang.org/x/net@v0.61.0/http2/frame.go":                         source,
		"modcache/cache/download/golang.org/x/net/@v/v0.61.0.info":                 origin("https://go.googlesource.com/net", "abc123", ""),
		"modcache/github.com/!burnt!sushi/toml@v1.5.0/decode.go":                   source,
		"modcache/cache/download/github.com/!burnt!sushi/toml/@v/v1.5.0.info":      `{"Version":"v1.5.0"}`,
		"modcache/evil.example.com/x@v1.0.0/x.go":                                  source,
		"modcache/cache/download/evil.example.com/x/@v/v1.0.0.info":                origin("javascript:alert(1)", "abc", ""),
		"secret/admin.kubeconfig":                                                  "secret",
		"source/etcd/_kaidoku/goroot/kaidoku-ready":                                "",
		"source/etcd/server/main.go":                                               source,
	} {
		file := l.path(filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		// Go 1.9 以前のビルドが、ソースのディレクトリに作る専用の GOROOT（builder/internal/goroot）。
		"source/etcd/_kaidoku/goroot/src": l.path("installs", "go", "1.26.10", "src"),
		// モジュールや GOROOT の中から、外を指すリンク。
		"modcache/google.golang.org/grpc@v1.83.2/leak.go": l.path("secret", "admin.kubeconfig"),
		"installs/go/1.26.10/src/leak.go":                 l.path("secret", "admin.kubeconfig"),
	} {
		if err := os.Symlink(target, l.path(filepath.FromSlash(link))); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func newSource(t *testing.T, l library, download func(context.Context, string, string) error) *golang.Source {
	t.Helper()
	s, err := golang.New(golang.Config{Installs: []string{l.installs}, ModCache: l.modCache, Download: download})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContract(t *testing.T) {
	contract.RunLibrarySource(t, func(t *testing.T) contract.LibrarySourceFixture {
		l := newLibrary(t)
		file := func(name, want, module, version, path, permalink string) contract.LibraryCase {
			return contract.LibraryCase{
				File: l.path(name), Content: []byte(source), Permalink: permalink,
				Want: domain.LibraryFile{File: l.path(want), Module: module, Version: version, Path: path},
			}
		}
		const netGo = "installs/go/1.26.10/src/net/net.go"
		const grpc = "modcache/google.golang.org/grpc@v1.83.2/server.go"
		const grpcLink = "https://github.com/grpc/grpc-go/blob/030ee8/server.go#L3"
		return contract.LibrarySourceFixture{
			Source: newSource(t, l, nil),
			Cases: []contract.LibraryCase{
				file(netGo, netGo, "", "1.26.10", "net/net.go", "https://github.com/golang/go/blob/go1.26.10/src/net/net.go#L3"),
				file("source/etcd/_kaidoku/goroot/src/net/net.go", netGo, "", "1.26.10", "net/net.go", "https://github.com/golang/go/blob/go1.26.10/src/net/net.go#L3"),
				file("modcache/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/src/fmt/fmt.go", "modcache/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/src/fmt/fmt.go",
					"", "1.27.4", "fmt/fmt.go", "https://github.com/golang/go/blob/go1.27.4/src/fmt/fmt.go#L3"),
				file(grpc, grpc, "google.golang.org/grpc", "v1.83.2", "server.go", grpcLink),
				// モジュールキャッシュを移す前のビルドのパス。
				file("root/go/pkg/mod/google.golang.org/grpc@v1.83.2/server.go", grpc, "google.golang.org/grpc", "v1.83.2", "server.go", grpcLink),
				file("modcache/go.opentelemetry.io/otel/trace@v1.45.0/trace.go", "modcache/go.opentelemetry.io/otel/trace@v1.45.0/trace.go",
					"go.opentelemetry.io/otel/trace", "v1.45.0", "trace.go", "https://github.com/open-telemetry/opentelemetry-go/blob/93a693/trace/trace.go#L3"),
				file("modcache/golang.org/x/net@v0.61.0/http2/frame.go", "modcache/golang.org/x/net@v0.61.0/http2/frame.go",
					"golang.org/x/net", "v0.61.0", "http2/frame.go", "https://go.googlesource.com/net/+/abc123/http2/frame.go#3"),
				file("modcache/github.com/!burnt!sushi/toml@v1.5.0/decode.go", "modcache/github.com/!burnt!sushi/toml@v1.5.0/decode.go",
					"github.com/BurntSushi/toml", "v1.5.0", "decode.go", ""),
				file("modcache/evil.example.com/x@v1.0.0/x.go", "modcache/evil.example.com/x@v1.0.0/x.go", "evil.example.com/x", "v1.0.0", "x.go", ""),
			},
			Missing: l.path("installs", "go", "1.26.10", "src", "net", "missing.go"),
			Outside: []string{
				"/etc/passwd",
				l.path("secret", "admin.kubeconfig"),
				l.path("source", "etcd", "server", "main.go"),
				l.path("installs", "go", "1.26.10", "bin", "go"),
				l.path("installs", "go", "1.26.10", "src", "leak.go"),
				l.path("installs", "go", "1.26.10", "src", "net"),
				l.path("installs", "go", "1.26.10", "src") + "/../../../../secret/admin.kubeconfig",
				l.path("modcache", "google.golang.org", "grpc@v1.83.2", "leak.go"),
				l.path("modcache", "google.golang.org", "grpc@v1.83.2") + "/../../../secret/admin.kubeconfig",
				l.path("modcache", "cache", "download", "google.golang.org", "grpc", "@v", "v1.83.2.info"),
			},
		}
	})
}

// モジュールキャッシュにないモジュールは、取ってきてから開く。取れなければ、理由を添えて見つからないと返す。
func TestDownload(t *testing.T) {
	l := newLibrary(t)
	var asked []string
	s := newSource(t, l, func(_ context.Context, module, version string) error {
		asked = append(asked, module+"@"+version)
		if module != "go.uber.org/zap" {
			return errors.New("no such module")
		}
		dir := filepath.Join(l.modCache, "go.uber.org", "zap@"+version)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "logger.go"), []byte(source), 0o644)
	})
	f, err := s.Locate(t.Context(), "/root/go/pkg/mod/go.uber.org/zap@v1.27.1/logger.go")
	if err != nil || f.File != filepath.Join(l.modCache, "go.uber.org", "zap@v1.27.1", "logger.go") {
		t.Errorf("Locate = %+v, %v; want the downloaded file", f, err)
	}
	if _, err := s.Locate(t.Context(), "/root/go/pkg/mod/go.uber.org/zap@v1.27.1/missing.go"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a missing file of a downloaded module: error = %v, want ErrNotFound", err)
	}
	_, err = s.Locate(t.Context(), "/root/go/pkg/mod/github.com/!x/y@v1.0.0/y.go")
	if !errors.Is(err, domain.ErrNotFound) || !strings.Contains(err.Error(), "no such module") {
		t.Errorf("a module that cannot be downloaded: error = %v, want ErrNotFound with the reason", err)
	}
	if got, want := strings.Join(asked, " "), "go.uber.org/zap@v1.27.1 github.com/X/y@v1.0.0"; got != want {
		t.Errorf("downloaded %q, want %q", got, want)
	}
}

func TestNewRejectsRelativeDirectories(t *testing.T) {
	for _, cfg := range []golang.Config{{Installs: []string{"go"}}, {Roots: []string{"go"}}, {ModCache: "mod"}} {
		if _, err := golang.New(cfg); !errors.Is(err, domain.ErrInvalidPath) {
			t.Errorf("New(%+v) error = %v, want ErrInvalidPath", cfg, err)
		}
	}
}
