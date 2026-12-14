//go:build linux

package ebpf

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestBinaryPath(t *testing.T) {
	if got := binaryPath(domain.Process{PID: 42, BinaryPath: "/bin/x"}); got != "/bin/x" {
		t.Errorf("with BinaryPath: %q", got)
	}
	if got := binaryPath(domain.Process{PID: 42}); got != "/proc/42/exe" {
		t.Errorf("without BinaryPath: %q", got)
	}
}
