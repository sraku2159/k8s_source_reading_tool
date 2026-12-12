package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunTracer(t, func(t *testing.T) contract.TracerFixture {
		target := domain.Process{Component: "kube-controller-manager", PID: 100, BinaryPath: "/bin/kube-controller-manager"}
		tracer := fake.New(target)
		const fn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"
		return contract.TracerFixture{
			Tracer: tracer,
			Target: target,
			Probe: domain.Probe{
				ID: "deployment-sync", Component: target.Component, Function: fn,
				Detail: domain.DetailStep, StepKind: "controller-sync",
				Extract: []domain.Extraction{{Name: "key", Expr: "key"}},
			},
			Trigger: func(*testing.T) {
				tracer.Run(target, fake.Call{Function: fn, Goroutine: 7, Extracted: map[string]string{"key": "default/web"}})
			},
			Missing: domain.Process{Component: "kube-controller-manager", PID: 999},
			Overflow: func(*testing.T) int {
				const n = 4096 + 100
				for range n {
					tracer.Run(target, fake.Call{Function: fn, Goroutine: 7})
				}
				return n
			},
		}
	})
}
