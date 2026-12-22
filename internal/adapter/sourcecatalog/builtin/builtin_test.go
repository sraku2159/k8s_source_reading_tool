package builtin_test

import (
	"errors"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	kubereader "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/dependencyreader/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunSourceCatalog(t, func(t *testing.T) contract.SourceCatalogFixture {
		c, err := builtin.New(builtin.Sources()...)
		if err != nil {
			t.Fatal(err)
		}
		return contract.SourceCatalogFixture{Catalog: c, Components: componentbuiltin.ControlPlane()}
	})
}

// etcd は kubernetes の依存の情報の etcd の版に v を付けたタグに従う。
func TestEtcdFollowsKubernetes(t *testing.T) {
	for _, s := range builtin.Sources() {
		if s.Name != builtin.SourceEtcd {
			continue
		}
		if s.Follow == nil || s.Follow.From != builtin.SourceKubernetes || s.Follow.Reader != kubereader.Name || s.Follow.Name != "etcd" || s.Follow.RefPrefix != "v" {
			t.Fatalf("etcd source = %+v, want to follow etcd of kubernetes with the prefix v", s)
		}
		if got := s.Follow.Spec("3.6.8").Ref; got != "v3.6.8" {
			t.Errorf("ref for 3.6.8 = %q, want v3.6.8", got)
		}
		return
	}
	t.Fatal("no etcd source")
}

// kubernetes のデフォルトの参照先は、受入条件を通すバージョン（docs/decisions/0001-tech-stack.md）。
func TestKubernetesDefault(t *testing.T) {
	for _, s := range builtin.Sources() {
		if s.Name == builtin.SourceKubernetes {
			want := domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "v1.36.0"}
			if s.Default != want || s.Follow != nil {
				t.Errorf("kubernetes source = %+v, want the default %+v", s, want)
			}
			return
		}
	}
	t.Fatal("no kubernetes source")
}

func TestLoadRejectsInvalidFiles(t *testing.T) {
	for name, b := range map[string]string{
		"unknown field":      "sources:\n  - name: a\n    defualt: {location: x}\n",
		"no name":            "sources:\n  - default: {location: x}\n",
		"default and follow": "sources:\n  - name: a\n    default: {location: x}\n    follow: {from: b}\n",
		"not yaml":           "sources: [",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := builtin.Load([]byte(b)); err == nil {
				t.Error("Load returned no error")
			}
		})
	}
	if _, err := builtin.Load([]byte("sources:\n  - default: {location: x}\n")); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Load without a name = %v, want ErrInvalidArgument", err)
	}
}
