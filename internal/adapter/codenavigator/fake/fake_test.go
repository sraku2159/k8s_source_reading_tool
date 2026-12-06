package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunCodeNavigator(t, func(t *testing.T) contract.CodeNavigatorFixture {
		call := domain.Position{File: "pkg/controller/deployment/sync.go", Line: 40, Column: 12}
		def := domain.Position{File: "pkg/controller/deployment/rolling.go", Line: 31, Column: 6}
		iface := domain.Position{File: "staging/src/k8s.io/client-go/util/workqueue/queue.go", Line: 30, Column: 6}
		impl := domain.Position{File: "staging/src/k8s.io/client-go/util/workqueue/queue.go", Line: 150, Column: 6}

		n := fake.New()
		n.Set(fake.Definition, call, def)
		n.Set(fake.Implementations, iface, impl)
		n.Set(fake.Callers, def, call)
		n.Set(fake.References, def, def, call)
		return contract.CodeNavigatorFixture{
			Navigator: n,
			Cases: []contract.NavigationCase{
				{Kind: contract.NavigateDefinition, From: call, Want: []domain.Position{def}},
				{Kind: contract.NavigateImplementations, From: iface, Want: []domain.Position{impl}},
				{Kind: contract.NavigateCallers, From: def, Want: []domain.Position{call}},
				{Kind: contract.NavigateReferences, From: def, Want: []domain.Position{def, call}},
			},
		}
	})
}
