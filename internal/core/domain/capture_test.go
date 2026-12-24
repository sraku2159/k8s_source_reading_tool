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

// 残したバイナリは、同じコンポーネントの同じファイルなら1回だけ数える。ファイルの名前はコンテナの中だけで一意なので、
// コンポーネントが違えば別に数える。共有しているか分からないものは、それぞれ数える。
func TestCaptureDiskUsage(t *testing.T) {
	kcm := func(disk int64, binary string) domain.Capture {
		return domain.Capture{Component: "kube-controller-manager", DiskUsage: disk, Binary: binary, BinaryDiskUsage: 100}
	}
	scheduler := domain.Capture{Component: "kube-scheduler", DiskUsage: 4, Binary: "1:1", BinaryDiskUsage: 100}
	for name, tc := range map[string]struct {
		captures []domain.Capture
		want     int64
	}{
		"ない":        {nil, 0},
		"同じビルド":     {[]domain.Capture{kcm(1, "1:1"), kcm(2, "1:1")}, 103},
		"違うビルド":     {[]domain.Capture{kcm(1, "1:1"), kcm(2, "1:2")}, 203},
		"違うコンポーネント": {[]domain.Capture{kcm(1, "1:1"), scheduler}, 205},
		"分からない":     {[]domain.Capture{kcm(1, ""), kcm(2, "")}, 203},
		"残していない":    {[]domain.Capture{{DiskUsage: 7}, {DiskUsage: 8, Missing: true}}, 15},
	} {
		t.Run(name, func(t *testing.T) {
			if got := domain.CaptureDiskUsage(tc.captures); got != tc.want {
				t.Errorf("CaptureDiskUsage = %d, want %d", got, tc.want)
			}
		})
	}
}
