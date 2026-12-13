package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/snapshots/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func process(component domain.ComponentName, pid int) fake.Process {
	main := domain.Frame{Function: "runtime.main", File: "src/runtime/proc.go", Line: 283}
	sync := domain.Frame{Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment", File: "pkg/controller/deployment/deployment_controller.go", Line: 590}
	return fake.Process{
		Process: domain.Process{Component: component, PID: pid, BinaryPath: "/kaidoku/bin/" + string(component)},
		Goroutines: []fake.Goroutine{
			{
				Goroutine: domain.Goroutine{ID: 1, Current: main, Start: "runtime.main"},
				Stack:     []domain.Frame{main},
				Values:    []domain.FrameValues{{}},
			},
			{
				Goroutine: domain.Goroutine{ID: 7, Current: sync, Start: "k8s.io/client-go/util/workqueue.(*Typed).Get"},
				Stack:     []domain.Frame{sync, main},
				Values: []domain.FrameValues{{
					Args: []domain.Value{{Name: "key", Type: "string", Text: `"default/sample"`}, {Name: "dc", Type: "*DeploymentController", Ref: "ref-dc"}},
				}},
				Refs: map[domain.ValueRef]domain.Value{"ref-dc": {Name: "dc", Type: "*DeploymentController", Text: "{...}"}},
			},
		},
	}
}

func newFixture(t *testing.T) contract.SnapshotsFixture {
	kcm, sched := process("kube-controller-manager", 101), process("kube-scheduler", 202)
	s := fake.New(kcm, sched)
	return contract.SnapshotsFixture{
		Snapshots: s,
		Targets:   []domain.Process{kcm.Process, sched.Process},
		Function:  "runtime.main",
		Missing:   domain.Process{Component: "etcd", PID: 303},
		Running:   func(_ *testing.T, p domain.Process) bool { return s.Running(p) },
	}
}

func TestSnapshotter(t *testing.T)    { contract.RunSnapshotter(t, newFixture) }
func TestSnapshotStore(t *testing.T)  { contract.RunSnapshotStore(t, newFixture) }
func TestSnapshotReader(t *testing.T) { contract.RunSnapshotReader(t, newFixture) }
