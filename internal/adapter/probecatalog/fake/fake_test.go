package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunProbeCatalog(t, func(t *testing.T) contract.ProbeCatalogFixture {
		return contract.ProbeCatalogFixture{
			Catalog: fake.New(
				domain.Probe{
					ID: "kcm-workqueue-add", Component: "kube-controller-manager",
					Function: "k8s.io/client-go/util/workqueue.(*Typed[go.shape.string]).Add",
					Detail:   domain.DetailStep, StepKind: "workqueue-add",
					Extract: []domain.Extraction{{Name: "key", Expr: "item"}},
				},
				domain.Probe{
					ID: "kcm-deployment-sync", Component: "kube-controller-manager",
					Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
					Detail:   domain.DetailFull, StepKind: "controller-sync",
					Extract: []domain.Extraction{{Name: "key", Expr: "key"}},
				},
				domain.Probe{
					ID: "kcm-deployment-sync-line", Component: "kube-controller-manager",
					Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
					File:     "pkg/controller/deployment/deployment_controller.go", Line: 590,
					Detail: domain.DetailStep, StepKind: "controller-sync-line",
				},
				domain.Probe{
					ID: "kcm-deployment-sync-return", Component: "kube-controller-manager",
					Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
					Return:   true, Detail: domain.DetailStep, StepKind: "controller-sync-done",
				},
				domain.Probe{
					ID: "apiserver-create", Component: "kube-apiserver",
					Function: "k8s.io/apiserver/pkg/endpoints/handlers.CreateResource",
					Detail:   domain.DetailStep, StepKind: "apiserver-create",
				},
			).WithUnplaced(
				domain.UnplacedProbe{
					Probe: domain.Probe{
						ID: "kcm-consistency-wrote-at", Component: "kube-controller-manager",
						Function: "k8s.io/kubernetes/pkg/controller/util/consistency.(*ConsistencyStore).WroteAt",
						Detail:   domain.DetailStep, StepKind: "controller-wrote-at",
					},
					Point: domain.ProbeEntry, Reason: domain.UnplacedFunctionMissing,
				},
				domain.UnplacedProbe{
					Probe: domain.Probe{
						ID: "kcm-workqueue-push", Component: "kube-controller-manager",
						Function: "k8s.io/client-go/util/workqueue.(*Typed[string]).Add",
						File:     "staging/src/k8s.io/client-go/util/workqueue/queue.go",
						Detail:   domain.DetailStep, StepKind: "workqueue-push",
					},
					Point: domain.ProbeLine, Reason: domain.UnplacedLineAmbiguous, Lines: []int{249, 260},
				},
			),
			Component: "kube-controller-manager",
			Source:    domain.ResolvedSource{Commit: "c0ffee"},
			Unplaced:  true,
			Unplaceable: &domain.Probe{
				ID: "mine", Component: "kube-controller-manager",
				Function: "k8s.io/kubernetes/pkg/controller/util/consistency.(*ConsistencyStore).WroteAt",
			},
		}
	})
}
