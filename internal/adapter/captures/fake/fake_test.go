package fake_test

import (
	"context"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const syncDeployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"

var kcm = fake.Process{
	Process:   domain.Process{Component: "kube-controller-manager", PID: 101, BinaryPath: "/kaidoku/bin/kube-controller-manager"},
	Functions: []string{syncDeployment, "runtime.main"},
	Goroutines: []fake.Goroutine{
		{Goroutine: domain.Goroutine{ID: 1, Start: "runtime.main"}, Stack: []domain.Frame{{Function: "runtime.main"}}, Values: []domain.FrameValues{{}}},
	},
}

func newFixture(t *testing.T) contract.CaptureFixture {
	c := fake.New(kcm)
	return contract.CaptureFixture{
		Capturer: c, Store: c, Target: kcm.Process, Function: syncDeployment,
		Trigger: func(*testing.T) { c.Hit(kcm.Process, syncDeployment, 21) },
		Missing: domain.Process{Component: "kube-scheduler", PID: 999},
		Running: func(*testing.T, domain.Process) bool { return true },
		// フェイク実装は中身を値で持つので、ビルドが消えても変わらない。
		RemoveBuild: func(*testing.T) {},
		LoseBinary:  func(_ *testing.T, id domain.CaptureID) { c.LoseBinary(id) },
	}
}

func TestCapturer(t *testing.T)     { contract.RunCapturer(t, newFixture) }
func TestCaptureStore(t *testing.T) { contract.RunCaptureStore(t, newFixture) }

// TestBudgetAndPause は、MaxBytes に達したら取らずに知らせることと、止めているあいだは取らないことを確かめる。
func TestBudgetAndPause(t *testing.T) {
	ctx := context.Background()
	c := fake.New(kcm)
	c.DiskUsage = 100
	s, err := c.Capture(ctx, kcm.Process)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPlan(ctx, domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: syncDeployment, Limit: 5}}, MaxBytes: 150}); err != nil {
		t.Fatal(err)
	}
	c.Hit(kcm.Process, syncDeployment, 21) // 100
	c.Hit(kcm.Process, syncDeployment, 21) // 200（1つぶん超える）
	c.Hit(kcm.Process, syncDeployment, 21) // 上限を超えたので取らない
	c.Pause(kcm.Process)
	c.Hit(kcm.Process, syncDeployment, 21) // 止めているので何も届かない
	c.Resume(kcm.Process)
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	var kinds []domain.CaptureEventKind
	for e := range s.Events() {
		kinds = append(kinds, e.Kind)
		if e.Kind == domain.CaptureSkipped && e.Reason != domain.CaptureOverBudget {
			t.Errorf("skip reason = %s, want over-budget", e.Reason)
		}
	}
	want := []domain.CaptureEventKind{domain.CaptureTaken, domain.CaptureTaken, domain.CaptureSkipped, domain.CapturePaused, domain.CaptureResumed}
	if len(kinds) != len(want) {
		t.Fatalf("events = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Errorf("events = %v, want %v", kinds, want)
			break
		}
	}
}
