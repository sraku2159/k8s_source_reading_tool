package domain_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestCapturePlanValidate(t *testing.T) {
	const fn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"
	ok := []domain.CapturePlan{
		{},
		{Targets: []domain.CaptureTarget{{Function: fn, Limit: 3}}, MaxBytes: 1 << 30},
		{Targets: []domain.CaptureTarget{{Function: fn, Limit: 1}, {Function: "main.f", Limit: 1}}},
	}
	for _, p := range ok {
		if err := p.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v, want nil", p, err)
		}
	}
	bad := []domain.CapturePlan{
		{Targets: []domain.CaptureTarget{{Function: fn, Limit: 0}}},
		{Targets: []domain.CaptureTarget{{Function: "", Limit: 1}}},
		{Targets: []domain.CaptureTarget{{Function: "main.f; rm", Limit: 1}}},
		{Targets: []domain.CaptureTarget{{Function: fn, Limit: 1}, {Function: fn, Limit: 2}}},
		{MaxBytes: -1},
	}
	for _, p := range bad {
		if err := p.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Validate(%+v) = %v, want ErrInvalidArgument", p, err)
		}
	}
}
