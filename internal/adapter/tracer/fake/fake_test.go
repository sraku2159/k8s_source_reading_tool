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
		const syncFile = "pkg/controller/deployment/deployment_controller.go"
		// inlined は、syncDeployment に埋め込まれた関数として扱う（フェイクのプロセスなので、スタックで表す）。
		const inlined = "k8s.io/kubernetes/pkg/controller/deployment/util.GetDeploymentCondition"
		return contract.TracerFixture{
			Tracer: tracer,
			Target: target,
			Probe: domain.Probe{
				ID: "deployment-sync", Component: target.Component, Function: fn,
				Detail: domain.DetailStep, StepKind: "controller-sync",
				Extract: []domain.Extraction{{Name: "key", Expr: "key"}},
			},
			LineProbe: &domain.Probe{
				ID: "deployment-sync-line", Component: target.Component, Function: fn,
				File: syncFile, Line: 590, Detail: domain.DetailStep, StepKind: "controller-sync-line",
				Extract: []domain.Extraction{{Name: "key", Expr: "key"}},
			},
			ReturnProbe: &domain.Probe{
				ID: "deployment-sync-return", Component: target.Component, Function: fn,
				Return: true, Detail: domain.DetailStep, StepKind: "controller-sync-done",
				Extract: []domain.Extraction{{Name: "err", Expr: "err"}},
			},
			InlinedProbe: &domain.Probe{
				ID: "deployment-condition", Component: target.Component, Function: inlined,
				Detail: domain.DetailStep, StepKind: "controller-condition",
			},
			Trigger: func(*testing.T) {
				tracer.Run(target, fake.Call{
					Function: fn, Goroutine: 7,
					Extracted: map[string]string{"key": "default/web", "err": "nil"},
					Lines:     []fake.Line{{File: syncFile, Line: 580}, {File: syncFile, Line: 590}},
					Values: []domain.FrameValues{{Args: []domain.Value{
						{Name: "key", Type: "string", Text: `"default/web"`, Space: domain.SpaceRegister, PointsTo: domain.SpaceHeap},
						{Name: "dc", Type: "*DeploymentController", Text: "0xc000123000", Ref: "dc", Space: domain.SpaceStack, Address: 0xc000010f00, PointsTo: domain.SpaceHeap},
					}}},
				})
				tracer.Run(target, fake.Call{
					Function: inlined, Goroutine: 7,
					Stack: []domain.Frame{{Function: inlined}, {Function: fn, File: syncFile, Line: 600}},
				})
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
