package binary_test

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/binary"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const program = `package main

import "fmt"

type meta struct{ Name string }

type pod struct {
	meta
	Spec *meta
}

func main() { fmt.Println(pod{Spec: &meta{Name: "a"}}) }
`

// build は program を、テストを動かしている Go でビルドし、バイナリのパスを返す。
func build(t *testing.T, args ...string) string {
	t.Helper()
	return buildWith(t, "", args...)
}

// buildWith は program を toolchain（例: go1.12.17。空なら、テストを動かしている Go）でビルドする。
func buildWith(t *testing.T, toolchain string, args ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "target")
	cmd := exec.Command("go", append(append([]string{"build", "-o", out}, args...), "main.go")...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOFLAGS=", "GOWORK=off", "CGO_ENABLED=0")
	if toolchain != "" {
		cmd.Env = append(cmd.Env, "GOTOOLCHAIN="+toolchain)
	}
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, o)
	}
	return out
}

func newSource(t *testing.T, path string) binary.Source {
	t.Helper()
	s, err := binary.New(func(context.Context, domain.FactTarget) (string, error) { return path, nil })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContract(t *testing.T) {
	path := build(t)
	contract.RunFactSource(t, func(t *testing.T) contract.FactSourceFixture {
		return contract.FactSourceFixture{
			Source: newSource(t, path),
			Target: domain.FactTarget{Component: "kube-apiserver"},
			Present: map[domain.FactKey]string{
				domain.FactGoVersion:               runtime.Version(),
				"dwarf-type:main.pod":              "",
				"dwarf-field:main.pod#meta":        "main.meta", // 埋め込みの項目
				"dwarf-field:main.pod#Spec":        "*main.meta",
				"dwarf-field:main.meta#Name":       "string",
				"dwarf-field:runtime.g#parentGoid": "uint64", // Go 1.21 から
			},
			Absent: []domain.FactKey{"dwarf-type:main.node", "dwarf-field:main.pod#Status", "dwarf-field:main.node#Name"},
		}
	})
}

// 古い Go でビルドしたバイナリも読める。KAIDOKU_BINFO_GO_VERSIONS に挙げた Go（testtarget.Toolchains）でも確かめる。
// 例: KAIDOKU_BINFO_GO_VERSIONS=go1.8.7,go1.12.17,go1.18.10 go test ./internal/adapter/factsource/binary
func TestToolchains(t *testing.T) {
	for _, tc := range testtarget.Toolchains() {
		t.Run("go="+tc, func(t *testing.T) {
			version := cmp.Or(tc, runtime.Version())
			embedded, other := domain.FactKey("dwarf-field:main.pod#meta"), domain.FactKey("dwarf-field:main.pod#main.meta")
			if domain.CompareGoVersions(strings.TrimPrefix(version, "go"), "1.9") < 0 {
				embedded, other = other, embedded // Go 1.8 以前の埋め込みの項目の名前は、型のパスの全体
			}
			facts, err := newSource(t, buildWith(t, tc)).Facts(t.Context(), domain.FactTarget{}, []domain.FactKey{domain.FactGoVersion, embedded, other})
			if err != nil {
				t.Fatal(err)
			}
			if v, _ := facts.Get(domain.FactGoVersion); v != version {
				t.Errorf("go:version = %q, want %q", v, version)
			}
			if v, _ := facts.Get(embedded); v != "main.meta" {
				t.Errorf("%s = %q, want main.meta", embedded, v)
			}
			if state, _ := facts.State(other); state != domain.FactAbsent {
				t.Errorf("%s is %s, want absent", other, state)
			}
		})
	}
}

// デバッグ情報のないバイナリでも Go のバージョンは分かり、型は「ない」ではなく「分からない」にする。
func TestFactsWithoutDWARF(t *testing.T) {
	facts, err := newSource(t, build(t, "-ldflags=-w")).Facts(t.Context(), domain.FactTarget{},
		[]domain.FactKey{domain.FactGoVersion, "dwarf-type:main.pod"})
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := facts.Get(domain.FactGoVersion); v != runtime.Version() {
		t.Errorf("go:version = %q, want %q", v, runtime.Version())
	}
	if state, reason := facts.State("dwarf-type:main.pod"); state != domain.FactUnknown || !strings.Contains(reason, "DWARF") {
		t.Errorf("dwarf-type:main.pod = %s %q, want unknown because of the missing DWARF", state, reason)
	}
}

// GOPATH の形のビルド（Kubernetes v1.24 以前）では、vendor の下の型の名前に k8s.io/kubernetes/vendor/ が付く。事実の名前は、
// どちらの形でも付けずに書く。
func TestFactsOfVendoredTypes(t *testing.T) {
	gopath := t.TempDir()
	root := filepath.Join(gopath, "src", "k8s.io", "kubernetes")
	for file, src := range map[string]string{
		"vendor/k8s.io/api/core/v1/types.go": "package v1\n\ntype Pod struct{ Next *Pod; ByName map[string]Pod }\n",
		"cmd/target/main.go":                 "package main\n\nimport (\n\t\"fmt\"\n\n\t\"k8s.io/api/core/v1\"\n)\n\nfunc main() { fmt.Println(v1.Pod{}) }\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(gopath, "target")
	cmd := exec.Command("go", "build", "-o", out, "./cmd/target")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOFLAGS=", "GOWORK=off", "CGO_ENABLED=0", "GO111MODULE=off", "GOPATH="+gopath)
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, o)
	}
	const pod = "k8s.io/api/core/v1.Pod"
	want := map[domain.FactKey]string{
		"dwarf-type:" + pod:              "",
		"dwarf-field:" + pod + "#Next":   "*" + pod,
		"dwarf-field:" + pod + "#ByName": "map[string]" + pod,
	}
	facts, err := newSource(t, out).Facts(t.Context(), domain.FactTarget{}, slices.Collect(maps.Keys(want)))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range want {
		if state, got := facts.State(k); state != domain.FactPresent || got != v {
			t.Errorf("%s = %s %q, want present %q", k, state, got, v)
		}
	}
}

func TestFactsBadKeys(t *testing.T) {
	keys := []domain.FactKey{"go:arch", "dwarf-type:main.pod#meta", "dwarf-field:main.pod", "dwarf-field:main.pod#", "dwarf-field:#meta"}
	facts, err := newSource(t, build(t)).Facts(t.Context(), domain.FactTarget{}, keys)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if state, _ := facts.State(k); state != domain.FactUnknown {
			t.Errorf("%s is %s, want unknown", k, state)
		}
	}
}

func TestErrors(t *testing.T) {
	keys := []domain.FactKey{domain.FactGoVersion}
	missing := newSource(t, filepath.Join(t.TempDir(), "kube-apiserver"))
	if _, err := missing.Facts(t.Context(), domain.FactTarget{Component: "kube-apiserver"}, keys); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("Facts before the build: %v, want ErrNotReady", err)
	}
	unknown, err := binary.New(func(context.Context, domain.FactTarget) (string, error) { return "", domain.ErrNotFound })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unknown.Facts(t.Context(), domain.FactTarget{}, keys); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Facts of an unknown component: %v, want ErrNotFound", err)
	}
	if _, err := binary.New(nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New(nil) = %v, want ErrInvalidArgument", err)
	}
}
