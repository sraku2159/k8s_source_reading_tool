package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunDebugger(t, func(t *testing.T) contract.DebuggerFixture {
		target := domain.Process{Component: "kube-controller-manager", PID: 100}
		d := fake.New(target)
		const fn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"
		call := fake.Call{
			Goroutine: 7,
			Stack: []domain.Frame{
				{Function: fn, File: "pkg/controller/deployment/deployment_controller.go", Line: 590},
				{Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).processNextWorkItem", File: "pkg/controller/deployment/deployment_controller.go", Line: 500},
			},
			Values: []domain.FrameValues{{
				Args:   []domain.Value{{Name: "key", Type: "string", Text: `"default/web"`}},
				Locals: []domain.Value{{Name: "deployment", Type: "*apps.Deployment", Text: "0xc000100000", Ref: "ref-deployment"}},
			}},
			Refs: map[domain.ValueRef]domain.Value{
				"ref-deployment": {Name: "deployment", Type: "*apps.Deployment", Text: "*apps.Deployment{...}", Children: []domain.Value{{Name: "Name", Type: "string", Text: `"web"`}}},
			},
		}
		return contract.DebuggerFixture{
			Debugger: d,
			Target:   target,
			Location: domain.Location{Function: fn},
			Function: fn,
			Trigger:  func(*testing.T) { d.Hit(target, call) },
			Missing:  domain.Process{Component: "kube-controller-manager", PID: 999},
		}
	})
}
