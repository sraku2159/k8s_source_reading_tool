package etcd_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const commit = "4e814e204934c3c682d9e185db1dfb646d2510b3"

func source(dir string) domain.BuildSource {
	return domain.BuildSource{
		Resolved:  domain.ResolvedSource{Commit: commit},
		Dir:       dir,
		GoVersion: "1.24.13",
	}
}

func TestContract(t *testing.T) {
	contract.RunBuilder(t, func(t *testing.T) contract.BuilderFixture {
		return contract.BuilderFixture{
			Builder:        etcd.Builder{},
			Source:         source(layout(t, "go.mod", "server/go.mod")),
			Target:         etcd.Target,
			OtherGoVersion: "1.26.5",
		}
	})
}

func TestPlanCommand(t *testing.T) {
	dir := layout(t, "go.mod", "server/go.mod")
	p, err := etcd.Builder{}.Plan(source(dir), etcd.Target)
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "_kaidoku", "bin", "etcd")
	want := []string{"mise", "exec", "go@1.24.13", "--", "sh", "-c"}
	if len(p.Command.Args) != len(want)+6 || !slices.Equal(p.Command.Args[:len(want)], want) {
		t.Fatalf("args = %q, want %q followed by the script, its name, the binary, the directory, the go.mod copy and -ldflags", p.Command.Args, want)
	}
	wantRest := []string{binary, "./server", "", "-ldflags=-X=go.etcd.io/etcd/api/v3/version.GitSHA=" + commit[:7]}
	if rest := p.Command.Args[len(want)+2:]; !slices.Equal(rest, wantRest) {
		t.Errorf("script arguments = %q, want %q", rest, wantRest)
	}
	wantEnv := []string{"CGO_ENABLED=0", "GOCACHE=" + filepath.Join(dir, "_kaidoku", "go-build")}
	if !slices.Equal(p.Command.Env, wantEnv) {
		t.Errorf("env = %q, want %q", p.Command.Env, wantEnv)
	}
	if p.Binary != binary {
		t.Errorf("binary = %q, want %q", p.Binary, binary)
	}
	for _, a := range p.Command.Args {
		if a == "-trimpath" || a == "-s" || a == "-w" {
			t.Errorf("args contain %q, which breaks the debug build", a)
		}
	}
}

func TestPlanWithoutCommitOmitsLdflags(t *testing.T) {
	src := source(layout(t, "go.mod", "server/go.mod"))
	src.Resolved.Commit = ""
	p, err := etcd.Builder{}.Plan(src, etcd.Target)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range p.Command.Args {
		if strings.HasPrefix(a, "-ldflags") {
			t.Errorf("args contain %q without a commit", a)
		}
	}
}

func TestPlanRejectsOtherTargets(t *testing.T) {
	for _, target := range []string{"", "cmd/kube-apiserver", "etcdctl", "server/"} {
		_, err := etcd.Builder{}.Plan(source(t.TempDir()), target)
		if !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Plan(%q) error = %v, want ErrInvalidArgument", target, err)
		}
	}
}
