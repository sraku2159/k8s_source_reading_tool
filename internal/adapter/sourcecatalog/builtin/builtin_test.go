package builtin_test

import (
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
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
		if s.Follow == nil || s.Follow.From != builtin.SourceKubernetes || s.Follow.Name != "etcd" || s.Follow.RefPrefix != "v" {
			t.Fatalf("etcd source = %+v, want to follow etcd of kubernetes with the prefix v", s)
		}
		if got := s.Follow.Spec("3.6.8").Ref; got != "v3.6.8" {
			t.Errorf("ref for 3.6.8 = %q, want v3.6.8", got)
		}
		return
	}
	t.Fatal("no etcd source")
}
