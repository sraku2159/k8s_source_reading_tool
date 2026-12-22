package versionskew_test

import (
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/versionskew"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 公式の version skew policy（https://kubernetes.io/releases/version-skew-policy/ ）に書かれた例と、範囲の境目。
func TestBuiltinMatchesTheOfficialPolicy(t *testing.T) {
	const apiserver = "kube-apiserver"
	for _, tt := range []struct {
		component            domain.ComponentName
		version, ofAPIServer int
		want                 domain.SkewState
	}{
		{"kube-controller-manager", 36, 36, domain.SkewWithin},
		{"kube-controller-manager", 35, 36, domain.SkewWithin},
		{"kube-controller-manager", 34, 36, domain.SkewTooOld},
		{"kube-controller-manager", 37, 36, domain.SkewTooNew},
		{"kube-scheduler", 35, 36, domain.SkewWithin},
		{"kube-scheduler", 34, 36, domain.SkewTooOld},
		{"kube-scheduler", 37, 36, domain.SkewTooNew},
		{"kube-proxy", 33, 36, domain.SkewWithin},
		{"kube-proxy", 32, 36, domain.SkewTooOld},
		{"kube-proxy", 37, 36, domain.SkewTooNew},
		{"kube-proxy", 25, 28, domain.SkewWithin},
		{"kube-proxy", 24, 26, domain.SkewWithin},
		{"kube-proxy", 24, 27, domain.SkewTooOld},
	} {
		version := func(minor int) domain.ComponentVersion {
			return domain.ComponentVersion{Version: domain.KubeVersion{Major: 1, Minor: minor}}
		}
		got := versionskew.Builtin().Check(map[domain.ComponentName]domain.ComponentVersion{
			tt.component: version(tt.version), apiserver: version(tt.ofAPIServer),
		})
		if len(got) != 1 || got[0].State != tt.want {
			t.Errorf("%s 1.%d with %s 1.%d = %+v, want %s", tt.component, tt.version, apiserver, tt.ofAPIServer, got, tt.want)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	for name, tt := range map[string]struct{ yaml, want string }{
		"empty":         {"", "no version skew rule"},
		"unknown field": {"rules: [{component: a, reference: b, max: 1}]", "max"},
		"not a version": {"rules: [{component: a, reference: b, limits: [{below: v1.25.0}, {}]}]", "rules[0]: limits[0]: below"},
		"negative":      {"rules: [{component: a, reference: b, limits: [{maxOlder: -1}]}]", "maxOlder"},
		"invalid rule":  {"rules: [{component: a, reference: a, limits: [{}]}]", "are the same"},
	} {
		if _, err := versionskew.Load([]byte(tt.yaml)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: Load = %v, want it to contain %q", name, err, tt.want)
		}
	}
}
