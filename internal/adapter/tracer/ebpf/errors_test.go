//go:build linux

package ebpf

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestWithReason(t *testing.T) {
	plain := errors.New("uprobe: enable: boom")
	tests := []struct {
		name string
		err  error
		want error // nil なら、理由を足さずにそのまま返すこと
	}{
		{"tracefs がない", fmt.Errorf("uprobe: %w", uprobe.ErrNoTracefs), domain.ErrTracefsMissing},
		{"EACCES", &os.PathError{Op: "open", Path: "/sys/kernel/tracing/uprobe_events", Err: unix.EACCES}, domain.ErrTracingPermission},
		{"EPERM", fmt.Errorf("load program: %w", unix.EPERM), domain.ErrTracingPermission},
		{"ほかの誤り", plain, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := withReason(tt.err)
			if !errors.Is(got, tt.err) {
				t.Errorf("errors.Is(got, input) = false, want true (got %v)", got)
			}
			if tt.want == nil {
				if got != tt.err {
					t.Errorf("got %v, want the input unchanged", got)
				}
				return
			}
			if !errors.Is(got, tt.want) {
				t.Errorf("got %v, want it to wrap %v", got, tt.want)
			}
		})
	}
	if got := withReason(nil); got != nil {
		t.Errorf("withReason(nil) = %v, want nil", got)
	}
}
