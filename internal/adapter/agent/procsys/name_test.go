package procsys_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procsys"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestPath(t *testing.T) {
	const name, want = "net.ipv4.conf.all.route_localnet", "/proc/sys/net/ipv4/conf/all/route_localnet"
	if got, err := procsys.Path(name); err != nil || got != want {
		t.Errorf("Path(%q) = %q, %v; want %q", name, got, err, want)
	}
	for _, bad := range []string{"", "net", "net..ipv4", ".net", "net.", "net/ipv4", "../sysrq-trigger", "net.ipv4/../../..", "net.ipv4 x"} {
		if got, err := procsys.Path(bad); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Path(%q) = %q, %v; want ErrInvalidArgument", bad, got, err)
		}
	}
}
