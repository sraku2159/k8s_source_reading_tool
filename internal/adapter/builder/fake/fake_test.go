package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunBuilder(t, func(t *testing.T) contract.BuilderFixture {
		return contract.BuilderFixture{
			Builder: fake.Builder{},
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
