package builtbinary_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/builtbinary"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "etcd")
	var unknown *domain.UnknownError
	if err := builtbinary.Check("etcd", path); !errors.Is(err, domain.ErrNotReady) || !errors.As(err, &unknown) || unknown.Cause != domain.UnknownNotBuilt {
		t.Errorf("before the build = %v, want ErrNotReady with the cause %q", err, domain.UnknownNotBuilt)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := builtbinary.Check("etcd", path); err != nil {
		t.Errorf("after the build = %v", err)
	}
	// ビルドしていないのとは違う理由で確かめられないときは、原因の種類を付けない。
	if err := builtbinary.Check("etcd", filepath.Join(path, "under-a-file")); err == nil || errors.As(err, &unknown) {
		t.Errorf("under a file = %v, want an error without a cause", err)
	}
}
