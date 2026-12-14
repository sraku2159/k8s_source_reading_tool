//go:build linux

package main

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// -use sandbox=netns は -pod-cidr の範囲で作る。範囲がないか読めなければ作らない（作るだけでは namespace を作らない）。
func TestSandboxNetns(t *testing.T) {
	use := map[string]string{"sandbox": "netns"}
	if _, err := sandboxes.Select(Env{PodCIDR: "10.244.0.0/24"}, use); err != nil {
		t.Fatalf("-pod-cidr 10.244.0.0/24: %v", err)
	}
	for _, cidr := range []string{"", "10.244.0.0", "fd00::/64"} {
		if _, err := sandboxes.Select(Env{PodCIDR: cidr}, use); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("-pod-cidr %q: got %v, want ErrInvalidArgument", cidr, err)
		}
	}
}
