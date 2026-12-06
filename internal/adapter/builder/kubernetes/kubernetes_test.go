package kubernetes_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunBuilder(t, func(t *testing.T) contract.BuilderFixture {
		return contract.BuilderFixture{
			Builder: kubernetes.Builder{},
			Source: domain.BuildSource{
				Resolved:  domain.ResolvedSource{Commit: "0123456789abcdef0123456789abcdef01234567"},
				Dir:       t.TempDir(),
				GoVersion: "1.26.2",
			},
			Target:         "cmd/kube-apiserver",
			OtherGoVersion: "1.27.1",
		}
	})
}

func TestPlanCommandAndBinary(t *testing.T) {
	dir := t.TempDir()
	src := domain.BuildSource{Dir: dir, GoVersion: "1.26.2"}
	for _, name := range []string{"kube-apiserver", "kube-controller-manager", "kube-scheduler"} {
		p, err := kubernetes.Builder{}.Plan(src, "cmd/"+name)
		if err != nil {
			t.Fatalf("Plan(%s): %v", name, err)
		}
		want := []string{"mise", "exec", "go@1.26.2", "--", "make", "WHAT=cmd/" + name, "DBG=1"}
		if !reflect.DeepEqual(p.Command.Args, want) {
			t.Errorf("args = %q, want %q", p.Command.Args, want)
		}
		if p.Binary != filepath.Join(dir, "_output", "bin", name) {
			t.Errorf("binary = %q", p.Binary)
		}
	}
}

func TestPlanRejectsTargetsMakeCannotBuildHere(t *testing.T) {
	src := domain.BuildSource{Dir: t.TempDir(), GoVersion: "1.26.2"}
	for _, target := range []string{"kube-apiserver", "cmd", "cmd/", "cmd/a/b", "pkg/x", "/cmd/kube-apiserver", "../cmd/x", "cmd/../cmd/x", "cmd/x y", "cmd/x=1", "./cmd/x"} {
		_, err := kubernetes.Builder{}.Plan(src, target)
		if !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Plan(%q) error = %v, want ErrInvalidArgument", target, err)
		}
	}
}
