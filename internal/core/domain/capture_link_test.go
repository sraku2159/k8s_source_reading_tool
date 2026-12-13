package domain_test

import (
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// スナップショットは、同じコンポーネント・関数・goroutine で、時刻の差が窓の中でいちばん近いステップに結びつく。
func TestLinkCaptureStep(t *testing.T) {
	const kcm, fn = domain.ComponentName("kube-controller-manager"), "pkg.f"
	at := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	step := func(id domain.StepID, c domain.ComponentName, f string, g domain.GoroutineID, d time.Duration) domain.Step {
		return domain.Step{ID: id, Component: c, Function: f, Goroutine: g, Time: at.Add(d)}
	}
	steps := []domain.Step{
		step("far", kcm, fn, 21, domain.CaptureStepWindow+time.Millisecond),
		step("other-goroutine", kcm, fn, 22, 0),
		step("other-function", kcm, "pkg.g", 21, 0),
		step("other-component", "kube-scheduler", fn, 21, 0),
		step("before", kcm, fn, 21, -3*time.Millisecond),
		step("after", kcm, fn, 21, 2*time.Millisecond),
		step("after-tie", kcm, fn, 21, -2*time.Millisecond),
		{ID: "lost", Component: kcm, Function: fn, Goroutine: 21, Time: at, Lost: 5},
	}
	if got := domain.LinkCaptureStep(steps, kcm, fn, 21, at); got != "after" {
		t.Errorf("LinkCaptureStep = %q, want %q (the nearest, the first in steps on a tie)", got, "after")
	}
	if got := domain.LinkCaptureStep(steps[:4], kcm, fn, 21, at); got != "" {
		t.Errorf("LinkCaptureStep with no step in the window = %q, want none", got)
	}
}
