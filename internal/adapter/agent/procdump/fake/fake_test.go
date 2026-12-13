package fake_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procdump/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestFakeDumper(t *testing.T) {
	ctx := context.Background()
	d := fake.New()
	core := filepath.Join(t.TempDir(), "x.core")
	if err := d.Dump(ctx, 7, core); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("dump a running process: got %v, want ErrNotReady", err)
	}
	if err := d.Freeze(ctx, []int{7}); err != nil || !d.Frozen(7) {
		t.Fatalf("Freeze: %v, frozen %t", err, d.Frozen(7))
	}
	if err := d.Dump(ctx, 7, core); err != nil {
		t.Fatalf("Dump: %v", err)
	}
	if info, err := os.Stat(core); err != nil || info.Size() == 0 || info.Mode().Perm() != 0o600 {
		t.Errorf("core: %v, %v", info, err)
	}
	if err := d.Thaw(ctx, []int{7}); err != nil || d.Frozen(7) {
		t.Errorf("Thaw: %v, frozen %t", err, d.Frozen(7))
	}
}
