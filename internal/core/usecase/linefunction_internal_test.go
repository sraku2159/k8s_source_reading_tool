package usecase

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestFunctionAt(t *testing.T) {
	src := []byte(`package deployment

import "context"

func (dc *DeploymentController) syncDeployment(ctx context.Context, key string) error {
	defer func() {
		_ = key
	}()
	return nil
}

func (q *Typed[T]) Add(item T) {
}

func (s set) len() int { return 0 }

func Map[T any](v T) {
}
`)
	for line, want := range map[int]string{
		5: "(*DeploymentController).syncDeployment", 7: "(*DeploymentController).syncDeployment", 10: "(*DeploymentController).syncDeployment",
		12: "(*Typed[...]).Add", 15: "set.len", 17: "Map[...]",
	} {
		if pkg, got, err := functionAt(src, line); err != nil || got != want || pkg != "deployment" {
			t.Errorf("functionAt(%d) = %q, %q, %v; want %q", line, pkg, got, err, want)
		}
	}
	if _, _, err := functionAt(src, 3); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("functionAt of an import = %v, want ErrNotFound", err)
	}
}

func TestImportPathOf(t *testing.T) {
	files := map[string]string{
		"go.mod":                              "module k8s.io/kubernetes\n",
		"staging/src/k8s.io/client-go/go.mod": "// comment\nmodule k8s.io/client-go // x\n",
		"server/go.mod":                       "module go.etcd.io/etcd/server/v3\n",
	}
	read := func(name string) ([]byte, error) {
		if b, ok := files[name]; ok {
			return []byte(b), nil
		}
		return nil, domain.ErrNotFound
	}
	for dir, want := range map[string]string{
		"pkg/controller/deployment":                   "k8s.io/kubernetes/pkg/controller/deployment",
		"staging/src/k8s.io/client-go/util/workqueue": "k8s.io/client-go/util/workqueue",
		"vendor/google.golang.org/grpc":               "google.golang.org/grpc",
		"server/etcdserver":                           "go.etcd.io/etcd/server/v3/etcdserver",
		".":                                           "k8s.io/kubernetes",
	} {
		if got, err := importPathOf(dir, read); err != nil || got != want {
			t.Errorf("importPathOf(%q) = %q, %v; want %q", dir, got, err, want)
		}
	}
	delete(files, "go.mod")
	if _, err := importPathOf("pkg/kubelet", read); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("importPathOf without go.mod = %v, want ErrNotFound", err)
	}
	if _, err := importPathOf("pkg/kubelet", func(string) ([]byte, error) { return nil, errors.New("boom") }); err == nil || errors.Is(err, domain.ErrNotFound) {
		t.Errorf("importPathOf with a failing read = %v, want its error", err)
	}
}
